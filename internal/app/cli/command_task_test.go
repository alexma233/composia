package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectinprocess"
	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1/controllerv1connect"
)

type taskFixture struct {
	controllerv1connect.UnimplementedOperationServiceHandler
	stallLogs bool
	slowLogs  bool
	detail    *controllerv1.Operation
	decision  *controllerv1.ResolveOperationConfirmationRequest
	resume    *controllerv1.CreateMigrationRollbackRequest
}

func (f *taskFixture) ListOperations(_ context.Context, req *controllerv1.ListOperationsRequest) (*controllerv1.ListOperationsResponse, error) {
	if !req.ActionableOnly {
		return nil, connect.NewError(connect.CodeInvalidArgument, "expected actionable operations")
	}
	return &controllerv1.ListOperationsResponse{Operations: []*controllerv1.OperationSummary{{OperationId: f.detail.OperationId, Retry: f.detail.Retry, Status: f.detail.Status}}}, nil
}

func (f *taskFixture) RetryOperation(_ context.Context, req *controllerv1.RetryOperationRequest) (*controllerv1.OperationActionResponse, error) {
	if req.OperationId != f.detail.OperationId {
		return nil, connect.NewError(connect.CodeInvalidArgument, "expected operation ID")
	}
	return &controllerv1.OperationActionResponse{AttemptId: req.OperationId, OperationId: req.OperationId}, nil
}

func (f *taskFixture) GetOperation(_ context.Context, req *controllerv1.GetOperationRequest) (*controllerv1.Operation, error) {
	if req.Id != f.detail.OperationId {
		return nil, connect.NewError(connect.CodeNotFound, "unexpected task")
	}
	return f.detail, nil
}

func (f *taskFixture) TailOperationLogs(ctx context.Context, req *controllerv1.TailOperationLogsRequest, stream controllerv1connect.OperationServiceTailOperationLogsServerStream) error {
	if f.stallLogs || f.detail.Status == controllerv1.TaskStatus_TASK_STATUS_AWAITING_CONFIRMATION {
		<-ctx.Done()
		return ctx.Err()
	}
	if f.slowLogs {
		for range 4 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(350 * time.Millisecond):
			}
			if err := stream.Send(&controllerv1.TailOperationLogsResponse{Content: "progress\n"}); err != nil {
				return err
			}
		}
	}
	return stream.Send(&controllerv1.TailOperationLogsResponse{Content: "logs for " + req.Id + "\n"})
}

func (f *taskFixture) ResolveOperationConfirmation(_ context.Context, req *controllerv1.ResolveOperationConfirmationRequest) (*controllerv1.OperationActionResponse, error) {
	f.decision = req
	return &controllerv1.OperationActionResponse{AttemptId: req.OperationId}, nil
}

func (f *taskFixture) CreateMigrationRollback(_ context.Context, req *controllerv1.CreateMigrationRollbackRequest) (*controllerv1.OperationActionResponse, error) {
	f.resume = req
	return &controllerv1.OperationActionResponse{AttemptId: "recovery"}, nil
}

func (fixture *taskFixture) client() controllerv1connect.OperationServiceClient {
	server := connect.NewServer()
	controllerv1connect.RegisterOperationServiceHandler(server, fixture)
	return controllerv1connect.NewOperationServiceClient(connect.NewClient(connectinprocess.New(server)))
}

func TestOperationWaitFollowAndAttempts(t *testing.T) {
	failed := controllerv1.TaskStatus_TASK_STATUS_FAILED
	success := controllerv1.TaskStatus_TASK_STATUS_SUCCEEDED
	fixture := &taskFixture{detail: &controllerv1.Operation{
		OperationId: "operation", Status: failed, TotalCount: 2, FailedCount: 1, SucceededCount: 1,
		Attempts: []*controllerv1.Attempt{
			{NodeId: "main", AttemptId: "first", Status: failed},
			{NodeId: "main", AttemptId: "next", Status: success, Latest: true},
			{NodeId: "edge", AttemptId: "second", Status: failed, Latest: true, Steps: []*controllerv1.Step{{Delegated: &controllerv1.Attempt{AttemptId: "child"}}}},
		}, Retry: &controllerv1.Capability{Enabled: true},
	}}
	var out bytes.Buffer
	a := app{ctx: t.Context(), out: &out, client: &controllerClient{tasks: fixture.client()}}
	response := &controllerv1.RunServiceActionResponse{Attempts: []*controllerv1.OperationActionResponse{{AttemptId: "first", OperationId: "operation"}, {AttemptId: "second", OperationId: "operation"}}}
	err := a.printServiceActionWithWait(response, waitOptions{follow: boolPtr(true)})
	if err == nil || !strings.Contains(err.Error(), "failed") || strings.Count(out.String(), "logs for operation") != 1 || !strings.Contains(out.String(), "main") || !strings.Contains(out.String(), "edge") {
		t.Fatalf("operation wait: %v, %s", err, out.String())
	}
	out.Reset()
	if err := a.execute("task", "get", "operation"); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"first", "next", "second", "child", "retry_enabled", "true"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q: %s", want, out.String())
		}
	}
	out.Reset()
	if err := a.execute("task", "list", "--actionable"); err != nil || !strings.Contains(out.String(), "operation") || !strings.Contains(out.String(), "true") {
		t.Fatalf("actionable: %v, %s", err, out.String())
	}
	out.Reset()
	if err := a.execute("task", "run-again", "--follow", "operation"); err == nil || !strings.Contains(err.Error(), "failed") || !strings.Contains(out.String(), "logs for operation") {
		t.Fatalf("retry wait: %v, %s", err, out.String())
	}
	fixture.detail = &controllerv1.Operation{OperationId: "restore", Status: controllerv1.TaskStatus_TASK_STATUS_AWAITING_CONFIRMATION}
	if err := a.execute("task", "wait", "--follow", "--timeout", "2s", "restore"); err == nil || !strings.Contains(err.Error(), "awaiting_confirmation") {
		t.Fatalf("wait did not stop at validation: %v", err)
	}
}

func TestTaskRestoreAndMigrationDecisions(t *testing.T) {
	fixture := &taskFixture{detail: &controllerv1.Operation{OperationId: "id", Type: controllerv1.TaskType_TASK_TYPE_RESTORE, Status: controllerv1.TaskStatus_TASK_STATUS_AWAITING_CONFIRMATION}}
	var out, warnings bytes.Buffer
	a := app{ctx: t.Context(), out: &out, errOut: &warnings, client: &controllerClient{tasks: fixture.client()}}
	if err := a.execute("task", "rollback", "--yes", "id"); err != nil || fixture.decision.GetDecision() != controllerv1.TaskConfirmationDecision_TASK_CONFIRMATION_DECISION_ROLLBACK || !strings.Contains(warnings.String(), "writes since restore will be lost") {
		t.Fatalf("rollback: %v, %v, %s", err, fixture.decision, warnings.String())
	}
	if err := a.execute("task", "approve", "--yes", "id"); err != nil || fixture.decision.GetDecision() != controllerv1.TaskConfirmationDecision_TASK_CONFIRMATION_DECISION_APPROVE {
		t.Fatalf("approve: %v, %v", err, fixture.decision)
	}
	fixture.detail = &controllerv1.Operation{OperationId: "id", Type: controllerv1.TaskType_TASK_TYPE_MIGRATE, Migration: &controllerv1.MigrationState{}}
	if err := a.execute("task", "resume-source", "--yes", "id"); err == nil || fixture.resume != nil {
		t.Fatal("unexpected source resume")
	}
	fixture.detail.Migration.ResumeSource = &controllerv1.Capability{Enabled: true}
	if err := a.execute("task", "resume-source", "--yes", "id"); err != nil || !fixture.resume.GetDeploySource() || fixture.resume.GetRollbackDns() || fixture.resume.GetStopTarget() || fixture.resume.GetCleanupTarget() {
		t.Fatalf("resume: %v, %v", err, fixture.resume)
	}
	fixture.detail.Migration.AcknowledgeMigration = &controllerv1.Capability{Enabled: true}
	if err := a.execute("task", "acknowledge-migration-reconciled", "--yes", "id"); err != nil || fixture.decision.GetDecision() != controllerv1.TaskConfirmationDecision_TASK_CONFIRMATION_DECISION_ACKNOWLEDGE_MIGRATION_RECONCILED {
		t.Fatalf("acknowledge: %v, %v", err, fixture.decision)
	}
}

func TestFailedOperationDoesNotWaitForStalledLogs(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	f := &taskFixture{stallLogs: true, detail: &controllerv1.Operation{OperationId: "op", Status: controllerv1.TaskStatus_TASK_STATUS_FAILED}}
	var out bytes.Buffer
	a := app{ctx: ctx, out: &out, client: &controllerClient{tasks: f.client()}}
	err := a.execute("task", "wait", "--follow", "op")
	if ctx.Err() != nil || err == nil || !strings.Contains(err.Error(), "finished with status failed") {
		t.Fatalf("wait returned %v: %s", err, out.String())
	}
}

func TestWaitDrainsLogsWhileProgressContinues(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	f := &taskFixture{slowLogs: true, detail: &controllerv1.Operation{OperationId: "slow", Status: controllerv1.TaskStatus_TASK_STATUS_FAILED}}
	var out bytes.Buffer
	a := app{ctx: ctx, out: &out, client: &controllerClient{tasks: f.client()}}
	err := a.execute("task", "wait", "--follow", "slow")
	if err == nil || !strings.Contains(err.Error(), "finished with status failed") || strings.Count(out.String(), "progress") != 4 || !strings.Contains(out.String(), "logs for slow") {
		t.Fatalf("truncated final logs: %v %s", err, out.String())
	}
}
