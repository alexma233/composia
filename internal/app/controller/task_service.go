package controller

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"connectrpc.com/connect/v2"

	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1/controllerv1connect"
	appnotify "forgejo.alexma.top/alexma233/composia/internal/app/notify"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	corenotify "forgejo.alexma.top/alexma233/composia/internal/core/notify"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
)

type taskServer struct {
	db               *store.DB
	cfg              *config.ControllerConfig
	availableNodeIDs map[string]struct{}
	taskQueue        *taskQueueNotifier
	taskResults      *taskResultNotifier
	notifier         *appnotify.Notifier
}

const (
	confirmationDecisionApprove = "approve"
	confirmationDecisionReject  = "reject"
)

func (server *taskServer) ListTasks(ctx context.Context, req *controllerv1.ListTasksRequest) (*controllerv1.ListTasksResponse, error) {
	if req == nil {
		req = &controllerv1.ListTasksRequest{}
	}

	tasks, totalCount, err := server.db.ListTasks(ctx, taskStatusesFromProto(req.GetStatus()), req.GetServiceName(), req.GetNodeId(), taskTypesFromProto(req.GetType()), taskStatusesFromProto(req.GetExcludeStatus()), req.GetExcludeServiceName(), req.GetExcludeNodeId(), taskTypesFromProto(req.GetExcludeType()), req.GetPage(), req.GetPageSize())
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}

	response := &controllerv1.ListTasksResponse{
		Tasks:      make([]*controllerv1.TaskSummary, 0, len(tasks)),
		TotalCount: totalCount,
	}
	for _, record := range tasks {
		response.Tasks = append(response.Tasks, taskSummaryMessage(record))
	}

	return response, nil
}

func taskSummaryMessage(record store.TaskSummary) *controllerv1.TaskSummary {
	createdAt, _ := time.Parse(time.RFC3339, record.CreatedAt)
	return &controllerv1.TaskSummary{
		TaskId:      record.TaskID,
		Type:        protoTaskType(task.Type(record.Type)),
		Status:      protoTaskStatus(task.Status(record.Status)),
		ServiceName: record.ServiceName,
		NodeId:      record.NodeID,
		CreatedAt:   protoTaskTime(createdAt),
	}
}

func (server *taskServer) GetTask(ctx context.Context, req *controllerv1.GetTaskRequest) (*controllerv1.GetTaskResponse, error) {
	if req == nil || req.GetTaskId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "task_id is required")
	}

	detail, err := server.db.GetTask(ctx, req.GetTaskId())
	if err != nil {
		if errors.Is(err, store.ErrTaskNotFound) {
			return nil, rpcError(connect.CodeNotFound, err)
		}
		return nil, rpcError(connect.CodeInternal, err)
	}

	response := &controllerv1.GetTaskResponse{
		TaskId:          detail.Record.TaskID,
		Type:            protoTaskType(detail.Record.Type),
		Source:          protoTaskSource(detail.Record.Source),
		ServiceName:     detail.Record.ServiceName,
		NodeId:          detail.Record.NodeID,
		Status:          protoTaskStatus(detail.Record.Status),
		CreatedAt:       protoTaskTime(detail.Record.CreatedAt),
		StartedAt:       protoNullableTaskTime(detail.Record.StartedAt),
		FinishedAt:      protoNullableTaskTime(detail.Record.FinishedAt),
		RepoRevision:    detail.Record.RepoRevision,
		ErrorSummary:    detail.Record.ErrorSummary,
		TriggeredBy:     detail.Record.TriggeredBy,
		ResultRevision:  detail.Record.ResultRevision,
		AttemptOfTaskId: detail.Record.AttemptOfTaskID,
		ExecutionState:  string(detail.Record.ExecutionState),
		LeaseExpiresAt:  protoNullableTaskTime(detail.Record.LeaseExpiresAt),
		Steps:           make([]*controllerv1.TaskStepSummary, 0, len(detail.Steps)),
	}
	for _, step := range detail.Steps {
		response.Steps = append(response.Steps, &controllerv1.TaskStepSummary{
			StepName:   protoTaskStepName(step.StepName),
			Status:     protoTaskStatus(step.Status),
			StartedAt:  protoNullableTaskTime(step.StartedAt),
			FinishedAt: protoNullableTaskTime(step.FinishedAt),
		})
	}

	return response, nil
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

	detail, err := server.db.GetTask(ctx, req.GetTaskId())
	if err != nil {
		if errors.Is(err, store.ErrTaskNotFound) {
			return rpcError(connect.CodeNotFound, err)
		}
		return rpcError(connect.CodeInternal, err)
	}
	if detail.Record.LogPath == "" {
		return connect.NewError(connect.CodeFailedPrecondition, "task does not have a log file")
	}

	var offset int64
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()

	for {
		content, nextOffset, err := readNewLogContent(detail.Record.LogPath, offset)
		if err != nil {
			return rpcError(connect.CodeInternal, err)
		}
		offset = nextOffset
		if content != "" {
			if err := stream.Send(&controllerv1.TailTaskLogsResponse{Content: content}); err != nil {
				return err
			}
		}
		refreshedDetail, err := server.db.GetTask(ctx, req.GetTaskId())
		if err != nil {
			if errors.Is(err, store.ErrTaskNotFound) {
				return rpcError(connect.CodeNotFound, err)
			}
			return rpcError(connect.CodeInternal, err)
		}
		detail = refreshedDetail
		if content == "" && isTerminalTaskStatus(detail.Record.Status) {
			return nil
		}

		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

func (server *taskServer) RunTaskAgain(ctx context.Context, req *controllerv1.RunTaskAgainRequest) (*controllerv1.TaskActionResponse, error) {
	if req == nil || req.GetTaskId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "task_id is required")
	}
	detail, err := server.db.GetTask(ctx, req.GetTaskId())
	if err != nil {
		if errors.Is(err, store.ErrTaskNotFound) {
			return nil, rpcError(connect.CodeNotFound, err)
		}
		return nil, rpcError(connect.CodeInternal, err)
	}
	if detail.Record.ServiceName == "" {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "task cannot be rerun without service_name")
	}

	var rerunType task.Type
	switch detail.Record.Type {
	case task.TypeDeploy, task.TypeUpdate, task.TypeStop, task.TypeRestart, task.TypeBackup:
		rerunType = detail.Record.Type
	default:
		return nil, connect.Errorf(connect.CodeFailedPrecondition, "task type %q cannot be rerun yet", detail.Record.Type)
	}

	params, err := taskParams(detail.Record.ParamsJSON)
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
	var targetNodeIDs []string
	if detail.Record.NodeID != "" {
		targetNodeIDs = []string{detail.Record.NodeID}
	}
	createdTask, err := createServiceTaskWithOptions(ctx, server.db, server.cfg, server.availableNodeIDs, detail.Record.ServiceName, targetNodeIDs, rerunType, params.DataNames, serviceTaskCreateOptions{AttemptOfTaskID: detail.Record.TaskID, Source: requestTaskSource(ctx), ComposeRecreateMode: params.ComposeRecreateMode})
	if err != nil {
		return nil, err
	}
	return taskActionResponse(createdTask), nil
}

func (server *taskServer) ResolveTaskConfirmation(ctx context.Context, req *controllerv1.ResolveTaskConfirmationRequest) (*controllerv1.TaskActionResponse, error) {
	if req == nil || req.GetTaskId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "task_id is required")
	}
	decision := taskConfirmationDecisionFromProto(req.GetDecision())
	if decision != confirmationDecisionApprove && decision != confirmationDecisionReject {
		return nil, connect.NewError(connect.CodeInvalidArgument, "decision must be approve or reject")
	}

	detail, err := server.db.GetTask(ctx, req.GetTaskId())
	if err != nil {
		if errors.Is(err, store.ErrTaskNotFound) {
			return nil, rpcError(connect.CodeNotFound, err)
		}
		return nil, rpcError(connect.CodeInternal, err)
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
	dispatchTaskRecordNotification(server.notifier, corenotify.EventTaskCancelled, detail.Record)
	return taskActionResponse(detail.Record), nil
}

func taskActionResponse(record task.Record) *controllerv1.TaskActionResponse {
	return &controllerv1.TaskActionResponse{
		TaskId:       record.TaskID,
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
	return string(content), stat.Size(), nil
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
