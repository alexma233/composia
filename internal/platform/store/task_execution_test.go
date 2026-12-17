package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"forgejo.alexma.top/alexma233/composia/internal/core/task"
)

func TestTaskExecutionLeaseLifecycle(t *testing.T) {
	t.Parallel()
	db := openTestDB(t)
	defer func() { _ = db.Close() }()
	ctx := context.Background()
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatal(err)
	}
	createdAt := time.Date(2026, 7, 12, 1, 0, 0, 0, time.UTC)
	if _, err := seedAttempt(ctx, db, task.Attempt{TaskID: "task-lease", Type: task.TypePrune, Source: task.SourceSystem, NodeID: "main", CreatedAt: createdAt}); err != nil {
		t.Fatal(err)
	}
	offered, err := db.ClaimNextPendingTaskForNode(ctx, "main", createdAt.Add(time.Minute), createdAt.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if offered.ExecutionID == "" || offered.ExecutionState != task.ExecutionOffered {
		t.Fatalf("unexpected offer: %+v", offered)
	}
	if err := db.CompleteTaskExecution(ctx, offered.TaskID, offered.ExecutionID, task.StatusSucceeded, createdAt.Add(80*time.Second), ""); !errors.Is(err, ErrTaskExecutionMismatch) {
		t.Fatalf("expected unacknowledged completion to fail, got %v", err)
	}
	if err := db.AcknowledgeTaskExecution(ctx, offered.TaskID, offered.ExecutionID, createdAt.Add(90*time.Second), createdAt.Add(3*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ValidateTaskExecution(ctx, offered.TaskID, offered.ExecutionID, "main"); err != nil {
		t.Fatal(err)
	}
	var writes int
	appendChunk := func(string) error { writes++; return nil }
	if _, err := db.AppendTaskLog(ctx, offered.TaskID, "stale", 1, appendChunk); !errors.Is(err, ErrTaskExecutionMismatch) {
		t.Fatalf("stale log grant: %v", err)
	}
	for _, seq := range []uint64{1, 1, 3} {
		if ack, err := db.AppendTaskLog(ctx, offered.TaskID, offered.ExecutionID, seq, appendChunk); err != nil || ack != 1 {
			t.Fatalf("log ack %d: %v", ack, err)
		}
	}
	if writes != 1 {
		t.Fatalf("log writes=%d, want one", writes)
	}
	requeued, lost, err := db.SweepExpiredTaskExecutions(ctx, createdAt.Add(4*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if requeued != 0 || lost != 1 {
		t.Fatalf("unexpected sweep counts requeued=%d lost=%d", requeued, lost)
	}
	detail, err := db.GetTask(ctx, offered.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if detail.Record.Status != task.StatusRunning || detail.Record.ExecutionState != task.ExecutionLeaseLost {
		t.Fatalf("unexpected lease-lost task: %+v", detail.Record)
	}
	if _, err := db.ValidateTaskExecution(ctx, offered.TaskID, offered.ExecutionID, "main"); err != nil {
		t.Fatal(err)
	}
}

func TestExpiredUnacknowledgedTaskOfferIsRequeued(t *testing.T) {
	t.Parallel()
	db := openTestDB(t)
	defer func() { _ = db.Close() }()
	ctx := context.Background()
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 7, 12, 2, 0, 0, 0, time.UTC)
	if _, err := seedAttempt(ctx, db, task.Attempt{TaskID: "task-offer", Type: task.TypePrune, Source: task.SourceSystem, NodeID: "main", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ClaimNextPendingTaskForNode(ctx, "main", now, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	detail, err := db.GetTask(ctx, "task-offer")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AcknowledgeTaskExecution(ctx, detail.Record.TaskID, detail.Record.ExecutionID, now.Add(2*time.Minute), now.Add(3*time.Minute)); !errors.Is(err, ErrTaskExecutionMismatch) {
		t.Fatalf("expected expired offer acknowledgement to fail, got %v", err)
	}
	requeued, lost, err := db.SweepExpiredTaskExecutions(ctx, now.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if requeued != 1 || lost != 0 {
		t.Fatalf("unexpected sweep counts requeued=%d lost=%d", requeued, lost)
	}
	detail, err = db.GetTask(ctx, "task-offer")
	if err != nil {
		t.Fatal(err)
	}
	if detail.Record.Status != task.StatusPending || detail.Record.ExecutionID != "" {
		t.Fatalf("unexpected requeued task: %+v", detail.Record)
	}
	next, err := db.ClaimNextPendingTaskForNode(ctx, "main", now.Add(3*time.Minute), now.Add(4*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	history, err := db.Executions(ctx, next.TaskID)
	if err != nil || len(history) != 2 || history[0].ExecutionState != task.ExecutionExpired || history[0].ExecutionID == next.ExecutionID || history[1].ExecutionState != task.ExecutionOffered || history[1].ExecutionID != next.ExecutionID {
		t.Fatalf("redelivery: %+v %v", history, err)
	}
	if err := db.AcknowledgeTaskExecution(ctx, next.TaskID, history[0].ExecutionID, now, now.Add(time.Minute)); !errors.Is(err, ErrTaskExecutionMismatch) {
		t.Fatalf("stale grant: %v", err)
	}
	if err := db.UpsertTaskStep(ctx, task.Step{TaskID: next.TaskID, ExecutionID: history[0].ExecutionID, StepName: task.StepRender, Status: task.StatusRunning}); !errors.Is(err, ErrTaskExecutionMismatch) {
		t.Fatalf("step from expired grant: %v", err)
	}
	if err := db.CompleteTaskExecution(ctx, next.TaskID, "", task.StatusSucceeded, now, ""); !errors.Is(err, ErrTaskExecutionMismatch) {
		t.Fatalf("missing grant: %v", err)
	}
}

func TestCompleteTaskExecutionIsIdempotentAndEnqueuesOutbox(t *testing.T) {
	t.Parallel()
	db := openTestDB(t)
	defer func() { _ = db.Close() }()
	ctx := context.Background()
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatal(err)
	}
	if err := db.SyncDeclaredServices(ctx, map[string][]string{"alpha": {"main"}}); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 7, 12, 3, 0, 0, 0, time.UTC)
	if _, err := seedAttempt(ctx, db, task.Attempt{TaskID: "task-complete", Type: task.TypeRestart, Source: task.SourceSystem, ServiceName: "alpha", NodeID: "main", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	offered, err := db.ClaimNextPendingTaskForNode(ctx, "main", now, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AcknowledgeTaskExecution(ctx, offered.TaskID, offered.ExecutionID, now, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	stepStartedAt := now.Add(10 * time.Second)
	if err := db.UpsertTaskStep(ctx, task.Step{TaskID: offered.TaskID, StepName: task.StepComposeUp, Status: task.StatusRunning, StartedAt: &stepStartedAt}); err != nil {
		t.Fatal(err)
	}
	if err := db.CompleteTaskExecution(ctx, offered.TaskID, offered.ExecutionID, task.StatusSucceeded, now.Add(30*time.Second), ""); err != nil {
		t.Fatal(err)
	}
	if err := db.CompleteTaskExecution(ctx, offered.TaskID, offered.ExecutionID, task.StatusSucceeded, now.Add(40*time.Second), ""); err != nil {
		t.Fatal(err)
	}
	if err := db.CompleteTaskExecution(ctx, offered.TaskID, offered.ExecutionID, task.StatusSucceeded, now.Add(40*time.Second), "different result"); !errors.Is(err, ErrTaskExecutionConflict) {
		t.Fatalf("expected differing terminal result conflict, got %v", err)
	}
	if err := db.CompleteTaskExecution(ctx, offered.TaskID, offered.ExecutionID, task.StatusFailed, now.Add(40*time.Second), "late failure"); !errors.Is(err, ErrTaskExecutionConflict) {
		t.Fatalf("expected conflict, got %v", err)
	}
	instance, err := db.GetServiceInstanceSnapshot(ctx, "alpha", "main")
	if err != nil {
		t.Fatal(err)
	}
	if instance.RuntimeStatus != ServiceRuntimeRunning {
		t.Fatalf("expected atomic running status, got %q", instance.RuntimeStatus)
	}
	detail, err := db.GetTask(ctx, offered.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Steps) != 1 || detail.Steps[0].Status != task.StatusSucceeded || detail.Steps[0].FinishedAt == nil {
		t.Fatalf("expected running step to be finalized: %+v", detail.Steps)
	}
	event, err := db.NextTaskOutboxEvent(ctx, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if event.TaskID != offered.TaskID || event.EventType != "task_completed" {
		t.Fatalf("unexpected outbox event: %+v", event)
	}
	if err := db.CompleteTaskOutboxFollowups(ctx, event.EventID, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := db.CompleteTaskOutboxNotification(ctx, event.EventID, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := db.CompleteTaskOutboxNotification(ctx, event.EventID, now.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	event, err = db.NextTaskOutboxEvent(ctx, now.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if !event.FollowupsCompleted || !event.NotificationDispatched {
		t.Fatalf("outbox stages were not persisted: %+v", event)
	}
}

func TestFailLostTaskExecutionUpdatesRuntimeAndSteps(t *testing.T) {
	t.Parallel()
	db := openTestDB(t)
	defer func() { _ = db.Close() }()
	ctx := context.Background()
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatal(err)
	}
	if err := db.SyncDeclaredServices(ctx, map[string][]string{"alpha": {"main"}}); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 7, 12, 4, 0, 0, 0, time.UTC)
	if _, err := seedAttempt(ctx, db, task.Attempt{TaskID: "task-lost", Type: task.TypeDeploy, Source: task.SourceSystem, ServiceName: "alpha", NodeID: "main", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	offered, err := db.ClaimNextPendingTaskForNode(ctx, "main", now, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AcknowledgeTaskExecution(ctx, offered.TaskID, offered.ExecutionID, now, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertTaskStep(ctx, task.Step{TaskID: offered.TaskID, StepName: task.StepComposeUp, Status: task.StatusRunning}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.SweepExpiredTaskExecutions(ctx, now.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.FailLostExecution(ctx, offered.TaskID, now, "wrong ID"); !errors.Is(err, ErrTaskExecutionMismatch) {
		t.Fatalf("attempt ID was accepted as a grant: %v", err)
	}
	if _, err := db.FailLostExecution(ctx, offered.ExecutionID, now.Add(3*time.Minute), "lost"); err != nil {
		t.Fatal(err)
	}
	instance, err := db.GetServiceInstanceSnapshot(ctx, "alpha", "main")
	if err != nil {
		t.Fatal(err)
	}
	if instance.RuntimeStatus != ServiceRuntimeError {
		t.Fatalf("expected error runtime, got %q", instance.RuntimeStatus)
	}
	detail, err := db.GetTask(ctx, offered.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Steps) != 1 || detail.Steps[0].Status != task.StatusFailed {
		t.Fatalf("expected failed step: %+v", detail.Steps)
	}
	event, err := db.NextTaskOutboxEvent(ctx, now.Add(4*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if event.TaskID != offered.TaskID || event.EventType != "task_completed" {
		t.Fatalf("unexpected outbox event: %+v", event)
	}
}

func TestServiceInstallFence(t *testing.T) {
	t.Parallel()
	db := openTestDB(t)
	defer func() { _ = db.Close() }()
	ctx := t.Context()
	if err := syncDeclaredServicesForTests(ctx, db, "app"); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	start := func(revision string) task.Attempt {
		t.Helper()
		if _, err := seedAttempt(ctx, db, task.Attempt{Type: task.TypeDeploy, Source: task.SourceCLI, ServiceName: "app", NodeID: "main", RepoRevision: revision, Plan: task.Plan{ServiceDir: "app", Fingerprint: "digest"}}); err != nil {
			t.Fatal(err)
		}
		offer, err := db.ClaimNextPendingTaskForNode(ctx, "main", now, now.Add(time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		if err := db.AcknowledgeTaskExecution(ctx, offer.TaskID, offer.ExecutionID, now, now.Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
		return offer
	}
	check := func(revision string, unknown bool) {
		t.Helper()
		instance, err := db.GetServiceInstanceSnapshot(ctx, "app", "main")
		if err != nil || instance.AppliedRevision != revision || instance.ApplicationUnknown != unknown {
			t.Fatalf("unexpected version %+v: %v", instance, err)
		}
	}
	check("", false)
	first := start("v1")
	for range 2 {
		if err := db.BeginServiceInstall(ctx, first.TaskID, first.ExecutionID, "main"); err != nil {
			t.Fatal(err)
		}
	}
	check("", true)
	if err := db.CompleteTaskExecution(ctx, first.TaskID, first.ExecutionID, task.StatusSucceeded, now, ""); err != nil {
		t.Fatal(err)
	}
	if err := db.CompleteTask(ctx, first.TaskID, task.StatusSucceeded, now, ""); err != nil {
		t.Fatal(err)
	}
	before := start("v2")
	if err := db.CompleteTaskExecution(ctx, before.TaskID, before.ExecutionID, task.StatusFailed, now, "render"); err != nil {
		t.Fatal(err)
	}
	check("v1", false)
	after := start("v3")
	if err := db.BeginServiceInstall(ctx, after.TaskID, after.ExecutionID, "main"); err != nil {
		t.Fatal(err)
	}
	if err := db.CompleteTaskExecution(ctx, after.TaskID, after.ExecutionID, task.StatusFailed, now, "compose"); err != nil {
		t.Fatal(err)
	}
	if err := db.CompleteTaskExecution(ctx, first.TaskID, first.ExecutionID, task.StatusSucceeded, now, ""); err != nil {
		t.Fatal(err)
	}
	if err := db.BeginServiceInstall(ctx, first.TaskID, first.ExecutionID, "main"); !errors.Is(err, ErrTaskExecutionMismatch) {
		t.Fatal("stale install accepted")
	}
	check("", true)
}

func TestCaddyFailureKeepsTheConfirmedInstall(t *testing.T) {
	t.Parallel()
	for _, kind := range []task.Type{task.TypeDeploy, task.TypeUpdate} {
		for _, step := range []task.StepName{task.StepCaddySync, task.StepCaddyReload} {
			t.Run(string(kind)+"/"+string(step), func(t *testing.T) {
				ctx := t.Context()
				db := openTestDB(t)
				defer func() { _ = db.Close() }()
				if err := syncDeclaredServicesForTests(ctx, db, "app"); err != nil {
					t.Fatal(err)
				}
				now := time.Now().UTC()
				start := func() task.Attempt {
					t.Helper()
					if _, err := seedAttempt(ctx, db, task.Attempt{Type: kind, Source: task.SourceCLI, ServiceName: "app", NodeID: "main", RepoRevision: "new", Plan: task.Plan{ServiceDir: "app", Fingerprint: "new-fp"}}); err != nil {
						t.Fatal(err)
					}
					a, err := db.ClaimNextPendingTaskForNode(ctx, "main", now, now.Add(time.Minute))
					if err != nil {
						t.Fatal(err)
					}
					if err := db.AcknowledgeTaskExecution(ctx, a.TaskID, a.ExecutionID, now, now.Add(time.Minute)); err != nil {
						t.Fatal(err)
					}
					if err := db.BeginServiceInstall(ctx, a.TaskID, a.ExecutionID, "main"); err != nil {
						t.Fatal(err)
					}
					return a
				}
				fail := func(a task.Attempt) {
					t.Helper()
					if err := db.UpsertTaskStep(ctx, task.Step{TaskID: a.TaskID, ExecutionID: a.ExecutionID, StepName: step, Status: task.StatusFailed}); err != nil {
						t.Fatal(err)
					}
					if err := db.CompleteTaskExecution(ctx, a.TaskID, a.ExecutionID, task.StatusFailed, now, "failed to publish"); err != nil {
						t.Fatal(err)
					}
					op, err := db.GetOperation(ctx, a.OperationID)
					if err != nil || op.Status != task.StatusFailed {
						t.Fatalf("lost publication failure: %v %v", op, err)
					}
				}
				a := start()
				if step == task.StepCaddySync {
					// A config-only service has no Compose step.
					// The first success can commit before its ACK reaches the agent.
					for range 2 {
						if err := db.ReportExecutionRuntime(ctx, a.TaskID, a.ExecutionID, "app", "main", ServiceRuntimeRunning, now); err != nil {
							t.Fatal(err)
						}
					}
					if s, err := db.GetServiceInstanceSnapshot(ctx, "app", "main"); err != nil || s.AppliedRevision != "new" || s.ApplicationUnknown {
						t.Fatalf("install still pending at publication: %+v %v", s, err)
					}
				} else {
					if err := db.UpsertTaskStep(ctx, task.Step{TaskID: a.TaskID, ExecutionID: a.ExecutionID, StepName: task.StepComposeUp, Status: task.StatusSucceeded}); err != nil {
						t.Fatal(err)
					}
				}
				fail(a)
				s, err := db.GetServiceInstanceSnapshot(ctx, "app", "main")
				if err != nil || s.ApplicationUnknown || s.AppliedRevision != "new" || s.AppliedFingerprint != "new-fp" || s.RuntimeStatus != ServiceRuntimeRunning {
					t.Fatalf("lost applied config: %+v %v", s, err)
				}
				next := start()
				if err := db.ReportExecutionRuntime(ctx, next.TaskID, a.ExecutionID, "app", "main", ServiceRuntimeRunning, now); !errors.Is(err, ErrTaskExecutionMismatch) {
					t.Fatalf("stale grant: %v", err)
				}
				fail(next)
				s, err = db.GetServiceInstanceSnapshot(ctx, "app", "main")
				if err != nil || !s.ApplicationUnknown || s.AppliedRevision != "" {
					t.Fatalf("trusted publication without an install: %+v %v", s, err)
				}
			})
		}
	}
}
