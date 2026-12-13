package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"connectrpc.com/connect/v2"
	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/internal/core/backup"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
	"github.com/google/uuid"
)

func (server *serviceCommandServer) MigrateService(ctx context.Context, req *controllerv1.MigrateServiceRequest) (*controllerv1.TaskActionResponse, error) {
	if req == nil || req.GetServiceName() == "" || req.GetSourceNodeId() == "" || req.GetTargetNodeId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "service_name, source_node_id, and target_node_id are required")
	}
	if req.GetSourceNodeId() == req.GetTargetNodeId() {
		return nil, connect.NewError(connect.CodeInvalidArgument, "source_node_id and target_node_id must differ")
	}

	if server.repoMu != nil {
		server.repoMu.Lock()
		defer server.repoMu.Unlock()
	}
	repoRevision, err := repo.CurrentRevision(server.cfg.RepoDir)
	if err != nil {
		return nil, rpcError(connect.CodeFailedPrecondition, err)
	}
	service, err := savedService(server.cfg, server.availableNodeIDs, req.GetServiceName(), repoRevision)
	if err != nil {
		return nil, rpcError(connect.CodeNotFound, err)
	}
	if !slices.Contains(service.TargetNodes, req.GetSourceNodeId()) {
		return nil, connect.Errorf(connect.CodeFailedPrecondition, "service %q is not declared on source node %q", service.Name, req.GetSourceNodeId())
	}
	if slices.Contains(service.TargetNodes, req.GetTargetNodeId()) {
		return nil, connect.Errorf(connect.CodeFailedPrecondition, "service %q is already declared on target node %q", service.Name, req.GetTargetNodeId())
	}
	if err := validateTaskTargetNode(ctx, server.db, server.cfg, req.GetSourceNodeId(), task.TypeBackup); err != nil {
		return nil, err
	}
	if err := validateTaskTargetNode(ctx, server.db, server.cfg, req.GetTargetNodeId(), task.TypeRestore); err != nil {
		return nil, err
	}
	serviceDir, err := filepath.Rel(server.cfg.RepoDir, service.Directory)
	if err != nil {
		return nil, rpcError(connect.CodeInternal, fmt.Errorf("resolve service directory: %w", err))
	}
	fingerprint, err := serviceFingerprint(ctx, server.cfg, repoRevision, serviceDir)
	if err != nil {
		return nil, rpcError(connect.CodeFailedPrecondition, err)
	}
	source, err := requireCurrentVersion(ctx, server.db, service.Name, req.GetSourceNodeId(), desiredVersion{serviceDir, fingerprint})
	if err != nil {
		return nil, rpcError(connect.CodeFailedPrecondition, err)
	}
	items, err := migrationItems(service)
	if err != nil {
		return nil, rpcError(connect.CodeFailedPrecondition, err)
	}
	target, err := server.db.GetServiceInstanceSnapshot(ctx, service.Name, req.TargetNodeId)
	if err != nil && !errors.Is(err, store.ErrServiceNotFound) {
		return nil, rpcError(connect.CodeInternal, err)
	}
	if target.ApplicationUnknown || target.RuntimeStatus == store.ServiceRuntimeRunning || target.AppliedRevision != "" && (target.AppliedServiceDir != serviceDir || target.AppliedFingerprint == "" || target.RuntimeStatus != store.ServiceRuntimeStopped) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "migration requires a new target or a stopped instance with trusted configuration in the same directory")
	}
	params := serviceTaskParams{
		StopProject: repo.ComposeProjectName(service.Meta.ProjectName, service.Name), ServiceDir: serviceDir,
		SourceNodeID: req.SourceNodeId, TargetNodeID: req.TargetNodeId,
		AppliedRevision: source.AppliedRevision, AppliedFingerprint: fingerprint,
		Migration: &backup.Migration{
			Items: items, FinalNodes: migrateTargetNodes(service.TargetNodes, req.SourceNodeId, req.TargetNodeId),
			PreviousRevision: target.AppliedRevision, PreviousFingerprint: target.AppliedFingerprint,
		},
	}
	for _, item := range items {
		params.DataNames = append(params.DataNames, item.Name)
	}
	params.Fingerprint, err = migrationFingerprint(ctx, server.cfg, repoRevision, params)
	if err != nil {
		return nil, rpcError(connect.CodeFailedPrecondition, err)
	}
	if len(items) > 0 {
		if err := pinAppliedRustic(ctx, server.db, server.cfg, req.SourceNodeId, &params); err != nil {
			return nil, rpcError(connect.CodeFailedPrecondition, err)
		}
		var provider serviceTaskParams
		if err := pinAppliedRustic(ctx, server.db, server.cfg, req.TargetNodeId, &provider); err != nil {
			return nil, rpcError(connect.CodeFailedPrecondition, err)
		}
		params.TargetRusticDir, params.TargetRusticRevision, params.TargetRusticFingerprint = provider.RusticDir, provider.RusticRevision, provider.RusticFingerprint
	}
	params.CaddyReloadDir, err = caddyReloadDir(server.cfg, server.availableNodeIDs, service)
	if err != nil {
		return nil, err
	}
	params.RusticInfra = service.Meta.Infra != nil && service.Meta.Infra.Rustic != nil
	paramsJSON, err := json.Marshal(params)
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
	return server.admitMigration(ctx, task.Record{OperationID: uuid.NewString(), Type: task.TypeMigrate, ServiceName: service.Name, ParamsJSON: string(paramsJSON), RepoRevision: repoRevision}, req.TargetNodeId)
}

func (server *serviceCommandServer) admitMigration(ctx context.Context, record task.Record, target string) (*controllerv1.TaskActionResponse, error) {
	record.TaskID = uuid.NewString()
	record.Source = requestTaskSource(ctx)
	record.TriggeredBy, _ = rpcutil.BearerSubject(ctx)
	record.LogPath = filepath.Join(server.cfg.LogDir, "tasks", record.TaskID+".log")
	if err := os.WriteFile(record.LogPath, nil, 0600); err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
	constraints := store.TaskAdmissionConstraints{RequireInactiveService: true}
	if target != "" {
		constraints.EnsureServiceInstances = []store.ServiceInstanceTarget{{ServiceName: record.ServiceName, NodeID: target}}
	}
	created, err := server.db.CreateTaskWithConstraints(ctx, record, constraints)
	if err != nil {
		_ = os.Remove(record.LogPath)
		return nil, connectTaskAdmissionError(err)
	}
	notifyTaskQueue(server.taskQueue)
	return taskActionResponse(created), nil
}

func hasTaskStepStatus(steps []task.StepRecord, stepName task.StepName, status task.Status) bool {
	for _, step := range steps {
		if step.StepName == stepName && step.Status == status {
			return true
		}
	}
	return false
}

func (executor *controllerTaskExecutor) runControllerStep(ctx context.Context, record task.Record, stepName task.StepName, run func() error) error {
	startedAt := time.Now().UTC()
	logControllerTaskStepStarted(record, stepName)
	if err := executor.db.UpsertTaskStep(ctx, task.StepRecord{TaskID: record.TaskID, StepName: stepName, Status: task.StatusRunning, StartedAt: &startedAt}); err != nil {
		return err
	}
	if err := run(); err != nil {
		return err
	}
	finishedAt := time.Now().UTC()
	if err := executor.db.UpsertTaskStep(ctx, task.StepRecord{TaskID: record.TaskID, StepName: stepName, Status: task.StatusSucceeded, StartedAt: &startedAt, FinishedAt: &finishedAt}); err != nil {
		return err
	}
	logControllerTaskStepSucceeded(record, stepName, startedAt, finishedAt)
	return nil
}

func migrateTargetNodes(nodes []string, sourceNodeID, targetNodeID string) []string {
	updated := append([]string(nil), nodes...)
	for index, nodeID := range updated {
		if nodeID == sourceNodeID {
			updated[index] = targetNodeID
			return updated
		}
	}
	return updated
}

func migrationItems(service repo.Service) ([]backup.RestoreItem, error) {
	if service.Meta.IsConfigInfra() {
		return nil, errors.New("infra.config has no runtime to stop or verify for migration")
	}
	var items []backup.RestoreItem
	var includes []string
	var enabled []repo.MigrateItem
	if service.Meta.Migrate != nil {
		enabled = service.Meta.Migrate.Data
	}
	for _, item := range enabled {
		if item.Enabled != nil && !*item.Enabled {
			continue
		}
		name := item.Name
		var from, to *repo.DataActionConfig
		if service.Meta.DataProtect != nil {
			for _, data := range service.Meta.DataProtect.Data {
				if data.Name == name {
					from, to = data.Backup, data.Restore
					break
				}
			}
		}
		fileCopy := func(action *repo.DataActionConfig) bool {
			return action != nil && (action.Strategy == "files.copy" || action.Strategy == "files.copy_after_stop")
		}
		if !fileCopy(from) || !fileCopy(to) || len(from.Include) == 0 || !slices.Equal(from.Include, to.Include) {
			return nil, fmt.Errorf("migration item %q requires files.copy or files.copy_after_stop for both backup and restore with identical includes", name)
		}
		selected := to.Include
		for _, include := range selected {
			kind, normalized, err := repo.ClassifyDataInclude(include)
			if err != nil || kind != repo.DataIncludeKindDockerVolume || normalized != include {
				return nil, fmt.Errorf("migration item %q: deploy replaces the entire service directory including %q; use a plain local named volume", name, include)
			}
		}
		includes = append(includes, selected...)
		if err := checkRestoreOverlap(includes); err != nil {
			return nil, fmt.Errorf("migration item %q: %w", name, err)
		}
		items = append(items, backup.RestoreItem{Name: name, Strategy: to.Strategy, Include: selected})
	}
	if len(items) == 0 && service.Meta.DataProtect != nil && len(service.Meta.DataProtect.Data) > 0 {
		return nil, errors.New("protected data requires at least one enabled migrate.data item")
	}
	return items, nil
}

func migrationMeta(cfg *config.ControllerConfig, revision string, p serviceTaskParams) (string, error) {
	if p.Migration == nil || len(p.Migration.FinalNodes) == 0 {
		return "", nil
	}
	path := filepath.Join(p.ServiceDir, repo.MetaFileName)
	raw, err := repo.ReadFileAtRevision(cfg.RepoDir, revision, path)
	if err != nil {
		return "", err
	}
	return repo.RewriteServiceTargetNodesContent(path, raw, p.Migration.FinalNodes, configuredNodeIDs(cfg))
}

func migrationFingerprint(ctx context.Context, cfg *config.ControllerConfig, revision string, p serviceTaskParams) (string, error) {
	meta, err := migrationMeta(cfg, revision, p)
	if err != nil {
		return "", err
	}
	extras, err := persistentServiceExtraFiles(cfg, revision, p.ServiceDir)
	if err != nil {
		return "", err
	}
	files, err := repo.ServiceManifestWithMeta(ctx, cfg.RepoDir, revision, p.ServiceDir, extras, meta)
	if err != nil {
		return "", err
	}
	return repo.ServiceFingerprint(files), nil
}

func migrationRevision(ctx context.Context, cfg *config.ControllerConfig, p serviceTaskParams, allowFinal bool) (string, bool, error) {
	revision, err := repo.CurrentRevision(cfg.RepoDir)
	if err != nil {
		return "", false, err
	}
	fp, err := serviceFingerprint(ctx, cfg, revision, p.ServiceDir)
	if err != nil {
		return "", false, err
	}
	if allowFinal && fp == p.Fingerprint {
		return revision, true, nil
	}
	if fp != p.AppliedFingerprint {
		return "", false, errors.New("migration service changed; refusing to overwrite external edits")
	}
	return revision, false, nil
}

func verifyMigrationPublication(ctx context.Context, db *store.DB, cfg *config.ControllerConfig, record task.Record, p serviceTaskParams, retry bool) error {
	_, final, err := migrationRevision(ctx, cfg, p, retry)
	if err != nil || final {
		return err
	}
	guard, err := db.MigrationGuard(ctx, record.ServiceName, p.SourceNodeID)
	if err != nil {
		return err
	}
	if guard == "" || guard != record.OperationID {
		return errors.New("migration source is not guarded; refusing publication")
	}
	return nil
}

// The child may have waited in the agent queue while an external commit changed the service.
func (server *agentReportServer) authorizeMigrationStep(ctx context.Context, child task.Record, step task.StepName) error {
	if child.Type == task.TypeRestore {
		params, err := taskParams(child.ParamsJSON)
		if err != nil {
			return err
		}
		if params.Restore != nil && params.Restore.Progress.Phase == backup.PhaseCutover {
			// Once the switch is authorized, keep accepting its durable checkpoints.
			return nil
		}
	}
	parent, err := server.db.GetTask(ctx, child.ParentTaskID)
	if err != nil {
		return err
	}
	p, err := taskParams(parent.Record.ParamsJSON)
	if err != nil || p.Migration == nil || parent.Record.Status != task.StatusRunning || child.ExecutionState != task.ExecutionAccepted {
		return errors.New("migration no longer active")
	}
	if _, _, err := migrationRevision(ctx, server.cfg, p, parent.Record.Round > 1); err != nil {
		return err
	}
	if step == task.StepComposeUp && child.Type == task.TypeDeploy {
		return server.db.BeginMigrationStartup(ctx, child.TaskID, child.ExecutionID, child.NodeID)
	}
	return nil
}

func (executor *controllerTaskExecutor) persistMigratedTargetNodes(ctx context.Context, record task.Record, p serviceTaskParams) error {
	if executor.repoMu == nil {
		return errors.New("repo mutex is not configured")
	}
	executor.repoMu.Lock()
	defer executor.repoMu.Unlock()
	server := &repoCommandServer{db: executor.db, cfg: executor.cfg, availableNodeIDs: executor.availableNodeIDs, repoMu: executor.repoMu, updateTaskIDs: []string{record.TaskID}}
	if err := server.syncRepoBeforeWrite(ctx); err != nil {
		return err
	}
	revision, final, err := migrationRevision(ctx, executor.cfg, p, true)
	if err != nil {
		return err
	}
	path := filepath.Join(p.ServiceDir, repo.MetaFileName)
	if err := server.verifyRepoWriteAllowed(ctx, path); err != nil {
		return err
	}
	state, err := server.repoSyncState(ctx)
	if err != nil {
		return err
	}
	var result repoWriteResult
	if final {
		result, err = server.finalizeRepoWrite(ctx, revision, state)
	} else {
		content, err := migrationMeta(executor.cfg, revision, p)
		if err != nil {
			return err
		}
		if err := server.verifyRepoWriteBaseRevision(revision); err != nil {
			return err
		}
		result, err = server.writeRepoFilesTransaction(ctx, []string{path}, map[string]string{path: content}, fmt.Sprintf("migrate %s from %s to %s", record.ServiceName, p.SourceNodeID, p.TargetNodeID), state, false)
		if err != nil {
			return err
		}
	}
	if err != nil {
		return err
	}
	fp, err := serviceFingerprint(ctx, executor.cfg, result.CommitID, p.ServiceDir)
	if err != nil {
		return err
	}
	if fp != p.Fingerprint {
		return errors.New("committed metadata differs from the deployed target")
	}
	if err := executor.db.ConfirmMigrationInstall(ctx, record, result.CommitID, fp); err != nil {
		return err
	}
	if result.PushError != "" {
		return errors.New("migration committed locally but push failed; retry publication")
	}
	return nil
}
