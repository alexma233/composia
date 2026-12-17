package controller

import (
	"context"
	"errors"
	"slices"

	"connectrpc.com/connect/v2"
	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
)

func (server *taskServer) CreateMigrationRollback(ctx context.Context, req *controllerv1.CreateMigrationRollbackRequest) (*controllerv1.OperationActionResponse, error) {
	if req.GetOperationId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "operation_id is required")
	}
	if !req.DeploySource || req.RollbackDns || req.StopTarget || req.CleanupTarget {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "only explicit source resume (deploy_source alone) is supported; automatic rollback and target changes are unsafe")
	}
	if server.repoMu != nil {
		server.repoMu.Lock()
		defer server.repoMu.Unlock()
	}
	record, err := server.currentMigration(ctx, req.OperationId)
	if err != nil {
		return nil, err
	}
	next, err := server.migrationAction(ctx, record, true)
	if err != nil {
		return nil, rpcError(connect.CodeFailedPrecondition, err)
	}
	return server.serviceCommands().admitMigration(ctx, task.Operation{Type: task.TypeMigrateRollback, ServiceName: next.ServiceName}, next, "")
}

func (server *taskServer) currentMigration(ctx context.Context, id string) (task.Attempt, error) {
	op, err := server.db.CurrentOperation(ctx, id)
	if errors.Is(err, store.ErrTaskNotFound) {
		return task.Attempt{}, rpcError(connect.CodeNotFound, err)
	}
	if err != nil {
		return task.Attempt{}, rpcError(connect.CodeInternal, err)
	}
	if op.Type != task.TypeMigrate || len(op.Latest) != 1 || (id != op.OperationID && id != op.Latest[0].TaskID) {
		return task.Attempt{}, connect.NewError(connect.CodeFailedPrecondition, "expected the current migration")
	}
	return op.Latest[0], nil
}

func (server *taskServer) migrationAction(ctx context.Context, r task.Attempt, resume bool) (task.Attempt, error) {
	var next task.Attempt
	if server.cfg == nil || r.Type != task.TypeMigrate || r.ParentTaskID != "" || r.Status != task.StatusFailed || r.OperationID == "" {
		return next, errors.New("not a failed migration operation")
	}
	if err := server.db.ValidateMigrationAction(ctx, r.TaskID); err != nil {
		return next, err
	}
	p, err := taskParams(r.ParamsJSON)
	if err != nil || p.Migration == nil || p.Fingerprint == "" || p.AppliedRevision == "" {
		return next, errors.New("no pinned migration evidence")
	}
	if resume {
		if _, _, err := migrationRevision(ctx, server.cfg, p, false); err != nil {
			return next, err
		}
	} else if err := verifyMigrationPublication(ctx, server.db, server.cfg, r, p, true); err != nil {
		return next, err
	}
	if fp, err := migrationFingerprint(ctx, server.cfg, r.RepoRevision, p); err != nil || fp != p.Fingerprint {
		return next, store.ErrAppliedVersionChanged
	}
	source, err := requireCurrentVersion(ctx, server.db, r.ServiceName, p.SourceNodeID, desiredVersion{p.ServiceDir, p.AppliedFingerprint})
	if err != nil {
		return next, err
	}
	if source.AppliedRevision != p.AppliedRevision || source.RuntimeStatus != store.ServiceRuntimeStopped {
		return next, errors.New("source must still be stopped and unchanged")
	}
	for _, node := range []string{p.SourceNodeID, p.TargetNodeID} {
		if err := validateTaskTargetNode(ctx, server.db, server.cfg, node, task.TypeDeploy); err != nil {
			return next, err
		}
	}
	next = task.Attempt{Type: task.TypeMigrate, ServiceName: r.ServiceName, AttemptOfTaskID: r.TaskID, RepoRevision: r.RepoRevision, OriginalRevision: r.OriginalRevision, ParamsJSON: r.ParamsJSON}
	if resume {
		if r.Round != 1 || !p.Migration.Source.WasRunning || p.Migration.Source.Digest == "" {
			return task.Attempt{}, errors.New("source was not running or stopped data cannot be verified")
		}
		stop, err := server.db.GetTaskChild(ctx, r.TaskID, task.TypeStop)
		if err != nil || stop.Status != task.StatusSucceeded || stop.ExecutionState != task.ExecutionCompleted {
			return task.Attempt{}, errors.New("source stop was not confirmed")
		}
		if _, err := server.db.GetTaskChild(ctx, r.TaskID, task.TypeDeploy); !errors.Is(err, store.ErrTaskNotFound) {
			return task.Attempt{}, errors.New("target might have accepted writes; preserve both copies and reconcile manually")
		}
		restore, err := server.db.GetTaskChild(ctx, r.TaskID, task.TypeRestore)
		if err == nil {
			cp, err := taskParams(restore.ParamsJSON)
			if err != nil || cp.Restore == nil || restore.ExecutionState != task.ExecutionCompleted {
				return task.Attempt{}, errors.New("target restore outcome uncertain")
			}
			if cp.Restore.Progress.Phase != "" && cp.Restore.Progress.Phase != "staging" && (restore.Status != task.StatusSucceeded || p.Migration.TargetDigest == "") {
				return task.Attempt{}, errors.New("target cutover cannot be verified")
			}
		} else if !errors.Is(err, store.ErrTaskNotFound) {
			return task.Attempt{}, err
		}
		target, err := server.db.GetServiceInstanceSnapshot(ctx, r.ServiceName, p.TargetNodeID)
		if err != nil || target.RuntimeStatus == store.ServiceRuntimeRunning {
			return task.Attempt{}, errors.New("target may be running")
		}
		next.Type = task.TypeMigrateRollback
		return next, nil
	}
	if ok, err := server.db.VerifiedMigrationTarget(ctx, r.OperationID); err != nil {
		return next, err
	} else if !ok {
		return next, errors.New("retry requires a verified, running target deployment")
	}
	return next, nil
}

func (server *taskServer) migrationState(ctx context.Context, r task.Attempt) *controllerv1.MigrationState {
	p, err := taskParams(r.ParamsJSON)
	if err != nil || p.Migration == nil {
		return nil
	}
	state := &controllerv1.MigrationState{SourceNodeId: p.SourceNodeID, TargetNodeId: p.TargetNodeID, SourceWasRunning: p.Migration.Source.WasRunning, ConfigOnly: len(p.Migration.Items) == 0, ResumeSource: disabledCapability("")}
	if source, err := server.db.GetServiceInstanceSnapshot(ctx, r.ServiceName, p.SourceNodeID); err == nil {
		state.SourceRuntime = source.RuntimeStatus
	}
	if target, err := server.db.GetServiceInstanceSnapshot(ctx, r.ServiceName, p.TargetNodeID); err == nil {
		state.TargetRuntime = target.RuntimeStatus
	}
	state.ReconciledBy = p.ReconciledBy
	if guard, err := server.db.MigrationGuard(ctx, r.ServiceName, p.SourceNodeID); err == nil && guard != "" && guard == r.OperationID {
		state.SourceGuarded = true
		if ok, _ := server.db.CanAcknowledgeMigration(ctx, r.TaskID); ok && server.sourceSelected(r, p) {
			state.AcknowledgeMigration = enabledCapability()
		}
	}
	deployed := slices.ContainsFunc(r.Steps, func(s task.Step) bool {
		return s.Delegated != nil && s.Delegated.Type == task.TypeDeploy
	})
	state.TargetMayHaveWrites = r.Round > 1 || deployed || state.TargetRuntime == store.ServiceRuntimeRunning
	if !state.TargetMayHaveWrites && r.Status == task.StatusFailed {
		if _, err := server.migrationAction(ctx, r, true); err == nil {
			state.ResumeSource = enabledCapability()
		}
	}
	return state
}

func (server *taskServer) sourceSelected(r task.Attempt, p serviceTaskParams) bool {
	if server.cfg == nil {
		return false
	}
	revision, err := repo.CurrentRevision(server.cfg.RepoDir)
	if err != nil {
		return false
	}
	service, err := savedService(server.cfg, server.availableNodeIDs, r.ServiceName, revision)
	return err == nil && slices.Contains(service.TargetNodes, p.SourceNodeID) && !slices.Contains(service.TargetNodes, p.TargetNodeID)
}

func (server *taskServer) acknowledgeMigration(ctx context.Context, id string) (*controllerv1.OperationActionResponse, error) {
	actor, ok := rpcutil.BearerSubject(ctx)
	if !ok || actor == "" {
		return nil, connect.NewError(connect.CodeUnauthenticated, "an authenticated operator is required")
	}
	if server.repoMu != nil {
		server.repoMu.Lock()
		defer server.repoMu.Unlock()
	}
	r, err := server.currentMigration(ctx, id)
	if err != nil {
		return nil, err
	}
	p, err := taskParams(r.ParamsJSON)
	if err != nil || r.Type != task.TypeMigrate || r.Status != task.StatusFailed || p.Migration == nil || !server.sourceSelected(r, p) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "Git must declare the source and exclude the target of this failed migration")
	}
	if err := server.db.AcknowledgeMigration(ctx, r.TaskID, actor); err != nil {
		return nil, rpcError(connect.CodeFailedPrecondition, err)
	}
	return taskActionResponse(r), nil
}
