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
	db               *store.DB
	cfg              *config.ControllerConfig
	availableNodeIDs map[string]struct{}
	taskQueue        *taskQueueNotifier
	repoMu           *sync.Mutex
}

const (
	confirmationDecisionApprove = "approve"
	confirmationDecisionReject  = "reject"
)

func (server *taskServer) ListOperations(ctx context.Context, req *controllerv1.ListOperationsRequest) (*controllerv1.ListOperationsResponse, error) {
	if req == nil {
		req = &controllerv1.ListOperationsRequest{}
	}

	page, limit := req.GetPage(), req.GetPageSize()
	exclude := taskStatusesFromProto(req.GetExcludeStatus())
	if req.GetActionableOnly() {
		page, limit = 1, ^uint32(0)
		exclude = append(exclude, string(task.StatusSucceeded), string(task.StatusCancelled))
	}
	for {
		tasks, totalCount, err := server.db.ListOperations(ctx, taskStatusesFromProto(req.GetStatus()), req.GetServiceName(), req.GetNodeId(), taskTypesFromProto(req.GetType()), exclude, req.GetExcludeServiceName(), req.GetExcludeNodeId(), taskTypesFromProto(req.GetExcludeType()), page, limit)
		if err != nil {
			return nil, rpcError(connect.CodeInternal, err)
		}

		response, err := server.operationPage(ctx, tasks, totalCount, req.GetActionableOnly())
		if !errors.Is(err, store.ErrRetrySuperseded) {
			return response, err
		}
		// Reapply the original filters rather than dropping an operation that is now running.
	}
}

func (server *taskServer) operationPage(ctx context.Context, tasks []task.Operation, totalCount uint32, actionable bool) (*controllerv1.ListOperationsResponse, error) {
	response := &controllerv1.ListOperationsResponse{
		Operations: make([]*controllerv1.OperationSummary, 0, len(tasks)),
		TotalCount: totalCount,
	}
	omitted := make(map[string]uint32)
	for _, record := range tasks {
		summary := operationSummaryMessage(record)
		if record.Status == task.StatusFailed {
			summary.Retry = server.retryCapability(ctx, record)
			if record.Type == task.TypeMigrate {
				migration := server.migrationState(ctx, record.Latest[0])
				summary.ResumeSource = migration.GetResumeSource()
				summary.AcknowledgeMigration = migration.GetAcknowledgeMigration()
			}
			if actionable && !summary.GetRetry().GetEnabled() && !summary.GetResumeSource().GetEnabled() && !summary.GetAcknowledgeMigration().GetEnabled() {
				omitted[record.OperationID] = record.Round
				response.TotalCount--
				continue
			}
		}
		response.Operations = append(response.Operations, summary)
	}

	changed, err := server.db.OperationRoundsChanged(ctx, omitted)
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
	if changed {
		return nil, store.ErrRetrySuperseded
	}
	return response, nil
}

func operationSummaryMessage(record task.Operation) *controllerv1.OperationSummary {
	return &controllerv1.OperationSummary{
		OperationId:    record.OperationID,
		Type:           protoTaskType(record.Type),
		Status:         protoTaskStatus(record.Status),
		ServiceName:    record.ServiceName,
		NodeId:         record.NodeID,
		CreatedAt:      protoTaskTime(record.CreatedAt),
		TotalCount:     record.Total,
		SucceededCount: record.Succeeded,
		FailedCount:    record.Failed,
		Round:          record.Round,
	}
}

func (server *taskServer) GetOperation(ctx context.Context, req *controllerv1.GetOperationRequest) (*controllerv1.Operation, error) {
	if req.GetId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "id is required")
	}
	op, err := server.db.GetOperation(ctx, req.Id)
	if errors.Is(err, store.ErrTaskNotFound) {
		return nil, rpcError(connect.CodeNotFound, err)
	}
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
	return server.operationDetail(ctx, op)
}

func attemptDetail(r task.Attempt) *controllerv1.Attempt {
	entry := &controllerv1.Attempt{
		AttemptId: r.TaskID, PreviousAttemptId: r.AttemptOfTaskID, Round: r.Round, NodeId: r.NodeID,
		Type: protoTaskType(r.Type), Source: protoTaskSource(r.Source), TriggeredBy: r.TriggeredBy,
		Status: protoTaskStatus(r.Status), Phase: protoAttemptPhase(r.Phase),
		CreatedAt: protoTaskTime(r.CreatedAt), StartedAt: protoNullableTaskTime(r.StartedAt), FinishedAt: protoNullableTaskTime(r.FinishedAt),
		OriginalRevision: r.OriginalRevision, RepoRevision: r.RepoRevision, ResultRevision: r.ResultRevision, ErrorSummary: r.ErrorSummary,
	}
	for _, e := range r.Executions {
		entry.Executions = append(entry.Executions, &controllerv1.Execution{
			ExecutionId: e.ExecutionID, State: protoExecutionState(e.ExecutionState), Result: protoTaskStatus(e.Result),
			OfferedAt: protoNullableTaskTime(e.OfferedAt), AcceptedAt: protoNullableTaskTime(e.ExecutionAcceptedAt),
			HeartbeatAt: protoNullableTaskTime(e.ExecutionHeartbeatAt), LeaseExpiresAt: protoNullableTaskTime(e.LeaseExpiresAt),
			CompletedAt: protoNullableTaskTime(e.CompletedAt),
		})
	}
	for _, step := range r.Steps {
		entryStep := &controllerv1.Step{ExecutionId: step.ExecutionID, StepName: protoTaskStepName(step.StepName), Status: protoTaskStatus(step.Status), StartedAt: protoNullableTaskTime(step.StartedAt), FinishedAt: protoNullableTaskTime(step.FinishedAt)}
		if step.Delegated != nil {
			entryStep.Delegated = attemptDetail(*step.Delegated)
		}
		entry.Steps = append(entry.Steps, entryStep)
	}
	return entry
}

func (server *taskServer) FailLostExecution(ctx context.Context, req *controllerv1.FailLostExecutionRequest) (*controllerv1.OperationActionResponse, error) {
	if req.GetExecutionId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "execution_id is required")
	}
	summary := strings.TrimSpace(req.GetErrorSummary())
	if summary == "" {
		summary = "task execution lease was lost; outcome requires reconciliation"
	}
	finishedAt := time.Now().UTC()
	record, err := server.db.FailLostExecution(ctx, req.ExecutionId, finishedAt, summary)
	if err != nil {
		if errors.Is(err, store.ErrTaskExecutionMismatch) {
			return nil, rpcError(connect.CodeFailedPrecondition, err)
		}
		return nil, rpcError(connect.CodeInternal, err)
	}
	server.taskQueue.Notify()
	return taskActionResponse(record), nil
}

func (server *taskServer) TailOperationLogs(ctx context.Context, req *controllerv1.TailOperationLogsRequest, stream controllerv1connect.OperationServiceTailOperationLogsServerStream) error {
	if req == nil || req.GetId() == "" {
		return connect.NewError(connect.CodeInvalidArgument, "id is required")
	}

	var lastTaskID string
	offsets := make(map[string]int64)
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()

	for {
		attempts, err := server.db.OperationAttempts(ctx, req.GetId(), 0)
		if err != nil {
			return rpcError(connect.CodeInternal, err)
		}
		operation := len(attempts) > 1 || (len(attempts) == 1 && attempts[0].TaskID != req.Id)
		if len(attempts) == 0 {
			detail, err := server.db.GetTask(ctx, req.GetId())
			if errors.Is(err, store.ErrTaskNotFound) {
				return rpcError(connect.CodeNotFound, err)
			}
			if err != nil {
				return rpcError(connect.CodeInternal, err)
			}
			if detail.Record.LogPath == "" {
				return connect.NewError(connect.CodeFailedPrecondition, "task does not have a log file")
			}
			attempts = []task.Attempt{detail.Record}
		}
		// A parent may finish while an accepted child still owes a report. Only direct followers wait for it.
		active := false
		var records []task.Attempt
		for _, attempt := range attempts {
			active = active || !attempt.Status.Terminal()
			children, err := server.db.ListTaskChildren(ctx, attempt.TaskID)
			if err != nil {
				return rpcError(connect.CodeInternal, err)
			}
			records = append(records, attempt)
			records = append(records, children...)
		}
		for _, record := range records {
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
				if err := stream.Send(&controllerv1.TailOperationLogsResponse{Content: content}); err != nil {
					return err
				}
			}
		}
		if !active {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

func (server *taskServer) ResolveOperationConfirmation(ctx context.Context, req *controllerv1.ResolveOperationConfirmationRequest) (*controllerv1.OperationActionResponse, error) {
	if req == nil || req.GetOperationId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "operation_id is required")
	}
	if req.Decision == controllerv1.TaskConfirmationDecision_TASK_CONFIRMATION_DECISION_ACKNOWLEDGE_MIGRATION_RECONCILED {
		return server.acknowledgeMigration(ctx, req.OperationId)
	}
	decision := taskConfirmationDecisionFromProto(req.GetDecision())
	op, err := server.db.CurrentOperation(ctx, req.OperationId)
	if err != nil {
		if errors.Is(err, store.ErrTaskNotFound) {
			return nil, rpcError(connect.CodeNotFound, err)
		}
		return nil, rpcError(connect.CodeInternal, err)
	}
	if len(op.Latest) != 1 || (op.OperationID != req.OperationId && op.Latest[0].TaskID != req.OperationId) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "confirmation requires a single current target")
	}
	record := op.Latest[0]
	if record.Type == task.TypeRestore {
		action := backup.ActionConfirm
		if req.Decision == controllerv1.TaskConfirmationDecision_TASK_CONFIRMATION_DECISION_ROLLBACK {
			action = backup.ActionRollback
		} else if decision != confirmationDecisionApprove {
			return nil, connect.NewError(connect.CodeInvalidArgument, "restore decision must be approve or rollback")
		}
		params, err := taskParams(record.ParamsJSON)
		if err != nil {
			return nil, rpcError(connect.CodeInternal, err)
		}
		if record.Status != task.StatusAwaitingConfirmation {
			if params.Restore != nil && params.Restore.Action == action && (record.Status == task.StatusPending || record.Status == task.StatusRunning || record.Status == task.StatusSucceeded) {
				return taskActionResponse(record), nil
			}
			return nil, connect.NewError(connect.CodeFailedPrecondition, "restore is not awaiting confirmation")
		}
		if server.cfg == nil {
			return nil, connect.NewError(connect.CodeInternal, "controller config is required")
		}
		if err := validateTaskTargetNode(ctx, server.db, server.cfg, record.NodeID, task.TypeRestore); err != nil {
			return nil, err
		}
		if err := validateServiceTaskVersion(ctx, server.db, record, params); err != nil {
			return nil, rpcError(connect.CodeFailedPrecondition, err)
		}
		actor, _ := rpcutil.BearerSubject(ctx)
		if err := server.db.ResolveRestore(ctx, record, action, actor); err != nil {
			return nil, rpcError(connect.CodeFailedPrecondition, err)
		}
		record.Status = task.StatusPending
		server.taskQueue.Notify()
		return taskActionResponse(record), nil
	}
	if decision != confirmationDecisionApprove && decision != confirmationDecisionReject {
		return nil, connect.NewError(connect.CodeInvalidArgument, "decision must be approve or reject")
	}

	if record.Type != task.TypeMigrate {
		return nil, connect.Errorf(connect.CodeFailedPrecondition, "task type %q does not support confirmation resolution", record.Type)
	}
	if record.Status != task.StatusAwaitingConfirmation {
		return nil, connect.Errorf(connect.CodeFailedPrecondition, "task %q is not awaiting confirmation", record.TaskID)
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
	if err := appendTaskLogRaw(record.LogPath, resolvedLine); err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}

	finishedAt := time.Now().UTC()
	record.Status = task.StatusPending
	if decision == confirmationDecisionReject {
		record.Status = task.StatusCancelled
		record.ErrorSummary = "manual verification rejected"
		if comment != "" {
			record.ErrorSummary += ": " + comment
		}
	}
	if err := server.db.ResolveMigrationConfirmation(ctx, record.TaskID, record.Status, finishedAt, record.ErrorSummary); err != nil {
		return nil, rpcError(connect.CodeFailedPrecondition, err)
	}
	server.taskQueue.Notify()
	return taskActionResponse(record), nil
}

func taskActionResponse(record task.Attempt) *controllerv1.OperationActionResponse {
	return &controllerv1.OperationActionResponse{
		AttemptId:    record.TaskID,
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
