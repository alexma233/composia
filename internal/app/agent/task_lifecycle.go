package agent

import (
	"context"
	"fmt"
	"log"
	"time"

	agentv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1/agentv1connect"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func (run *agentExecution) reportStep(ctx context.Context, step task.Step, cause error) error {
	req := &agentv1.ReportStepRequest{
		AttemptId: step.TaskID, StepName: protoAgentTaskStepName(step.StepName),
		Status: protoAgentTaskStatus(step.Status), StartedAt: timestamppb.New(*step.StartedAt),
	}
	if step.FinishedAt != nil {
		req.FinishedAt = timestamppb.New(*step.FinishedAt)
	}
	if err := reportTaskStepStateWithTimeout(ctx, run.reports, req, taskReportTimeout); err != nil {
		// The running report can authorize a mutation. A later transport error cannot undo one.
		if step.Status == task.StatusRunning {
			return fmt.Errorf("report running step %s: %w", step.StepName, err)
		}
		log.Printf("agent step status report failed: task_id=%s step=%s error=%v", step.TaskID, step.StepName, err)
	}
	state := string(step.Status)
	if cause != nil {
		state = fmt.Sprintf("failed: %v", cause)
	} else if step.Status == task.StatusRunning {
		state = "started"
	}
	log.Printf("agent task step %s: task_id=%s step=%s duration=%s", state, step.TaskID, step.StepName, time.Since(*step.StartedAt).Round(time.Millisecond))
	return uploadTaskLog(ctx, run.logs, fmt.Sprintf("step %s %s\n", step.StepName, state))
}

func reportTaskCompletion(ctx context.Context, client agentv1connect.AgentReportServiceClient, taskID string, status task.Status, errorSummary string) error {
	return reportTaskCompletionWithTimeout(ctx, client, taskID, status, errorSummary, taskReportTimeout)
}

func reportTaskCompletionWithTimeout(ctx context.Context, client agentv1connect.AgentReportServiceClient, taskID string, status task.Status, errorSummary string, timeout time.Duration) error {
	finishedAt := time.Now().UTC()
	if runtime := taskExecutionFromContext(ctx); runtime != nil {
		if err := runtime.storeCompletion(completion{Status: status, ErrorSummary: errorSummary, FinishedAt: finishedAt}); err != nil {
			return err
		}
	}
	callCtx := ctx
	var cancel context.CancelFunc
	if timeout > 0 {
		callCtx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	_, err := client.ReportExecution(callCtx, &agentv1.ReportExecutionRequest{AttemptId: taskID, ExecutionId: taskExecutionID(ctx), Status: protoAgentTaskStatus(status), ErrorSummary: errorSummary, FinishedAt: timestamppb.New(finishedAt)})
	if err != nil {
		return fmt.Errorf("report task completion: %w", err)
	}
	if runtime := taskExecutionFromContext(ctx); runtime != nil {
		if err := runtime.clear(); err != nil {
			return fmt.Errorf("clear task execution state: %w", err)
		}
	}
	return nil
}

func reportTaskStepStateWithTimeout(ctx context.Context, client agentv1connect.AgentReportServiceClient, request *agentv1.ReportStepRequest, timeout time.Duration) error {
	callCtx := ctx
	var cancel context.CancelFunc
	if timeout > 0 {
		callCtx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	request.ExecutionId = taskExecutionID(ctx)
	_, err := client.ReportStep(callCtx, request)
	if err != nil {
		return err
	}
	return nil
}

func uploadTaskLog(ctx context.Context, logUploader *taskLogUploader, content string) error {
	if logUploader == nil {
		return nil
	}
	if err := logUploader.Upload(ctx, content); err != nil {
		log.Printf("upload task logs failed: %v", err)
	}
	return nil
}

func reportBackupResult(ctx context.Context, client agentv1connect.AgentReportServiceClient, taskID, serviceName, dataName, artifactRef string, status task.Status, startedAt, finishedAt time.Time, errorSummary string) error {
	result := persistedBackupResult{ServiceName: serviceName, DataName: dataName, ArtifactRef: artifactRef, Status: status, StartedAt: startedAt, FinishedAt: finishedAt, ErrorSummary: errorSummary}
	runtime := taskExecutionFromContext(ctx)
	if runtime != nil {
		if err := runtime.storeBackupResult(result); err != nil {
			return err
		}
	}
	for {
		err := sendPersistedBackupResult(ctx, client, taskID, taskExecutionID(ctx), result)
		if err == nil {
			if runtime != nil {
				return runtime.removeFirstBackupResult()
			}
			return nil
		}
		if isRejectedTaskExecution(err) {
			return err
		}
		timer := time.NewTimer(500 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return fmt.Errorf("report backup result: %w", err)
		case <-timer.C:
		}
	}
}

func sendPersistedBackupResult(ctx context.Context, client agentv1connect.AgentReportServiceClient, taskID, executionID string, result persistedBackupResult) error {
	callCtx, cancel := context.WithTimeout(ctx, taskReportTimeout)
	defer cancel()
	_, err := client.ReportBackupResult(callCtx, &agentv1.ReportBackupResultRequest{AttemptId: taskID, ServiceName: result.ServiceName, DataName: result.DataName, Status: string(result.Status), StartedAt: timestamppb.New(result.StartedAt), FinishedAt: timestamppb.New(result.FinishedAt), ArtifactRef: result.ArtifactRef, ErrorSummary: result.ErrorSummary, ExecutionId: executionID})
	return err
}
