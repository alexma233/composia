package controller

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect/v2"

	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1/controllerv1connect"
	"forgejo.alexma.top/alexma233/composia/internal/core/backup"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
)

type taskServer struct {
	db                     *store.DB
	cfg                    *config.ControllerConfig
	availableNodeIDs       map[string]struct{}
	taskQueue              *taskQueueNotifier
	taskResults            *taskResultNotifier
	repoMu                 *sync.Mutex
	startUpdatePreparation func(func(context.Context))
}

const (
	confirmationDecisionApprove = "approve"
	confirmationDecisionReject  = "reject"
)

func (server *taskServer) ListTasks(ctx context.Context, req *controllerv1.ListTasksRequest) (*controllerv1.ListTasksResponse, error) {
	if req == nil {
		req = &controllerv1.ListTasksRequest{}
	}

	page, limit := req.GetPage(), req.GetPageSize()
	exclude := taskStatusesFromProto(req.GetExcludeStatus())
	if req.GetActionableOnly() {
		page, limit = 1, ^uint32(0)
		exclude = append(exclude, string(task.StatusSucceeded), string(task.StatusCancelled))
	}
	tasks, totalCount, err := server.db.ListTasks(ctx, taskStatusesFromProto(req.GetStatus()), req.GetServiceName(), req.GetNodeId(), taskTypesFromProto(req.GetType()), exclude, req.GetExcludeServiceName(), req.GetExcludeNodeId(), taskTypesFromProto(req.GetExcludeType()), page, limit)
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}

	response := &controllerv1.ListTasksResponse{
		Tasks:      make([]*controllerv1.TaskSummary, 0, len(tasks)),
		TotalCount: totalCount,
	}
	for _, record := range tasks {
		summary := taskSummaryMessage(record)
		if task.Status(record.Status) == task.StatusFailed {
			attempts, err := server.db.OperationAttempts(ctx, record.TaskID, 0)
			if err != nil {
				return nil, rpcError(connect.CodeInternal, err)
			}
			if len(attempts) > 0 {
				summary.Retry = server.retryCapability(ctx, summarizeOperation(attempts))
				if task.Type(record.Type) == task.TypeMigrate {
					migration := server.migrationState(ctx, attempts[len(attempts)-1])
					summary.ResumeSource = migration.GetResumeSource()
					summary.AcknowledgeMigration = migration.GetAcknowledgeMigration()
				}
			}
			if req.GetActionableOnly() && !summary.GetRetry().GetEnabled() && !summary.GetResumeSource().GetEnabled() && !summary.GetAcknowledgeMigration().GetEnabled() {
				continue
			}
		}
		response.Tasks = append(response.Tasks, summary)
	}

	if req.GetActionableOnly() {
		response.TotalCount = uint32(len(response.Tasks))
	}
	return response, nil
}

func taskSummaryMessage(record store.TaskSummary) *controllerv1.TaskSummary {
	createdAt, _ := time.Parse(time.RFC3339, record.CreatedAt)
	return &controllerv1.TaskSummary{
		TaskId:         record.TaskID,
		Type:           protoTaskType(task.Type(record.Type)),
		Status:         protoTaskStatus(task.Status(record.Status)),
		ServiceName:    record.ServiceName,
		NodeId:         record.NodeID,
		CreatedAt:      protoTaskTime(createdAt),
		TotalCount:     record.TotalCount,
		SucceededCount: record.SucceededCount,
		FailedCount:    record.FailedCount,
		Round:          record.Round,
	}
}

func (server *taskServer) GetTask(ctx context.Context, req *controllerv1.GetTaskRequest) (*controllerv1.GetTaskResponse, error) {
	if req == nil || req.GetTaskId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "task_id is required")
	}

	attempts, err := server.db.OperationAttempts(ctx, req.GetTaskId(), 0)
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
	if len(attempts) > 0 {
		return server.operationDetail(ctx, attempts)
	}
	detail, err := server.db.GetTask(ctx, req.GetTaskId())
	if err != nil {
		if errors.Is(err, store.ErrTaskNotFound) {
			return nil, rpcError(connect.CodeNotFound, err)
		}
		return nil, rpcError(connect.CodeInternal, err)
	}

	return server.executionDetail(ctx, detail)
}

func taskRecordMessage(record task.Record) *controllerv1.GetTaskResponse {
	return &controllerv1.GetTaskResponse{
		OperationId:      record.OperationID,
		Round:            record.Round,
		OriginalRevision: record.OriginalRevision,
		TaskId:           record.TaskID,
		Type:             protoTaskType(record.Type),
		Source:           protoTaskSource(record.Source),
		ServiceName:      record.ServiceName,
		NodeId:           record.NodeID,
		Status:           protoTaskStatus(record.Status),
		CreatedAt:        protoTaskTime(record.CreatedAt),
		StartedAt:        protoNullableTaskTime(record.StartedAt),
		FinishedAt:       protoNullableTaskTime(record.FinishedAt),
		RepoRevision:     record.RepoRevision,
		ErrorSummary:     record.ErrorSummary,
		TriggeredBy:      record.TriggeredBy,
		ResultRevision:   record.ResultRevision,
		AttemptOfTaskId:  record.AttemptOfTaskID,
		ExecutionState:   string(record.ExecutionState),
		LeaseExpiresAt:   protoNullableTaskTime(record.LeaseExpiresAt),
	}
}

func (server *taskServer) executionDetail(ctx context.Context, detail store.TaskDetail) (*controllerv1.GetTaskResponse, error) {
	response := taskRecordMessage(detail.Record)
	if detail.Record.Type == task.TypeMigrate && detail.Record.ParentTaskID == "" {
		response.Migration = server.migrationState(ctx, detail.Record)
	}
	if detail.Record.Type == task.TypeRestore {
		params, err := taskParams(detail.Record.ParamsJSON)
		if err != nil {
			return nil, rpcError(connect.CodeInternal, err)
		}
		if plan := params.Restore; plan != nil {
			response.Restore = &controllerv1.RestoreState{Mode: plan.Mode, Action: plan.Action, Phase: plan.Progress.Phase, Targets: plan.Progress.Targets, BackupIds: plan.BackupIDs, SourceRevision: plan.SourceRevision, PreviousRevision: plan.PreviousRevision, WasRunning: plan.Progress.WasRunning}
		}
	}
	children, err := server.db.ListTaskChildren(ctx, detail.Record.TaskID)
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
	childIDs := map[task.StepName]string{}
	childSteps := make(map[task.StepName][]*controllerv1.TaskStepSummary, len(children))
	for _, child := range children {
		steps, err := server.db.ListTaskSteps(ctx, child.TaskID)
		if err != nil {
			return nil, rpcError(connect.CodeInternal, err)
		}
		name := workflowStepForChild(child.Type)
		if params, err := taskParams(child.ParamsJSON); err == nil && params.Migration != nil {
			name = task.StepName(params.Migration.Step)
		}
		childIDs[name] = child.TaskID
		for _, step := range steps {
			childSteps[name] = append(childSteps[name], taskStepSummaryMessage(step))
		}
	}
	for _, step := range detail.Steps {
		summary := taskStepSummaryMessage(step)
		summary.TaskId = childIDs[step.StepName]
		summary.Steps = childSteps[step.StepName]
		response.Steps = append(response.Steps, summary)
	}

	return response, nil
}

func taskStepSummaryMessage(step task.StepRecord) *controllerv1.TaskStepSummary {
	return &controllerv1.TaskStepSummary{StepName: protoTaskStepName(step.StepName), Status: protoTaskStatus(step.Status), StartedAt: protoNullableTaskTime(step.StartedAt), FinishedAt: protoNullableTaskTime(step.FinishedAt)}
}

func workflowStepForChild(kind task.Type) task.StepName {
	switch kind {
	case task.TypeDeploy:
		return task.StepComposeUp
	case task.TypeStop:
		return task.StepComposeDown
	default:
		return task.StepName(kind)
	}
}

func (server *taskServer) FailLostTaskExecution(ctx context.Context, req *controllerv1.FailLostTaskExecutionRequest) (*controllerv1.TaskActionResponse, error) {
	if req == nil || req.GetTaskId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "task_id is required")
	}
	detail, err := server.db.GetTask(ctx, req.GetTaskId())
	if err != nil {
		return nil, rpcError(connect.CodeNotFound, err)
	}
	if detail.Record.Status != task.StatusRunning || detail.Record.ExecutionState != task.ExecutionLeaseLost {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "task execution lease is not lost")
	}
	summary := strings.TrimSpace(req.GetErrorSummary())
	if summary == "" {
		summary = "task execution lease was lost; outcome requires reconciliation"
	}
	finishedAt := time.Now().UTC()
	if err := server.db.FailLostTaskExecution(ctx, detail.Record.TaskID, finishedAt, summary); err != nil {
		if errors.Is(err, store.ErrTaskExecutionMismatch) {
			return nil, rpcError(connect.CodeFailedPrecondition, err)
		}
		return nil, rpcError(connect.CodeInternal, err)
	}
	detail.Record.Status = task.StatusFailed
	detail.Record.ErrorSummary = summary
	detail.Record.FinishedAt = &finishedAt
	notifyTaskResult(server.taskResults, detail.Record.TaskID)
	return taskActionResponse(detail.Record), nil
}

func (server *taskServer) TailTaskLogs(ctx context.Context, req *controllerv1.TailTaskLogsRequest, stream controllerv1connect.TaskServiceTailTaskLogsServerStream) error {
	if req == nil || req.GetTaskId() == "" {
		return connect.NewError(connect.CodeInvalidArgument, "task_id is required")
	}

	var lastTaskID string
	offsets := make(map[string]int64)
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()

	for {
		attempts, err := server.db.OperationAttempts(ctx, req.GetTaskId(), 0)
		if err != nil {
			return rpcError(connect.CodeInternal, err)
		}
		operation := len(attempts) > 0
		if !operation {
			detail, err := server.db.GetTask(ctx, req.GetTaskId())
			if errors.Is(err, store.ErrTaskNotFound) {
				return rpcError(connect.CodeNotFound, err)
			}
			if err != nil {
				return rpcError(connect.CodeInternal, err)
			}
			if detail.Record.LogPath == "" {
				return connect.NewError(connect.CodeFailedPrecondition, "task does not have a log file")
			}
			attempts = []task.Record{detail.Record}
		}
		var records []task.Record
		for _, attempt := range attempts {
			children, err := server.db.ListTaskChildren(ctx, attempt.TaskID)
			if err != nil {
				return rpcError(connect.CodeInternal, err)
			}
			records = append(records, attempt)
			records = append(records, children...)
		}
		active, sent := false, false
		for _, record := range records {
			active = active || !isTerminalTaskStatus(record.Status)
			offset := offsets[record.TaskID]
			content, nextOffset, err := readNewLogContent(record.LogPath, offset)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return rpcError(connect.CodeInternal, err)
			}
			offsets[record.TaskID] = nextOffset
			if content != "" {
				if (operation || record.ParentTaskID != "" || lastTaskID != "") && lastTaskID != record.TaskID {
					content = fmt.Sprintf("\n--- %s on %s (task %s) ---\n", record.Type, record.NodeID, record.TaskID) + content
				}
				lastTaskID = record.TaskID
				if err := stream.Send(&controllerv1.TailTaskLogsResponse{Content: content}); err != nil {
					return err
				}
				sent = true
			}
		}
		if !sent && !active {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

func (server *taskServer) ResolveTaskConfirmation(ctx context.Context, req *controllerv1.ResolveTaskConfirmationRequest) (*controllerv1.TaskActionResponse, error) {
	if req == nil || req.GetTaskId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "task_id is required")
	}
	if req.Decision == controllerv1.TaskConfirmationDecision_TASK_CONFIRMATION_DECISION_ACKNOWLEDGE_MIGRATION_RECONCILED {
		return server.acknowledgeMigration(ctx, req.TaskId)
	}
	decision := taskConfirmationDecisionFromProto(req.GetDecision())
	detail, err := server.db.GetTask(ctx, req.GetTaskId())
	if err != nil {
		if errors.Is(err, store.ErrTaskNotFound) {
			return nil, rpcError(connect.CodeNotFound, err)
		}
		return nil, rpcError(connect.CodeInternal, err)
	}
	if detail.Record.Type == task.TypeRestore {
		action := backup.ActionConfirm
		if req.Decision == controllerv1.TaskConfirmationDecision_TASK_CONFIRMATION_DECISION_ROLLBACK {
			action = backup.ActionRollback
		} else if decision != confirmationDecisionApprove {
			return nil, connect.NewError(connect.CodeInvalidArgument, "restore decision must be approve or rollback")
		}
		params, err := taskParams(detail.Record.ParamsJSON)
		if err != nil {
			return nil, rpcError(connect.CodeInternal, err)
		}
		if detail.Record.Status != task.StatusAwaitingConfirmation {
			if params.Restore != nil && params.Restore.Action == action && (detail.Record.Status == task.StatusPending || detail.Record.Status == task.StatusRunning || detail.Record.Status == task.StatusSucceeded) {
				return taskActionResponse(detail.Record), nil
			}
			return nil, connect.NewError(connect.CodeFailedPrecondition, "restore is not awaiting confirmation")
		}
		if server.cfg == nil {
			return nil, connect.NewError(connect.CodeInternal, "controller config is required")
		}
		if err := validateTaskTargetNode(ctx, server.db, server.cfg, detail.Record.NodeID, task.TypeRestore); err != nil {
			return nil, err
		}
		if err := validateServiceTaskVersion(ctx, server.db, detail.Record, params); err != nil {
			return nil, rpcError(connect.CodeFailedPrecondition, err)
		}
		actor, _ := rpcutil.BearerSubject(ctx)
		if err := server.db.ResolveRestore(ctx, detail.Record, action, actor); err != nil {
			return nil, rpcError(connect.CodeFailedPrecondition, err)
		}
		detail.Record.Status = task.StatusPending
		notifyTaskQueue(server.taskQueue)
		return taskActionResponse(detail.Record), nil
	}
	if decision != confirmationDecisionApprove && decision != confirmationDecisionReject {
		return nil, connect.NewError(connect.CodeInvalidArgument, "decision must be approve or reject")
	}

	if detail.Record.Type != task.TypeMigrate {
		return nil, connect.Errorf(connect.CodeFailedPrecondition, "task type %q does not support confirmation resolution", detail.Record.Type)
	}
	if detail.Record.Status != task.StatusAwaitingConfirmation {
		return nil, connect.Errorf(connect.CodeFailedPrecondition, "task %q is not awaiting confirmation", detail.Record.TaskID)
	}

	comment := strings.TrimSpace(req.GetComment())
	resolvedBy, _ := rpcutil.BearerSubject(ctx)
	resolvedLine := "manual confirmation decision=" + decision
	if resolvedBy != "" {
		resolvedLine += " actor=" + resolvedBy
	}
	if comment != "" {
		resolvedLine += fmt.Sprintf(" comment=%q", comment)
	}
	resolvedLine += "\n"
	if err := appendTaskLogRaw(detail.Record.LogPath, resolvedLine); err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}

	finishedAt := time.Now().UTC()
	stepStatus := task.StatusSucceeded
	errorSummary := ""
	if decision == confirmationDecisionReject {
		stepStatus = task.StatusCancelled
		errorSummary = "manual verification rejected"
		if comment != "" {
			errorSummary = "manual verification rejected: " + comment
		}
	}
	if err := server.db.UpsertTaskStep(ctx, task.StepRecord{TaskID: detail.Record.TaskID, StepName: task.StepAwaitingConfirmation, Status: stepStatus, StartedAt: findTaskStepStartedAt(detail.Steps, task.StepAwaitingConfirmation), FinishedAt: &finishedAt}); err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}

	if decision == confirmationDecisionApprove {
		if err := server.db.TransitionTaskStatus(ctx, detail.Record.TaskID, task.StatusAwaitingConfirmation, task.StatusPending, ""); err != nil {
			return nil, rpcError(connect.CodeInternal, err)
		}
		detail.Record.Status = task.StatusPending
		notifyTaskQueue(server.taskQueue)
		return taskActionResponse(detail.Record), nil
	}

	if err := server.db.CompleteTask(ctx, detail.Record.TaskID, task.StatusCancelled, finishedAt, errorSummary); err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
	detail.Record.Status = task.StatusCancelled
	detail.Record.FinishedAt = &finishedAt
	detail.Record.ErrorSummary = errorSummary
	notifyTaskResult(server.taskResults, detail.Record.TaskID)
	return taskActionResponse(detail.Record), nil
}

func taskActionResponse(record task.Record) *controllerv1.TaskActionResponse {
	return &controllerv1.TaskActionResponse{
		TaskId:       record.TaskID,
		OperationId:  record.OperationID,
		Status:       protoTaskStatus(record.Status),
		RepoRevision: record.RepoRevision,
	}
}

func readNewLogContent(logPath string, offset int64) (string, int64, error) {
	file, err := os.Open(logPath) //nolint:gosec
	if err != nil {
		return "", offset, fmt.Errorf("open task log %q: %w", logPath, err)
	}
	defer func() { _ = file.Close() }()

	stat, err := file.Stat()
	if err != nil {
		return "", offset, fmt.Errorf("stat task log %q: %w", logPath, err)
	}
	if offset > stat.Size() {
		offset = 0
	}
	if _, err := file.Seek(offset, io.SeekStart); err != nil {
		return "", offset, fmt.Errorf("seek task log %q: %w", logPath, err)
	}
	content, err := io.ReadAll(file)
	if err != nil {
		return "", offset, fmt.Errorf("read task log %q: %w", logPath, err)
	}
	return string(content), offset + int64(len(content)), nil
}

func isTerminalTaskStatus(status task.Status) bool {
	switch status {
	case task.StatusSucceeded, task.StatusFailed, task.StatusCancelled:
		return true
	default:
		return false
	}
}

func requestTaskSource(ctx context.Context) task.Source {
	info, ok := connect.CallInfoForServerContext(ctx)
	if !ok {
		return task.SourceCLI
	}
	switch strings.ToLower(strings.TrimSpace(info.RequestHeader().Get("X-Composia-Source"))) {
	case string(task.SourceWeb):
		return task.SourceWeb
	case string(task.SourceOthers):
		return task.SourceOthers
	case string(task.SourceSchedule):
		return task.SourceSchedule
	case string(task.SourceSystem):
		return task.SourceSystem
	default:
		return task.SourceCLI
	}
}

func mustRelativeServiceDir(repoDir, serviceDir string) string {
	relativePath, err := filepath.Rel(repoDir, serviceDir)
	if err != nil {
		return filepath.ToSlash(serviceDir)
	}
	return filepath.ToSlash(relativePath)
}
