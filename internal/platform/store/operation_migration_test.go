package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"forgejo.alexma.top/alexma233/composia/internal/core/task"
)

func TestV21PendingPublicationUpgrade(t *testing.T) {
	t.Parallel()
	ctx, dir := t.Context(), t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	db, err := Open(dir)
	must(err)
	must(db.SyncConfiguredNodes(ctx, []string{"main"}))
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var grant string
	for _, id := range []string{"a", "z", "later", "done", "queued"} {
		_, err := seedAttempt(ctx, db, task.Attempt{TaskID: id, Type: task.TypeStop, Source: task.SourceCLI, NodeID: "main", CreatedAt: now})
		must(err)
		if id == "queued" {
			continue
		}
		offer, err := db.ClaimNextPendingTaskForNode(ctx, "main", now, now.Add(time.Minute))
		must(err)
		must(db.AcknowledgeTaskExecution(ctx, id, offer.ExecutionID, now, now.Add(time.Minute)))
		must(db.CompleteTaskExecution(ctx, id, offer.ExecutionID, task.StatusSucceeded, now, ""))
		if id == "later" {
			grant = offer.ExecutionID
		}
	}
	must(db.CompleteTask(ctx, "done", task.StatusSucceeded, now, ""))
	restoreV21PlanColumns(t, db)
	_, err = db.sql.ExecContext(ctx, `DROP TABLE operation_actions; ALTER TABLE operations DROP COLUMN image_check_id`)
	must(err)
	for _, statement := range operationStateMigration.statements {
		_, err := db.sql.ExecContext(ctx, statement)
		must(err)
	}
	_, err = db.sql.ExecContext(ctx, `
		INSERT INTO operation_actions VALUES('queued','queued','queued','agent');
		INSERT INTO task_outbox(event_id,task_id,event_type,created_at,attempts,next_attempt_at,last_error) VALUES
		('finished','done','deploy_publication',?1,0,?1,NULL),
		('delayed','later','deploy_publication',?1,3,?2,'retry me'),
		('first','z','deploy_publication',?1,0,?1,NULL),
		('second','a','deploy_publication',?1,0,?1,NULL);
		CREATE TRIGGER reject_move BEFORE UPDATE OF processed_at ON task_outbox
			BEGIN SELECT RAISE(ABORT,'cannot retire publication'); END;
		PRAGMA user_version=21;`, now.Format(time.RFC3339), now.Add(time.Minute).Format(time.RFC3339))
	must(err)
	must(db.Close())

	if opened, err := Open(dir); err == nil {
		_ = opened.Close()
		t.Fatal("expected migration rollback")
	} else if !strings.Contains(err.Error(), "cannot retire publication") {
		t.Fatal(err)
	}
	raw, err := sql.Open("sqlite", filepath.Join(dir, DatabaseFileName))
	must(err)
	var version, pending, actions int
	must(raw.QueryRowContext(ctx, `SELECT user_version,
		(SELECT count(*) FROM task_outbox WHERE event_type='deploy_publication' AND processed_at IS NULL),
		(SELECT count(*) FROM operation_actions) FROM pragma_user_version`).Scan(&version, &pending, &actions))
	if version != 21 || pending != 4 || actions != 1 {
		t.Fatalf("partial upgrade: version=%d pending=%d actions=%d", version, pending, actions)
	}
	_, err = raw.ExecContext(ctx, `DROP TRIGGER reject_move`)
	must(err)
	must(raw.Close())

	db, err = Open(dir)
	must(err)
	defer func() { _ = db.Close() }()
	must(checkSQLiteForeignKeys(ctx, db.sql))
	must(db.RecoverControllerAttempts(ctx, now))
	must(db.CompleteTaskExecution(ctx, "later", grant, task.StatusSucceeded, now, ""))
	var lastError string
	must(db.sql.QueryRowContext(ctx, `SELECT last_error FROM operation_actions WHERE task_id='later'`).Scan(&lastError))
	if lastError != "retry me" {
		t.Fatalf("lost publication error: %s", lastError)
	}
	if event, err := db.NextTaskOutboxEvent(ctx, now); err != nil || event.TaskID != "done" || event.EventType != "task_completed" {
		t.Fatalf("lost completion: %+v %v", event, err)
	}
	must(db.sql.QueryRowContext(ctx, `SELECT count(*) FROM task_outbox WHERE event_type='deploy_publication' AND processed_at IS NULL`).Scan(&pending))
	if pending != 0 {
		t.Fatal("publication still belongs to the outbox")
	}
	for _, want := range []string{"z", "a"} {
		if id, attempts, err := db.NextPublication(ctx, now); err != nil || id != want || attempts != 0 {
			t.Fatalf("expected %s, got %s (%d) %v", want, id, attempts, err)
		}
		must(db.CompleteTask(ctx, want, task.StatusSucceeded, now, ""))
	}
	if id, _, err := db.NextPublication(ctx, now); !errors.Is(err, ErrNoPendingTask) {
		t.Fatalf("publication replayed or backoff lost: %s %v", id, err)
	}
	if id, attempts, err := db.NextPublication(ctx, now.Add(time.Minute)); err != nil || id != "later" || attempts != 3 {
		t.Fatalf("lost retry: %s (%d) %v", id, attempts, err)
	}
	if offer, err := db.ClaimNextPendingTaskForNode(ctx, "main", now, now.Add(time.Minute)); err != nil || offer.TaskID != "queued" {
		t.Fatalf("lost agent action: %+v %v", offer, err)
	}
}
