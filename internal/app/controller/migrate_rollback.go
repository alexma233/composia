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
	"forgejo.alexma.top/alexma233/composia/internal/core/notify"
	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
	"github.com/google/uuid"
)

func (server *taskServer) CreateMigrationRollback(ctx context.Context, req *controllerv1.CreateMigrationRollbackRequest) (*controllerv1.TaskActionResponse, error) {
	if req == nil || req.GetTaskId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "task_id is required")
	}
	if req.GetCleanupTarget() {
		return nil, connect.NewError(connect.CodeUnimplemented, "cleanup_target is not implemented yet")
	}
	if !req.GetRollbackDns() && !req.GetDeploySource() && !req.GetStopTarget() {
		return nil, connect.NewError(connect.CodeInvalidArgument, "at least one rollback action is required")
	}

	detail, err := server.db.GetTask(ctx, req.GetTaskId())
	if err != nil {
		if errors.Is(err, store.ErrTaskNotFound) {
			return nil, rpcError(connect.CodeNotFound, err)
		}
		return nil, rpcError(connect.CodeInternal, err)
	}
	if detail.Record.Type != task.TypeMigrate {
		return nil, connect.Errorf(connect.CodeFailedPrecondition, "task type %q does not support migration rollback", detail.Record.Type)
	}
	if detail.Record.Status != task.StatusAwaitingConfirmation && detail.Record.Status != task.StatusCancelled && detail.Record.Status != task.StatusFailed {
		return nil, connect.Errorf(connect.CodeFailedPrecondition, "task %q is not eligible for rollback", detail.Record.TaskID)
	}

	params, err := taskParams(detail.Record.ParamsJSON)
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
	if params.ServiceDir == "" || params.SourceNodeID == "" || params.TargetNodeID == "" {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "migrate task is missing service_dir or source/target node ids")
	}
	if err := validateMigrationRollbackActions(ctx, server.db, req, detail); err != nil {
		return nil, err
	}

	if detail.Record.Status == task.StatusAwaitingConfirmation {
		if err := server.cancelAwaitingMigrationForRollback(ctx, detail); err != nil {
			return nil, err
		}
	}

	rollbackParams := serviceTaskParams{
		ServiceDir:            params.ServiceDir,
		SourceNodeID:          params.SourceNodeID,
		TargetNodeID:          params.TargetNodeID,
		OriginalMigrateTaskID: detail.Record.TaskID,
		RollbackDNS:           req.GetRollbackDns(),
		DeploySource:          req.GetDeploySource(),
		StopTarget:            req.GetStopTarget(),
		CleanupTarget:         req.GetCleanupTarget(),
	}
	paramsJSON, err := json.Marshal(rollbackParams)
	if err != nil {
		return nil, rpcError(connect.CodeInternal, fmt.Errorf("encode rollback task params: %w", err))
	}
	triggeredBy, _ := rpcutil.BearerSubject(ctx)
	taskID := uuid.NewString()
	createdTask, err := server.db.CreateTaskWithConstraints(ctx, task.Record{
		TaskID:          taskID,
		Type:            task.TypeMigrateRollback,
		Source:          requestTaskSource(ctx),
		TriggeredBy:     triggeredBy,
		ServiceName:     detail.Record.ServiceName,
		Status:          task.StatusPending,
		ParamsJSON:      string(paramsJSON),
		RepoRevision:    detail.Record.RepoRevision,
		AttemptOfTaskID: detail.Record.TaskID,
		LogPath:         filepath.Join(server.cfg.LogDir, "tasks", taskID+".log"),
	}, store.TaskAdmissionConstraints{RequireInactiveService: true})
	if err != nil {
		return nil, connectTaskAdmissionError(err)
	}
	if err := os.WriteFile(createdTask.LogPath, []byte(""), 0o600); err != nil {
		return nil, rpcError(connect.CodeInternal, fmt.Errorf("create task log file: %w", err))
	}
	notifyTaskQueue(server.taskQueue)
	return taskActionResponse(createdTask), nil
}

func validateMigrationRollbackActions(ctx context.Context, db *store.DB, req *controllerv1.CreateMigrationRollbackRequest, detail store.TaskDetail) error {
	if req.GetRollbackDns() && !hasTaskStepStatus(detail.Steps, task.StepDNSUpdate, task.StatusSucceeded) {
		return connect.NewError(connect.CodeFailedPrecondition, "rollback_dns requires a succeeded dns_update step")
	}
	for _, action := range []struct {
		requested bool
		kind      task.Type
		message   string
	}{
		{req.GetDeploySource(), task.TypeStop, "deploy_source requires the source to have stopped"},
		{req.GetStopTarget(), task.TypeDeploy, "stop_target requires the target to have been deployed"},
	} {
		name := workflowStepForChild(action.kind)
		if !action.requested || hasTaskStepStatus(detail.Steps, name, task.StatusSucceeded) {
			continue
		}
		child, err := db.GetTaskChild(ctx, detail.Record.TaskID, action.kind)
		if errors.Is(err, store.ErrTaskNotFound) {
			return connect.NewError(connect.CodeFailedPrecondition, action.message)
		}
		if err != nil {
			return rpcError(connect.CodeInternal, err)
		}
		steps, err := db.ListTaskSteps(ctx, child.TaskID)
		if err != nil {
			return rpcError(connect.CodeInternal, err)
		}
		// Ingress can fail after the runtime changed, including for infra.config without Compose.
		if !hasTaskStepStatus(steps, name, task.StatusSucceeded) &&
			!slices.ContainsFunc(steps, func(step task.StepRecord) bool {
				return step.StepName == task.StepCaddySync || step.StepName == task.StepCaddyReload || step.StepName == task.StepCloudflareTunnelSync
			}) {
			return connect.NewError(connect.CodeFailedPrecondition, action.message)
		}
	}
	return nil
}

func (server *taskServer) cancelAwaitingMigrationForRollback(ctx context.Context, detail store.TaskDetail) error {
	finishedAt := time.Now().UTC()
	if err := appendTaskLogRaw(detail.Record.LogPath, "migration rollback requested; cancelling awaiting migration before rollback\n"); err != nil {
		return rpcError(connect.CodeInternal, err)
	}
	if err := server.db.UpsertTaskStep(ctx, task.StepRecord{TaskID: detail.Record.TaskID, StepName: task.StepAwaitingConfirmation, Status: task.StatusCancelled, StartedAt: findTaskStepStartedAt(detail.Steps, task.StepAwaitingConfirmation), FinishedAt: &finishedAt}); err != nil {
		return rpcError(connect.CodeInternal, err)
	}
	if err := server.db.CompleteTask(ctx, detail.Record.TaskID, task.StatusCancelled, finishedAt, "migration rollback requested"); err != nil {
		return rpcError(connect.CodeInternal, err)
	}
	detail.Record.Status = task.StatusCancelled
	detail.Record.FinishedAt = &finishedAt
	detail.Record.ErrorSummary = "migration rollback requested"
	notifyTaskResult(server.taskResults, detail.Record.TaskID)
	dispatchTaskRecordNotification(server.notifier, notify.EventTaskCancelled, detail.Record)
	return nil
}

func (executor *controllerTaskExecutor) executeMigrateRollbackTask(ctx context.Context, record task.Record) error {
	params, err := taskParams(record.ParamsJSON)
	if err != nil {
		return executor.failControllerTask(ctx, record, task.StepFinalize, err)
	}
	if params.ServiceDir == "" || params.SourceNodeID == "" || params.TargetNodeID == "" || params.OriginalMigrateTaskID == "" {
		return executor.failControllerTask(ctx, record, task.StepFinalize, errors.New("migrate rollback task is missing service_dir, source/target node ids, or original task id"))
	}
	service, err := repo.FindServiceAtRevision(executor.cfg.RepoDir, record.RepoRevision, params.ServiceDir, executor.availableNodeIDs)
	if err != nil {
		return executor.failControllerTask(ctx, record, task.StepFinalize, err)
	}
	if err := appendTaskLogRaw(record.LogPath, fmt.Sprintf("starting migrate rollback task for service=%s source=%s target=%s original_task=%s rollback_dns=%t deploy_source=%t stop_target=%t\n", record.ServiceName, params.SourceNodeID, params.TargetNodeID, params.OriginalMigrateTaskID, params.RollbackDNS, params.DeploySource, params.StopTarget)); err != nil {
		return executor.failControllerTask(ctx, record, task.StepFinalize, err)
	}

	if params.RollbackDNS {
		if err := executor.runControllerStep(ctx, record, task.StepDNSUpdate, func() error {
			if service.Meta.Network == nil || service.Meta.Network.DNS == nil || len(service.Meta.Network.DNS.Entries()) == 0 {
				return errors.New("service does not declare network.dns")
			}
			return executor.syncServiceDNSForService(ctx, service, record.LogPath)
		}); err != nil {
			return executor.failControllerTask(ctx, record, task.StepDNSUpdate, err)
		}
	}

	if params.DeploySource {
		if err := executor.runControllerStep(ctx, record, task.StepComposeUp, func() error {
			deployTask, err := executor.createMigrationChild(ctx, record, service, params.SourceNodeID, task.TypeDeploy, serviceTaskParams{ServiceDir: params.ServiceDir})
			if err != nil {
				return err
			}
			return executor.waitTask(ctx, deployTask.TaskID, 10*time.Minute)
		}); err != nil {
			return executor.failControllerTask(ctx, record, task.StepComposeUp, err)
		}
	}

	if params.StopTarget {
		if err := executor.runControllerStep(ctx, record, task.StepComposeDown, func() error {
			stopTask, err := executor.createMigrationChild(ctx, record, service, params.TargetNodeID, task.TypeStop, serviceTaskParams{ServiceDir: params.ServiceDir})
			if err != nil {
				return err
			}
			return executor.waitTask(ctx, stopTask.TaskID, 10*time.Minute)
		}); err != nil {
			return executor.failControllerTask(ctx, record, task.StepComposeDown, err)
		}
	}

	startedAt := time.Now().UTC()
	logControllerTaskStepStarted(record, task.StepFinalize)
	finishedAt := startedAt
	if err := executor.db.UpsertTaskStep(ctx, task.StepRecord{TaskID: record.TaskID, StepName: task.StepFinalize, Status: task.StatusSucceeded, StartedAt: &startedAt, FinishedAt: &finishedAt}); err != nil {
		return executor.failControllerTask(ctx, record, task.StepFinalize, err)
	}
	logControllerTaskStepSucceeded(record, task.StepFinalize, startedAt, finishedAt)
	if err := appendTaskLogRaw(record.LogPath, "migrate rollback task finished successfully\n"); err != nil {
		return executor.failControllerTask(ctx, record, task.StepFinalize, err)
	}
	if err := executor.db.CompleteTask(ctx, record.TaskID, task.StatusSucceeded, finishedAt, ""); err != nil {
		return err
	}
	record.Status = task.StatusSucceeded
	record.FinishedAt = &finishedAt
	notifyTaskResult(executor.taskResults, record.TaskID)
	dispatchTaskRecordNotification(executor.notifier, notify.EventTaskCompleted, record)
	logControllerTaskFinished(record, finishedAt)
	return nil
}
