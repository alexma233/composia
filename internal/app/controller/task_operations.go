package controller

import (
	"context"
	"errors"

	"connectrpc.com/connect/v2"
	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
)

func (server *taskServer) operationDetail(ctx context.Context, op task.Operation) (*controllerv1.Operation, error) {
	result := &controllerv1.Operation{
		OperationId: op.OperationID, Type: protoTaskType(op.Type), Status: protoTaskStatus(op.Status), Round: op.Round,
		ServiceName: op.ServiceName, NodeId: op.NodeID, Source: protoTaskSource(op.Source), TriggeredBy: op.TriggeredBy,
		CreatedAt: protoTaskTime(op.CreatedAt), StartedAt: protoNullableTaskTime(op.StartedAt), FinishedAt: protoNullableTaskTime(op.FinishedAt),
		OriginalRevision: op.OriginalRevision, RepoRevision: op.RepoRevision, ErrorSummary: op.ErrorSummary,
		TotalCount: op.Total, SucceededCount: op.Succeeded, FailedCount: op.Failed, Retry: server.retryCapability(ctx, op),
	}
	latest := make(map[string]bool, len(op.Latest))
	for _, r := range op.Latest {
		latest[r.TaskID] = true
	}
	for _, r := range op.Attempts {
		entry := attemptDetail(r)
		entry.Latest = latest[r.TaskID]
		result.Attempts = append(result.Attempts, entry)
		if entry.Latest && op.Type == task.TypeMigrate {
			result.Migration = server.migrationState(ctx, r)
		}
	}
	if op.Type == task.TypeRestore {
		params, err := taskParams(op.Latest[0].ParamsJSON)
		if err != nil {
			return nil, rpcError(connect.CodeInternal, err)
		}
		if p := params.Restore; p != nil {
			result.Restore = &controllerv1.RestoreState{Mode: p.Mode, Action: p.Action, Phase: p.Progress.Phase, Targets: p.Progress.Targets, BackupIds: p.BackupIDs, SourceRevision: p.SourceRevision, PreviousRevision: p.PreviousRevision, WasRunning: p.Progress.WasRunning}
		}
	}
	return result, nil
}

func (server *taskServer) retryCapability(ctx context.Context, op task.Operation) *controllerv1.Capability {
	if op.Status != task.StatusFailed || server.cfg == nil {
		return disabledCapability("")
	}
	if _, err := server.planRetry(ctx, op); err != nil {
		return disabledCapability(reasonNodeNotEligible)
	}
	return enabledCapability()
}

func (server *taskServer) serviceCommands() *serviceCommandServer {
	return &serviceCommandServer{db: server.db, cfg: server.cfg, availableNodeIDs: server.availableNodeIDs, taskQueue: server.taskQueue, repoMu: server.repoMu}
}

func (server *taskServer) planRetry(ctx context.Context, op task.Operation) ([]task.Attempt, error) {
	failed, err := op.RetryTargets()
	if err != nil {
		return nil, err
	}
	if op.Type == task.TypeMigrate {
		next, err := server.migrationAction(ctx, failed[0], false)
		return []task.Attempt{next}, err
	}
	var pending []task.Attempt
	for _, record := range failed {
		if err := server.db.ValidateRetryTarget(ctx, record); err != nil {
			return nil, err
		}
		active, err := server.db.HasConflictingServiceInstanceTask(ctx, record.ServiceName, record.NodeID, record.Type)
		if err != nil {
			return nil, err
		}
		if active {
			return nil, store.ActiveServiceInstanceTaskError{ServiceName: record.ServiceName, NodeID: record.NodeID}
		}
		params, err := taskParams(record.ParamsJSON)
		if err != nil {
			return nil, err
		}
		if record.RepoRevision == "" || params.Fingerprint == "" || record.NodeID == "" {
			return nil, errors.New("task has no pinned configuration; start a new action")
		}
		pinned, err := serviceFingerprint(ctx, server.cfg, record.RepoRevision, params.ServiceDir)
		if err != nil || pinned != params.Fingerprint {
			return nil, errors.New("the pinned service configuration is no longer available")
		}
		if params.UpdateRepoEdit {
			steps, err := server.db.ListTaskSteps(ctx, record.TaskID)
			if err != nil {
				return nil, err
			}
			if !hasTaskStepStatus(steps, task.StepPersistRepo, task.StatusSucceeded) {
				return nil, errors.New("the image selection was not applied; start a new update from the service page")
			}
		}
		var preparation *updatePlan
		if params.UpdateBackup {
			service, err := savedService(server.cfg, server.availableNodeIDs, record.ServiceName, record.RepoRevision)
			if err != nil {
				return nil, err
			}
			backupData, err := resolveUpdateBackupDataNames(service)
			if err != nil {
				return nil, err
			}
			preparation = &updatePlan{BackupData: backupData}
		}
		options := serviceTaskCreateOptions{
			Source: requestTaskSource(ctx), AttemptOfTaskID: record.TaskID,
			RetryRevision: record.RepoRevision, RetryFingerprint: params.Fingerprint, RetryServiceDir: params.ServiceDir,
			ComposeRecreateMode: params.ComposeRecreateMode, Preparation: preparation,
			ImageNames: params.ImageNames, ImageCheckBatchID: params.ImageCheckBatchID,
		}
		targets, err := server.serviceCommands().planServiceTasks(ctx, record.ServiceName, []string{record.NodeID}, record.Type, params.DataNames, options)
		if err != nil {
			return nil, err
		}
		next := targets[0]
		planned, err := taskParams(next.ParamsJSON)
		if err != nil {
			return nil, err
		}
		if planned.Fingerprint != params.Fingerprint || planned.ServiceDir != params.ServiceDir || planned.StopProject != params.StopProject ||
			params.RusticFingerprint != planned.RusticFingerprint || params.RusticDir != planned.RusticDir {
			return nil, store.ErrAppliedVersionChanged
		}
		if record.Type == task.TypeImageCheck {
			// Discovery coordination and candidates belong to the original batch.
			next.ParamsJSON = record.ParamsJSON
		}
		if record.Type == task.TypeStop {
			next.RepoRevision = record.RepoRevision
		}
		next.OriginalRevision = record.OriginalRevision
		pending = append(pending, next)
	}
	return pending, nil
}

func (server *taskServer) RetryOperation(ctx context.Context, req *controllerv1.RetryOperationRequest) (*controllerv1.OperationActionResponse, error) {
	id := req.GetOperationId()
	if id == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "operation_id is required")
	}
	if server.repoMu != nil {
		server.repoMu.Lock()
		defer server.repoMu.Unlock()
	}
	op, err := server.db.CurrentOperation(ctx, id)
	if errors.Is(err, store.ErrTaskNotFound) {
		return nil, rpcError(connect.CodeNotFound, err)
	}
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
	if id != op.OperationID && (len(op.Latest) != 1 || op.Latest[0].TaskID != id) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "retry the failed operation, not an individual attempt")
	}
	pending, err := server.planRetry(ctx, op)
	if err != nil {
		return nil, rpcError(connect.CodeFailedPrecondition, err)
	}
	commands := server.serviceCommands()
	if op.Type == task.TypeMigrate {
		response, err := commands.admitMigration(ctx, op, pending[0], "")
		if err == nil && id == op.OperationID {
			response.Status = protoTaskStatus(task.StatusRunning)
		}
		return response, err
	}
	created, err := commands.admitServiceTasks(ctx, op, pending, "")
	if err != nil {
		return nil, err
	}
	if id == op.OperationID {
		response := taskActionResponse(created[0])
		if len(created) > 1 {
			response.AttemptId = ""
		}
		response.Status = protoTaskStatus(task.StatusRunning)
		return response, nil
	}
	return taskActionResponse(created[0]), nil
}
