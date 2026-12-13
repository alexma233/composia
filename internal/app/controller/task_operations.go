package controller

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"connectrpc.com/connect/v2"
	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
)

type taskOperation struct {
	record            task.Record
	latest            []task.Record
	succeeded, failed uint32
}

// Attempts are in admission order, including when an entire round finishes in one second.
func summarizeOperation(attempts []task.Record) taskOperation {
	first := attempts[0]
	op := taskOperation{record: task.Record{
		TaskID: first.OperationID, OperationID: first.OperationID, Round: attempts[len(attempts)-1].Round,
		Type: first.Type, ServiceName: first.ServiceName, Source: first.Source, TriggeredBy: first.TriggeredBy,
		CreatedAt: first.CreatedAt, RepoRevision: first.RepoRevision, OriginalRevision: first.OriginalRevision,
	}}
	positions := make(map[string]int)
	for _, r := range attempts {
		if r.StartedAt != nil && (op.record.StartedAt == nil || r.StartedAt.Before(*op.record.StartedAt)) {
			op.record.StartedAt = r.StartedAt
		}
		if i, ok := positions[r.NodeID]; ok {
			op.latest[i] = r
		} else {
			positions[r.NodeID] = len(op.latest)
			op.latest = append(op.latest, r)
		}
	}
	if len(op.latest) == 1 {
		op.record.NodeID = first.NodeID
	}
	var pending, running, waiting, cancelled int
	var reasons []string
	for _, r := range op.latest {
		if r.FinishedAt != nil && (op.record.FinishedAt == nil || r.FinishedAt.After(*op.record.FinishedAt)) {
			op.record.FinishedAt = r.FinishedAt
		}
		if r.OriginalRevision != op.record.OriginalRevision {
			op.record.OriginalRevision = ""
		}
		if r.RepoRevision != op.record.RepoRevision {
			op.record.RepoRevision = ""
		}
		switch r.Status {
		case task.StatusPending:
			pending++
		case task.StatusRunning:
			running++
		case task.StatusAwaitingConfirmation:
			waiting++
		case task.StatusSucceeded:
			op.succeeded++
		case task.StatusFailed:
			op.failed++
		case task.StatusCancelled:
			cancelled++
		}
		if r.Status == task.StatusFailed || r.Status == task.StatusCancelled {
			reason := r.ErrorSummary
			if reason == "" {
				reason = string(r.Status)
			}
			if r.NodeID != "" {
				reason = fmt.Sprintf("%s: %s", r.NodeID, reason)
			}
			reasons = append(reasons, reason)
		}
	}
	switch {
	case pending == len(op.latest) && op.record.Round == 1:
		op.record.Status = task.StatusPending
	case running+pending > 0:
		op.record.Status = task.StatusRunning
	case waiting > 0:
		op.record.Status = task.StatusAwaitingConfirmation
	case op.failed > 0:
		op.record.Status = task.StatusFailed
	case cancelled > 0:
		op.record.Status = task.StatusCancelled
	default:
		op.record.Status = task.StatusSucceeded
	}
	if !isTerminalTaskStatus(op.record.Status) {
		op.record.FinishedAt = nil
	}
	op.record.ErrorSummary = strings.Join(reasons, "\n")
	return op
}

func (server *taskServer) operationDetail(ctx context.Context, attempts []task.Record) (*controllerv1.GetTaskResponse, error) {
	op := summarizeOperation(attempts)
	result := taskRecordMessage(op.record)
	result.TotalCount, result.SucceededCount, result.FailedCount = uint32(len(op.latest)), op.succeeded, op.failed
	result.Retry = server.retryCapability(ctx, op)
	nodes := make(map[string]*controllerv1.TaskNode)
	for _, record := range attempts {
		steps, err := server.db.ListTaskSteps(ctx, record.TaskID)
		if err != nil {
			return nil, rpcError(connect.CodeInternal, err)
		}
		entry, err := server.executionDetail(ctx, store.TaskDetail{Record: record, Steps: steps})
		if err != nil {
			return nil, err
		}
		if len(op.latest) == 1 {
			result.Attempts = append(result.Attempts, entry)
			result.Steps, result.ResultRevision = entry.Steps, entry.ResultRevision
			result.Migration = entry.Migration
			result.ExecutionState, result.LeaseExpiresAt = entry.ExecutionState, entry.LeaseExpiresAt
			continue
		}
		node := nodes[record.NodeID]
		if node == nil {
			node = &controllerv1.TaskNode{NodeId: record.NodeID}
			nodes[record.NodeID] = node
			result.Nodes = append(result.Nodes, node)
		}
		node.Attempts = append(node.Attempts, entry)
	}
	return result, nil
}

func (server *taskServer) retryCapability(ctx context.Context, op taskOperation) *controllerv1.Capability {
	if op.record.Status != task.StatusFailed || server.cfg == nil {
		return disabledCapability("")
	}
	if _, _, err := server.planRetry(ctx, op); err != nil {
		return disabledCapability(reasonNodeNotEligible)
	}
	return enabledCapability()
}

func (server *taskServer) serviceCommands() *serviceCommandServer {
	return &serviceCommandServer{db: server.db, cfg: server.cfg, availableNodeIDs: server.availableNodeIDs, taskQueue: server.taskQueue, taskResults: server.taskResults, repoMu: server.repoMu, startUpdatePreparation: server.startUpdatePreparation}
}

func (server *taskServer) planRetry(ctx context.Context, op taskOperation) ([]task.Record, []string, error) {
	if op.record.Status != task.StatusFailed || op.record.OperationID == "" {
		return nil, nil, errors.New("only failed operations can be retried")
	}
	switch op.record.Type {
	case task.TypeMigrate:
		next, err := server.migrationAction(ctx, op.latest[0], false)
		return []task.Record{next}, nil, err
	case task.TypeDeploy, task.TypeUpdate, task.TypeBackup, task.TypeStop, task.TypeRestart, task.TypeImageCheck:
	default:
		return nil, nil, fmt.Errorf("task type %q cannot be retried", op.record.Type)
	}
	var pending []task.Record
	var backupData []string
	for _, record := range op.latest {
		if record.Status != task.StatusFailed {
			continue
		}
		if err := server.db.ValidateRetryTarget(ctx, record); err != nil {
			return nil, nil, err
		}
		active, err := server.db.HasConflictingServiceInstanceTask(ctx, record.ServiceName, record.NodeID, record.Type)
		if err != nil {
			return nil, nil, err
		}
		if active {
			return nil, nil, store.ActiveServiceInstanceTaskError{ServiceName: record.ServiceName, NodeID: record.NodeID}
		}
		params, err := taskParams(record.ParamsJSON)
		if err != nil {
			return nil, nil, err
		}
		if record.RepoRevision == "" || params.Fingerprint == "" || record.NodeID == "" {
			return nil, nil, errors.New("task has no pinned configuration; start a new action")
		}
		pinned, err := serviceFingerprint(ctx, server.cfg, record.RepoRevision, params.ServiceDir)
		if err != nil || pinned != params.Fingerprint {
			return nil, nil, errors.New("the pinned service configuration is no longer available")
		}
		if params.UpdateRepoEdit {
			steps, err := server.db.ListTaskSteps(ctx, record.TaskID)
			if err != nil {
				return nil, nil, err
			}
			if !hasTaskStepStatus(steps, task.StepPersistRepo, task.StatusSucceeded) {
				return nil, nil, errors.New("the image selection was not applied; start a new update from the service page")
			}
		}
		if params.UpdateBackup {
			service, err := savedService(server.cfg, server.availableNodeIDs, record.ServiceName, record.RepoRevision)
			if err != nil {
				return nil, nil, err
			}
			backupData, err = resolveUpdateBackupDataNames(service)
			if err != nil {
				return nil, nil, err
			}
		}
		options := serviceTaskCreateOptions{
			Source: requestTaskSource(ctx), AttemptOfTaskID: record.TaskID,
			RetryRevision: record.RepoRevision, RetryFingerprint: params.Fingerprint, RetryServiceDir: params.ServiceDir,
			ComposeRecreateMode: params.ComposeRecreateMode, PrepareBackup: params.UpdateBackup,
			ImageNames: params.ImageNames, ImageCheckBatchID: params.ImageCheckBatchID,
		}
		targets, err := server.serviceCommands().planServiceTasks(ctx, record.ServiceName, []string{record.NodeID}, record.Type, params.DataNames, options)
		if err != nil {
			return nil, nil, err
		}
		next := targets[0]
		planned, err := taskParams(next.ParamsJSON)
		if err != nil {
			return nil, nil, err
		}
		if planned.Fingerprint != params.Fingerprint || planned.ServiceDir != params.ServiceDir || planned.StopProject != params.StopProject ||
			params.RusticFingerprint != planned.RusticFingerprint || params.RusticDir != planned.RusticDir {
			return nil, nil, store.ErrAppliedVersionChanged
		}
		if record.Type == task.TypeImageCheck {
			// Discovery coordination and candidates belong to the original batch.
			next.ParamsJSON = record.ParamsJSON
		}
		if record.Type == task.TypeStop {
			next.RepoRevision = record.RepoRevision
		}
		next.OperationID, next.Round = record.OperationID, op.record.Round+1
		next.OriginalRevision = record.OriginalRevision
		pending = append(pending, next)
	}
	return pending, backupData, nil
}

func (server *taskServer) RunTaskAgain(ctx context.Context, req *controllerv1.RunTaskAgainRequest) (*controllerv1.TaskActionResponse, error) {
	id := req.GetTaskId()
	if id == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "task_id is required")
	}
	if server.repoMu != nil {
		server.repoMu.Lock()
		defer server.repoMu.Unlock()
	}
	attempts, err := server.db.OperationAttempts(ctx, id, 0)
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
	if len(attempts) == 0 {
		detail, err := server.db.GetTask(ctx, id)
		if err != nil {
			return nil, rpcError(connect.CodeNotFound, err)
		}
		if detail.Record.OperationID != "" {
			attempts, err = server.db.OperationAttempts(ctx, detail.Record.OperationID, 0)
			if err != nil {
				return nil, rpcError(connect.CodeInternal, err)
			}
		}
		if len(attempts) == 0 || len(summarizeOperation(attempts).latest) != 1 || attempts[len(attempts)-1].TaskID != id {
			return nil, connect.NewError(connect.CodeFailedPrecondition, "retry the failed operation, not an individual execution")
		}
	}
	op := summarizeOperation(attempts)
	pending, backupData, err := server.planRetry(ctx, op)
	if err != nil {
		return nil, rpcError(connect.CodeFailedPrecondition, err)
	}
	commands := server.serviceCommands()
	if op.record.Type == task.TypeMigrate {
		response, err := commands.admitMigration(ctx, pending[0], "")
		if err == nil && id == op.record.OperationID {
			response.TaskId = id
			response.Status = protoTaskStatus(task.StatusRunning)
		}
		return response, err
	}
	created, err := commands.admitServiceTasks(ctx, pending, "")
	if err != nil {
		return nil, err
	}
	if len(backupData) > 0 {
		if _, _, err := commands.startPreparedUpdates(ctx, created, backupData, nil); err != nil {
			return nil, err
		}
	}
	if id == op.record.OperationID {
		op.record.Status = task.StatusRunning
		return taskActionResponse(op.record), nil
	}
	return taskActionResponse(created[0]), nil
}
