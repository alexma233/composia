package store

import (
	"errors"
	"strings"
	"testing"
	"time"

	"forgejo.alexma.top/alexma233/composia/internal/core/task"
)

func TestPublicationAndAgentResultCommitTogether(t *testing.T) {
	t.Parallel()
	ctx, db := t.Context(), openTestDB(t)
	defer func() { _ = db.Close() }()
	now := time.Now().UTC()
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatal(err)
	}
	if _, err := seedAttempt(ctx, db, task.Attempt{TaskID: "stop", Type: task.TypeStop, NodeID: "main", Source: task.SourceCLI}); err != nil {
		t.Fatal(err)
	}
	offer, err := db.ClaimNextPendingTaskForNode(ctx, "main", now, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AcknowledgeTaskExecution(ctx, offer.TaskID, offer.ExecutionID, now, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.sql.ExecContext(ctx, `CREATE TRIGGER fail_publish BEFORE INSERT ON operation_actions
		WHEN NEW.kind='publish' BEGIN SELECT RAISE(ABORT,'dispatch failed'); END`); err != nil {
		t.Fatal(err)
	}
	report := func() error {
		return db.CompleteTaskExecution(ctx, "stop", offer.ExecutionID, task.StatusSucceeded, now, "")
	}
	if err := report(); err == nil || !strings.Contains(err.Error(), "dispatch failed") {
		t.Fatalf("expected rollback: %v", err)
	}
	if record, err := db.ValidateTaskExecution(ctx, "stop", offer.ExecutionID, "main"); err != nil || record.Phase != "" {
		t.Fatalf("grant closed without publication: %+v %v", record, err)
	}
	if _, err := db.sql.ExecContext(ctx, "DROP TRIGGER fail_publish"); err != nil {
		t.Fatal(err)
	}
	if err := report(); err != nil {
		t.Fatal(err)
	}
	if err := db.RetryPublication(ctx, "stop", 1, now.Add(time.Minute), errors.New("temporarily unavailable")); err != nil {
		t.Fatal(err)
	}
	if err := report(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.NextPublication(ctx, now); !errors.Is(err, ErrNoPendingTask) {
		t.Fatalf("duplicate report bypassed backoff: %v", err)
	}
	if id, attempts, err := db.NextPublication(ctx, now.Add(time.Minute)); err != nil || id != "stop" || attempts != 1 {
		t.Fatalf("publication lost: %s %d %v", id, attempts, err)
	}
	if event, err := db.NextTaskOutboxEvent(ctx, now.Add(time.Minute)); !errors.Is(err, ErrNoOutboxEvent) {
		t.Fatalf("published through outbox: %+v %v", event, err)
	}
}
