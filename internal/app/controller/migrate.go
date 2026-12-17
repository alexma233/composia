package controller

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"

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

func (server *serviceCommandServer) MigrateService(ctx context.Context, req *controllerv1.MigrateServiceRequest) (*controllerv1.OperationActionResponse, error) {
	if req == nil || req.GetServiceName() == "" || req.GetSourceNodeId() == "" || req.GetTargetNodeId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "service_name, source_node_id, and target_node_id are required")
	}
	if req.GetSourceNodeId() == req.GetTargetNodeId() {
		return nil, connect.NewError(connect.CodeInvalidArgument, "source_node_id and target_node_id must differ")
	}

	release := server.catalog.beginRead()
	defer release()
	created, err := (*serviceCommands)(server).migrateService(ctx, req.ServiceName, req.SourceNodeId, req.TargetNodeId)
	if err != nil {
		return nil, err
	}
	return taskActionResponse(created), nil
}

func (server *serviceCommands) migrateService(ctx context.Context, name, sourceID, targetID string) (task.Attempt, error) {
	service, catalog, err := server.currentService(ctx, name, "")
	if err != nil {
		return task.Attempt{}, err
	}
	if !slices.Contains(service.TargetNodes, sourceID) {
		return task.Attempt{}, connect.Errorf(connect.CodeFailedPrecondition, "service %q is not declared on source node %q", service.Name, sourceID)
	}
	if slices.Contains(service.TargetNodes, targetID) {
		return task.Attempt{}, connect.Errorf(connect.CodeFailedPrecondition, "service %q is already declared on target node %q", service.Name, targetID)
	}
	if err := validateTaskTargetNode(ctx, server.db, server.cfg, sourceID, task.TypeBackup); err != nil {
		return task.Attempt{}, err
	}
	if err := validateTaskTargetNode(ctx, server.db, server.cfg, targetID, task.TypeRestore); err != nil {
		return task.Attempt{}, err
	}
	desired, err := catalog.Render(ctx, filepath.Base(service.Directory), serviceDecryptor(server.cfg))
	if err != nil {
		return task.Attempt{}, rpcError(connect.CodeFailedPrecondition, err)
	}
	serviceDir, fingerprint := desired.Directory, desired.Fingerprint
	source, err := server.db.GetServiceInstanceSnapshot(ctx, service.Name, sourceID)
	if err != nil {
		return task.Attempt{}, rpcError(connect.CodeFailedPrecondition, err)
	}
	targetPolicy, err := readServiceTarget(ctx, server.db, service.Name, sourceID, true)
	if err != nil {
		return task.Attempt{}, rpcError(connect.CodeInternal, err)
	}
	targetPolicy.current = serviceVersion(source, desiredVersion{serviceDir, fingerprint}).Status == versionCurrent
	if d := targetPolicy.check(ctx, server.db, task.TypeMigrate); d.err != nil {
		return task.Attempt{}, rpcError(connect.CodeFailedPrecondition, d.err)
	}
	if _, err := appliedRevision(ctx, server.cfg, source); err != nil {
		return task.Attempt{}, rpcError(connect.CodeFailedPrecondition, err)
	}
	items, err := migrationItems(service)
	if err != nil {
		return task.Attempt{}, rpcError(connect.CodeFailedPrecondition, err)
	}
	target, err := server.db.GetServiceInstanceSnapshot(ctx, service.Name, targetID)
	if err != nil && !errors.Is(err, store.ErrServiceNotFound) {
		return task.Attempt{}, rpcError(connect.CodeInternal, err)
	}
	if target.ApplicationUnknown || target.RuntimeStatus == store.ServiceRuntimeRunning || target.AppliedRevision != "" && (target.AppliedServiceDir != serviceDir || target.AppliedFingerprint == "" || target.RuntimeStatus != store.ServiceRuntimeStopped) {
		return task.Attempt{}, connect.NewError(connect.CodeFailedPrecondition, "migration requires a new target or a stopped instance with trusted configuration in the same directory")
	}
	if target.AppliedRevision != "" {
		if _, err := appliedRevision(ctx, server.cfg, target); err != nil {
			return task.Attempt{}, rpcError(connect.CodeFailedPrecondition, err)
		}
	}
	params := task.Plan{
		StopProject: repo.ComposeProjectName(service.Meta.ProjectName, service.Name), ServiceDir: serviceDir,
		SourceNodeID: sourceID, TargetNodeID: targetID,
		AppliedRevision: source.AppliedRevision, AppliedFingerprint: fingerprint,
		Migration: &backup.Migration{
			Items: items, FinalNodes: migrateTargetNodes(service.TargetNodes, sourceID, targetID),
			PreviousRevision: target.AppliedRevision, PreviousFingerprint: target.AppliedFingerprint,
		},
	}
	for _, item := range items {
		params.DataNames = append(params.DataNames, item.Name)
	}
	candidate, err := catalog.Candidate(ctx, desired.Directory, params.Migration.FinalNodes, server.availableNodeIDs, serviceDecryptor(server.cfg))
	if err != nil {
		return task.Attempt{}, rpcError(connect.CodeFailedPrecondition, err)
	}
	params.Fingerprint = candidate.Fingerprint
	if len(items) > 0 {
		if err := pinAppliedRustic(ctx, server.db, server.cfg, sourceID, &params); err != nil {
			return task.Attempt{}, rpcError(connect.CodeFailedPrecondition, err)
		}
		var provider task.Plan
		if err := pinAppliedRustic(ctx, server.db, server.cfg, targetID, &provider); err != nil {
			return task.Attempt{}, rpcError(connect.CodeFailedPrecondition, err)
		}
		params.TargetRusticDir, params.TargetRusticRevision, params.TargetRusticFingerprint = provider.RusticDir, provider.RusticRevision, provider.RusticFingerprint
	}
	params.CaddyReloadDir, err = caddyReloadDir(server.cfg, server.availableNodeIDs, service)
	if err != nil {
		return task.Attempt{}, err
	}
	params.RusticInfra = service.Meta.Infra != nil && service.Meta.Infra.Rustic != nil

	return server.admitMigration(ctx, task.Operation{Type: task.TypeMigrate, ServiceName: service.Name}, task.Attempt{Plan: params, RepoRevision: desired.Commit}, targetID)
}

func (server *serviceCommands) admitMigration(ctx context.Context, op task.Operation, record task.Attempt, target string) (task.Attempt, error) {
	record.TaskID = uuid.NewString()
	record.Source = requestTaskSource(ctx)
	record.TriggeredBy, _ = rpcutil.BearerSubject(ctx)
	if op.Round == 0 {
		op.Source, op.TriggeredBy = record.Source, record.TriggeredBy
	}
	record.LogPath = filepath.Join(server.cfg.LogDir, "tasks", record.TaskID+".log")
	constraints := store.TaskAdmissionConstraints{}
	if target != "" {
		constraints.EnsureServiceInstances = []store.ServiceInstanceTarget{{ServiceName: op.ServiceName, NodeID: target}}
	}
	created, err := startOperation(ctx, server.db, op, record, constraints)
	if err != nil {
		return task.Attempt{}, connectTaskAdmissionError(err)
	}
	server.taskQueue.Notify()
	return created, nil
}

func hasTaskStepStatus(steps []task.Step, stepName task.StepName, status task.Status) bool {
	for _, step := range steps {
		if step.StepName == stepName && step.Status == status {
			return true
		}
	}
	return false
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

func migrationCandidate(ctx context.Context, cfg *config.ControllerConfig, revision string, p task.Plan) (repo.ServiceRevision, error) {
	if p.Migration == nil || len(p.Migration.FinalNodes) == 0 {
		return repo.ServiceRevision{}, errors.New("missing migration topology")
	}
	pin := servicePin{commit: revision, dir: p.ServiceDir, fingerprint: p.Fingerprint}
	return pin.resolve(ctx, cfg, p.Migration.FinalNodes)
}

func migrationRevision(ctx context.Context, cfg *config.ControllerConfig, p task.Plan, allowFinal bool) (string, bool, error) {
	current, err := renderService(ctx, cfg, "HEAD", p.ServiceDir)
	if err != nil {
		return "", false, err
	}
	revision, fp := current.Commit, current.Fingerprint
	if allowFinal && fp == p.Fingerprint {
		return revision, true, nil
	}
	if fp != p.AppliedFingerprint {
		return "", false, errors.New("migration service changed; refusing to overwrite external edits")
	}
	return revision, false, nil
}

func verifyMigrationPublication(ctx context.Context, db *store.DB, cfg *config.ControllerConfig, record task.Attempt, p task.Plan, retry bool) error {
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
func (server *agentReportServer) authorizeMigrationStep(ctx context.Context, child task.Attempt, step task.StepName) error {
	if child.Type == task.TypeRestore {
		params := child.Plan
		if params.Restore != nil && params.Restore.Progress.Phase == backup.PhaseCutover {
			// Once the switch is authorized, keep accepting its durable checkpoints.
			return nil
		}
	}
	parent, err := server.db.GetTask(ctx, child.ParentTaskID)
	if err != nil {
		return err
	}
	p := parent.Record.Plan
	if p.Migration == nil || parent.Record.Status != task.StatusRunning || child.ExecutionState != task.ExecutionAccepted {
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
