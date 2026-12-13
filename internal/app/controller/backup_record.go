package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"connectrpc.com/connect/v2"

	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	backupcfg "forgejo.alexma.top/alexma233/composia/internal/core/backup"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
	"github.com/google/uuid"
)

type backupServer struct {
	db               *store.DB
	cfg              *config.ControllerConfig
	availableNodeIDs map[string]struct{}
	taskQueue        *taskQueueNotifier
}

func (server *backupServer) ListBackups(ctx context.Context, req *controllerv1.ListBackupsRequest) (*controllerv1.ListBackupsResponse, error) {
	if req == nil {
		req = &controllerv1.ListBackupsRequest{}
	}
	backups, totalCount, err := server.db.ListBackups(ctx, req.GetServiceName(), req.GetStatus(), req.GetDataName(), req.GetNodeId(), req.GetExcludeServiceName(), req.GetExcludeStatus(), req.GetExcludeDataName(), req.GetExcludeNodeId(), req.GetPage(), req.GetPageSize())
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
	response := &controllerv1.ListBackupsResponse{
		Backups:    make([]*controllerv1.BackupSummary, 0, len(backups)),
		TotalCount: totalCount,
	}
	for _, backup := range backups {
		response.Backups = append(response.Backups, backupSummaryMessage(backup))
	}
	return response, nil
}

func (server *backupServer) GetBackup(ctx context.Context, req *controllerv1.GetBackupRequest) (*controllerv1.GetBackupResponse, error) {
	if req == nil || req.GetBackupId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "backup_id is required")
	}
	backup, err := server.db.GetBackup(ctx, req.GetBackupId())
	if err != nil {
		if errors.Is(err, store.ErrBackupNotFound) {
			return nil, rpcError(connect.CodeNotFound, err)
		}
		return nil, rpcError(connect.CodeInternal, err)
	}
	response := &controllerv1.GetBackupResponse{
		SourceRevision:    backup.SourceRevision,
		SourceFingerprint: backup.SourceFingerprint,
		BackupId:          backup.BackupID,
		TaskId:            backup.TaskID,
		ServiceName:       backup.ServiceName,
		NodeId:            backup.NodeID,
		DataName:          backup.DataName,
		Status:            backup.Status,
		StartedAt:         backup.StartedAt,
		FinishedAt:        backup.FinishedAt,
		ArtifactRef:       backup.ArtifactRef,
		ErrorSummary:      backup.ErrorSummary,
	}
	response.Actions = &controllerv1.BackupActionCapabilities{Restore: disabledCapability(reasonMissingRestoreTargetNode)}
	switch {
	case backup.Status != string(task.StatusSucceeded):
		response.Actions.Restore = disabledCapability(reasonBackupNotSucceeded)
	case strings.TrimSpace(backup.ArtifactRef) == "":
		response.Actions.Restore = disabledCapability(reasonBackupArtifactMissing)
	case server.cfg == nil:
		response.Actions.Restore = disabledCapability(reasonMissingBackupIntegration)
	default:
		source, err := server.restoreSource(ctx, backup)
		if err != nil {
			response.Actions.Restore = disabledCapability(reasonMissingRestoreDefinition)
			break
		}
		var batch []store.BackupDetail
		if action := restoreData(source, backup.DataName).Backup; action != nil {
			response.SourceStrategy = action.Strategy
			if strings.HasPrefix(action.Strategy, "files.") {
				batch, err = server.db.ListBackupsForTask(ctx, backup.TaskID)
				if err != nil {
					return nil, rpcError(connect.CodeInternal, err)
				}
			}
		}
		for _, node := range server.cfg.Nodes {
			target, _, err := server.restoreTarget(ctx, backup, source, node.ID, batch)
			if err == nil {
				response.RestoreTargets = append(response.RestoreTargets, target)
				response.Actions.Restore = enabledCapability()
			}
		}
	}
	return response, nil
}

func (server *backupServer) RestoreBackup(ctx context.Context, req *controllerv1.RestoreBackupRequest) (*controllerv1.TaskActionResponse, error) {
	if req == nil || req.GetBackupId() == "" || req.GetNodeId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "backup_id and node_id are required")
	}
	if server.cfg == nil {
		return nil, connect.NewError(connect.CodeInternal, "controller config is required")
	}
	backup, err := server.db.GetBackup(ctx, req.GetBackupId())
	if err != nil {
		if errors.Is(err, store.ErrBackupNotFound) {
			return nil, rpcError(connect.CodeNotFound, err)
		}
		return nil, rpcError(connect.CodeInternal, err)
	}
	source, err := server.restoreSource(ctx, backup)
	if err != nil {
		return nil, rpcError(connect.CodeFailedPrecondition, err)
	}
	target, params, err := server.restoreTarget(ctx, backup, source, req.NodeId, nil)
	if err != nil {
		return nil, rpcError(connect.CodeFailedPrecondition, err)
	}
	mode := req.Mode
	if mode == "" {
		if target.ModeRequired {
			return nil, connect.NewError(connect.CodeFailedPrecondition, "backup and applied configurations differ; choose backup_config or data_only. Unselected data may be incompatible")
		}
		mode = target.Modes[0]
	}
	if !slices.Contains(target.Modes, mode) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "restore mode is incompatible with the target")
	}
	plan := params.Restore
	plan.Mode = mode
	revision := backup.SourceRevision
	selected := source
	if mode == backupcfg.ModeDataOnly {
		revision, params.Fingerprint = target.AppliedRevision, target.AppliedFingerprint
		selected, err = repo.FindHistoricalServiceAtRevision(server.cfg.RepoDir, revision, params.ServiceDir)
		if err != nil {
			return nil, rpcError(connect.CodeFailedPrecondition, err)
		}
	}
	params.StopProject = repo.ComposeProjectName(selected.Meta.ProjectName, selected.Name)
	for _, id := range append([]string{backup.BackupID}, req.AdditionalBackupIds...) {
		item := backup
		if id != backup.BackupID {
			item, err = server.db.GetBackup(ctx, id)
			if err != nil {
				return nil, rpcError(connect.CodeNotFound, err)
			}
		}
		if !sameRestoreBatch(backup, item) || slices.Contains(params.DataNames, item.DataName) {
			return nil, connect.NewError(connect.CodeFailedPrecondition, "select distinct successful items from the same backup task")
		}
		includes, pg, err := restoreIncludes(source, selected, item.DataName)
		if err != nil {
			return nil, rpcError(connect.CodeFailedPrecondition, err)
		}
		if pg != (plan.Action == backupcfg.ActionImport) || (pg && len(req.AdditionalBackupIds) != 0) {
			return nil, connect.NewError(connect.CodeFailedPrecondition, "PostgreSQL requires a single-item data import")
		}
		plan.Includes = append(plan.Includes, includes...)
		plan.BackupIDs = append(plan.BackupIDs, id)
		params.DataNames = append(params.DataNames, item.DataName)
		params.RestoreItems = append(params.RestoreItems, restoreTaskItem{DataName: item.DataName, ArtifactRef: item.ArtifactRef, SourceTaskID: item.TaskID})
	}
	if err := checkRestoreOverlap(plan.Includes); err != nil {
		return nil, rpcError(connect.CodeFailedPrecondition, err)
	}
	encoded, err := json.Marshal(params)
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
	targetInstance := store.ServiceInstanceTarget{ServiceName: backup.ServiceName, NodeID: req.NodeId}
	triggeredBy, _ := rpcutil.BearerSubject(ctx)
	id := uuid.NewString()
	logPath := filepath.Join(server.cfg.LogDir, "tasks", id+".log")
	if err := os.WriteFile(logPath, nil, 0o600); err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
	createdTask, err := server.db.CreateTaskWithConstraints(ctx, task.Record{
		TaskID: id, Type: task.TypeRestore, Source: requestTaskSource(ctx), TriggeredBy: triggeredBy,
		ServiceName: backup.ServiceName, NodeID: req.NodeId, ParamsJSON: string(encoded), RepoRevision: revision, LogPath: logPath,
	}, store.TaskAdmissionConstraints{
		RequireInactiveServiceInstances: []store.ServiceInstanceTarget{targetInstance},
		EnsureServiceInstances:          []store.ServiceInstanceTarget{targetInstance},
	})
	if err != nil {
		_ = os.Remove(logPath)
		return nil, connectTaskAdmissionError(err)
	}
	notifyTaskQueue(server.taskQueue)
	return taskActionResponse(createdTask), nil
}

func backupSummaryMessage(backup store.BackupSummary) *controllerv1.BackupSummary {
	return &controllerv1.BackupSummary{
		SourceRevision:    backup.SourceRevision,
		SourceFingerprint: backup.SourceFingerprint,
		BackupId:          backup.BackupID,
		TaskId:            backup.TaskID,
		ServiceName:       backup.ServiceName,
		NodeId:            backup.NodeID,
		DataName:          backup.DataName,
		Status:            backup.Status,
		StartedAt:         backup.StartedAt,
		FinishedAt:        backup.FinishedAt,
	}
}

func (server *backupServer) restoreSource(ctx context.Context, b store.BackupDetail) (repo.Service, error) {
	if b.Status != string(task.StatusSucceeded) || strings.TrimSpace(b.ArtifactRef) == "" {
		return repo.Service{}, fmt.Errorf("backup %q has no successful artifact", b.BackupID)
	}
	if b.SourceRevision == "" || b.SourceFingerprint == "" || b.SourceDir == "" {
		return repo.Service{}, errors.New("backup has no verifiable applied configuration")
	}
	source, err := repo.FindHistoricalServiceAtRevision(server.cfg.RepoDir, b.SourceRevision, b.SourceDir)
	if err != nil {
		return repo.Service{}, err
	}
	fp, err := serviceFingerprint(ctx, server.cfg, b.SourceRevision, b.SourceDir)
	if err != nil || fp != b.SourceFingerprint || source.Name != b.ServiceName {
		return repo.Service{}, errors.New("backup configuration no longer matches its pinned version")
	}
	return source, nil
}

func (server *backupServer) restoreTarget(ctx context.Context, b store.BackupDetail, source repo.Service, node string, batch []store.BackupDetail) (*controllerv1.RestoreTarget, serviceTaskParams, error) {
	params := serviceTaskParams{ServiceDir: b.SourceDir, Fingerprint: b.SourceFingerprint}
	if guard, err := server.db.MigrationGuard(ctx, b.ServiceName, node); err != nil || guard != "" {
		return nil, params, store.ErrMigrationGuarded
	}
	if err := validateTaskTargetNode(ctx, server.db, server.cfg, node, task.TypeRestore); err != nil {
		return nil, params, err
	}
	if err := pinAppliedRustic(ctx, server.db, server.cfg, node, &params); err != nil {
		return nil, params, err
	}
	if params.RusticDir == params.ServiceDir {
		return nil, params, errors.New("restore target cannot be its own Rustic provider")
	}
	active, err := server.db.HasActiveServiceInstanceTask(ctx, b.ServiceName, node)
	if err != nil {
		return nil, params, err
	}
	if active {
		return nil, params, store.ActiveServiceInstanceTaskError{ServiceName: b.ServiceName, NodeID: node}
	}
	instance, err := server.db.GetServiceInstanceSnapshot(ctx, b.ServiceName, node)
	if err != nil && !errors.Is(err, store.ErrServiceNotFound) {
		return nil, params, err
	}
	if instance.ApplicationUnknown || (instance.Consistency != nil && instance.Consistency.RepoRevision == instance.AppliedRevision && instance.Consistency.Files.Status == store.ConsistencyDrifted) {
		return nil, params, errors.New("target applied configuration is unknown or drifted")
	}
	target := &controllerv1.RestoreTarget{NodeId: node, AppliedRevision: instance.AppliedRevision, AppliedFingerprint: instance.AppliedFingerprint}
	params.AppliedRevision, params.AppliedFingerprint = instance.AppliedRevision, instance.AppliedFingerprint
	plan := &backupcfg.RestorePlan{Action: backupcfg.ActionApply, SourceRevision: b.SourceRevision, SourceFingerprint: b.SourceFingerprint, SourceNodeID: b.NodeID, PreviousRevision: instance.AppliedRevision, PreviousFingerprint: instance.AppliedFingerprint}
	params.Restore = plan
	var local repo.Service
	if instance.AppliedRevision != "" {
		local, err = appliedService(server.cfg, instance)
		if err != nil {
			return nil, params, err
		}
		if instance.AppliedServiceDir != b.SourceDir {
			return nil, params, errors.New("backup and target service directories differ")
		}
		if _, pg, err := restoreIncludes(source, local, b.DataName); err == nil {
			target.Modes = append(target.Modes, backupcfg.ModeDataOnly)
			if pg {
				plan.Action = backupcfg.ActionImport
			}
		}
		target.ModeRequired = plan.Action != backupcfg.ActionImport && instance.AppliedFingerprint != b.SourceFingerprint
	}
	if _, pg, err := restoreIncludes(source, source, b.DataName); err == nil && !pg {
		target.Modes = append(target.Modes, backupcfg.ModeBackupConfig)
	}
	if len(target.Modes) == 0 {
		return nil, params, fmt.Errorf("no compatible restore definition for %q on %q", b.DataName, node)
	}
	if primary := restoreData(source, b.DataName).Backup; primary != nil && len(batch) > 1 {
		for _, item := range batch {
			if item.DataName == b.DataName || !sameRestoreBatch(b, item) {
				continue
			}
			choice := &controllerv1.RestoreItemChoice{BackupId: item.BackupID, DataName: item.DataName}
			for _, mode := range target.Modes {
				selected := source
				if mode == backupcfg.ModeDataOnly {
					selected = local
				}
				includes, pg, err := restoreIncludes(source, selected, item.DataName)
				if err == nil && !pg && checkRestoreOverlap(slices.Concat(primary.Include, includes)) == nil {
					choice.Modes = append(choice.Modes, mode)
				}
			}
			if len(choice.Modes) > 0 {
				target.AdditionalItems = append(target.AdditionalItems, choice)
			}
		}
	}
	return target, params, nil
}

func sameRestoreBatch(b, item store.BackupDetail) bool {
	return item.TaskID == b.TaskID && item.ServiceName == b.ServiceName && item.NodeID == b.NodeID &&
		item.SourceRevision == b.SourceRevision && item.SourceFingerprint == b.SourceFingerprint && item.SourceDir == b.SourceDir &&
		item.Status == string(task.StatusSucceeded) && strings.TrimSpace(item.ArtifactRef) != ""
}

func restoreData(service repo.Service, name string) repo.DataProtectItem {
	if data := service.Meta.DataProtect; data != nil {
		for _, item := range data.Data {
			if item.Name == name {
				return item
			}
		}
	}
	return repo.DataProtectItem{}
}

func restoreIncludes(source, target repo.Service, name string) ([]string, bool, error) {
	from, to := restoreData(source, name).Backup, restoreData(target, name).Restore
	if from != nil && to != nil {
		if from.Strategy == "database.pgdumpall" && to.Strategy == "database.pgimport" {
			return nil, true, nil
		}
		if strings.HasPrefix(from.Strategy, "files.") && strings.HasPrefix(to.Strategy, "files.") && slices.Equal(from.Include, to.Include) {
			return to.Include, false, nil
		}
	}
	return nil, false, fmt.Errorf("incompatible backup and restore definitions for %q", name)
}

func checkRestoreOverlap(includes []string) error {
	var seen []string
	for _, include := range includes {
		kind, path, err := repo.ClassifyDataInclude(include)
		if err != nil {
			return err
		}
		key := string(kind) + "/" + path + "/"
		for _, prior := range seen {
			if strings.HasPrefix(key, prior) || strings.HasPrefix(prior, key) {
				return fmt.Errorf("overlapping restore target %q", include)
			}
		}
		seen = append(seen, key)
	}
	return nil
}
