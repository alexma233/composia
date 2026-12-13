package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectinprocess"
	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1/controllerv1connect"
)

type taskFixture struct {
	controllerv1connect.UnimplementedTaskServiceHandler
	detail   *controllerv1.GetTaskResponse
	decision *controllerv1.ResolveTaskConfirmationRequest
	resume   *controllerv1.CreateMigrationRollbackRequest
}

func (f *taskFixture) ListTasks(_ context.Context, req *controllerv1.ListTasksRequest) (*controllerv1.ListTasksResponse, error) {
	if !req.ActionableOnly {
		return nil, connect.NewError(connect.CodeInvalidArgument, "expected actionable operations")
	}
	return &controllerv1.ListTasksResponse{Tasks: []*controllerv1.TaskSummary{{TaskId: f.detail.TaskId, Retry: f.detail.Retry, Status: f.detail.Status}}}, nil
}

func (f *taskFixture) RunTaskAgain(_ context.Context, req *controllerv1.RunTaskAgainRequest) (*controllerv1.TaskActionResponse, error) {
	if req.TaskId != f.detail.TaskId {
		return nil, connect.NewError(connect.CodeInvalidArgument, "expected operation ID")
	}
	return &controllerv1.TaskActionResponse{TaskId: req.TaskId, OperationId: req.TaskId}, nil
}

func (f *taskFixture) GetTask(_ context.Context, req *controllerv1.GetTaskRequest) (*controllerv1.GetTaskResponse, error) {
	if req.TaskId != f.detail.TaskId {
		return nil, connect.NewError(connect.CodeNotFound, "unexpected task")
	}
	return f.detail, nil
}

func (f *taskFixture) TailTaskLogs(ctx context.Context, req *controllerv1.TailTaskLogsRequest, stream controllerv1connect.TaskServiceTailTaskLogsServerStream) error {
	if f.detail.Status == controllerv1.TaskStatus_TASK_STATUS_AWAITING_CONFIRMATION {
		<-ctx.Done()
		return ctx.Err()
	}
	return stream.Send(&controllerv1.TailTaskLogsResponse{Content: "logs for " + req.TaskId + "\n"})
}

func (f *taskFixture) ResolveTaskConfirmation(_ context.Context, req *controllerv1.ResolveTaskConfirmationRequest) (*controllerv1.TaskActionResponse, error) {
	f.decision = req
	return &controllerv1.TaskActionResponse{TaskId: req.TaskId}, nil
}

func (f *taskFixture) CreateMigrationRollback(_ context.Context, req *controllerv1.CreateMigrationRollbackRequest) (*controllerv1.TaskActionResponse, error) {
	f.resume = req
	return &controllerv1.TaskActionResponse{TaskId: "recovery"}, nil
}

func (fixture *taskFixture) client() controllerv1connect.TaskServiceClient {
	server := connect.NewServer()
	controllerv1connect.RegisterTaskServiceHandler(server, fixture)
	return controllerv1connect.NewTaskServiceClient(connect.NewClient(connectinprocess.New(server)))
}

func TestOperationWaitFollowAndAttempts(t *testing.T) {
	failed := controllerv1.TaskStatus_TASK_STATUS_FAILED
	success := controllerv1.TaskStatus_TASK_STATUS_SUCCEEDED
	fixture := &taskFixture{detail: &controllerv1.GetTaskResponse{
		TaskId: "operation", Status: failed, TotalCount: 2, FailedCount: 1, SucceededCount: 1,
		Nodes: []*controllerv1.TaskNode{
			{NodeId: "main", Attempts: []*controllerv1.GetTaskResponse{{TaskId: "first", Status: failed}, {TaskId: "next", Status: success}}},
			{NodeId: "edge", Attempts: []*controllerv1.GetTaskResponse{{TaskId: "second", Status: failed, Steps: []*controllerv1.TaskStepSummary{{TaskId: "child"}}}}},
		}, Retry: &controllerv1.Capability{Enabled: true},
	}}
	var out bytes.Buffer
	a := app{ctx: t.Context(), out: &out, client: &controllerClient{tasks: fixture.client()}}
	response := &controllerv1.RunServiceActionResponse{Tasks: []*controllerv1.TaskActionResponse{{TaskId: "first", OperationId: "operation"}, {TaskId: "second", OperationId: "operation"}}}
	err := a.printServiceActionWithWait(response, waitOptions{follow: boolPtr(true)})
	if err == nil || !strings.Contains(err.Error(), "failed") || strings.Count(out.String(), "logs for operation") != 1 || !strings.Contains(out.String(), "main") || !strings.Contains(out.String(), "edge") {
		t.Fatalf("operation wait: %v, %s", err, out.String())
	}
	out.Reset()
	if err := a.runTaskGet([]string{"operation"}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"first", "next", "second", "child", "retry_enabled", "true"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q: %s", want, out.String())
		}
	}
	out.Reset()
	if err := a.runTaskList([]string{"--actionable"}); err != nil || !strings.Contains(out.String(), "operation") || !strings.Contains(out.String(), "true") {
		t.Fatalf("actionable: %v, %s", err, out.String())
	}
	out.Reset()
	if err := a.runTaskAgain([]string{"--follow", "operation"}); err == nil || !strings.Contains(err.Error(), "failed") || !strings.Contains(out.String(), "logs for operation") {
		t.Fatalf("retry wait: %v, %s", err, out.String())
	}
	fixture.detail = &controllerv1.GetTaskResponse{TaskId: "restore", Status: controllerv1.TaskStatus_TASK_STATUS_AWAITING_CONFIRMATION}
	if err := a.runTaskWait([]string{"--follow", "--timeout", "2s", "restore"}); err == nil || !strings.Contains(err.Error(), "awaiting_confirmation") {
		t.Fatalf("wait did not stop at validation: %v", err)
	}
}

func TestTaskRestoreAndMigrationDecisions(t *testing.T) {
	fixture := &taskFixture{detail: &controllerv1.GetTaskResponse{TaskId: "id", Type: controllerv1.TaskType_TASK_TYPE_RESTORE, Status: controllerv1.TaskStatus_TASK_STATUS_AWAITING_CONFIRMATION}}
	var out, warnings bytes.Buffer
	a := app{ctx: t.Context(), out: &out, errOut: &warnings, client: &controllerClient{tasks: fixture.client()}}
	args := []string{"--yes", "id"}
	if err := a.runTaskResolve("rollback", args); err != nil || fixture.decision.GetDecision() != controllerv1.TaskConfirmationDecision_TASK_CONFIRMATION_DECISION_ROLLBACK || !strings.Contains(warnings.String(), "writes since restore will be lost") {
		t.Fatalf("rollback: %v, %v, %s", err, fixture.decision, warnings.String())
	}
	if err := a.runTaskResolve("approve", args); err != nil || fixture.decision.GetDecision() != controllerv1.TaskConfirmationDecision_TASK_CONFIRMATION_DECISION_APPROVE {
		t.Fatalf("approve: %v, %v", err, fixture.decision)
	}
	fixture.detail = &controllerv1.GetTaskResponse{TaskId: "id", Type: controllerv1.TaskType_TASK_TYPE_MIGRATE, Migration: &controllerv1.MigrationState{}}
	if err := a.runTaskResolve("resume-source", args); err == nil || fixture.resume != nil {
		t.Fatal("unexpected source resume")
	}
	fixture.detail.Migration.ResumeSource = &controllerv1.Capability{Enabled: true}
	if err := a.runTaskResolve("resume-source", args); err != nil || !fixture.resume.GetDeploySource() || fixture.resume.GetRollbackDns() || fixture.resume.GetStopTarget() || fixture.resume.GetCleanupTarget() {
		t.Fatalf("resume: %v, %v", err, fixture.resume)
	}
	fixture.detail.Migration.AcknowledgeMigration = &controllerv1.Capability{Enabled: true}
	if err := a.runTaskResolve("acknowledge-migration-reconciled", args); err != nil || fixture.decision.GetDecision() != controllerv1.TaskConfirmationDecision_TASK_CONFIRMATION_DECISION_ACKNOWLEDGE_MIGRATION_RECONCILED {
		t.Fatalf("acknowledge: %v, %v", err, fixture.decision)
	}
}
