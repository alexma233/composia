package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"forgejo.alexma.top/alexma233/composia/internal/core/backup"

	"forgejo.alexma.top/alexma233/composia/internal/core/task"
)

func TestV19OperationUpgrade(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	ctx := t.Context()
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SyncConfiguredNodes(ctx, []string{"main", "edge"}); err != nil {
		t.Fatal(err)
	}
	restoreV19ExecutionColumns(t, db)
	_, err = db.sql.ExecContext(ctx, `
		INSERT INTO tasks(task_id,operation_id,operation_round,type,node_id,source,status,created_at,execution_id,execution_state,params_json) VALUES
			('a','op',1,'deploy','main','cli','succeeded','2026-01-01T00:00:00Z','old','completed',NULL),
			('b','op',1,'deploy','edge','cli','failed','2026-01-01T00:00:00Z',NULL,NULL,NULL),
			('c','op',2,'deploy','edge','cli','running','2026-01-01T00:00:00Z','current','accepted','{"publish_deploy":true}'),
			('single',NULL,1,'prune','main','cli','pending','2026-01-01T00:00:00Z',NULL,NULL,NULL);
		UPDATE tasks SET attempt_of_task_id='b' WHERE task_id='c';
		PRAGMA user_version=19;`)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	op, err := db.GetOperation(ctx, "b")
	if err != nil || op.OperationID != "op" || op.Round != 2 || len(op.Attempts) != 3 || op.Total != 2 || op.Succeeded != 1 || op.Failed != 0 || op.Status != task.StatusRunning {
		t.Fatalf("migrated operation: %+v %v", op, err)
	}
	if _, err := db.ValidateTaskExecution(ctx, "c", "current", "edge"); err != nil {
		t.Fatal(err)
	}
	if err := db.CompleteTaskExecution(ctx, "c", "current", task.StatusSucceeded, time.Now(), ""); err != nil {
		t.Fatal(err)
	}
	op, err = db.GetOperation(ctx, "op")
	if err != nil || op.Status != task.StatusRunning || op.Latest[1].Phase != task.PhasePublishing {
		t.Fatalf("publication lost: %+v %v", op, err)
	}
	if err := db.CompleteTask(ctx, "c", task.StatusFailed, time.Now(), "publication failed"); err != nil {
		t.Fatal(err)
	}
	history, err := db.Executions(ctx, "c")
	if err != nil || len(history) != 1 || history[0].Result != task.StatusSucceeded {
		t.Fatalf("lost install result: %+v %v", history, err)
	}
	list, count, err := db.ListOperations(ctx, []string{"failed"}, nil, []string{"main"}, nil, nil, nil, nil, nil, 1, 10)
	if err != nil || count != 1 || list[0].OperationID != "op" || list[0].Failed != 1 || list[0].Succeeded != 1 {
		t.Fatalf("list: %v %v", list, err)
	}
	if single, err := db.GetOperation(ctx, "single"); err != nil || single.Total != 1 || single.OperationID != "single" {
		t.Fatalf("standalone: %v %v", single, err)
	}
	if err := checkSQLiteForeignKeys(ctx, db.sql); err != nil {
		t.Fatal(err)
	}
}

func TestOperationTransactionsRollback(t *testing.T) {
	t.Parallel()
	db := openTestDB(t)
	defer func() { _ = db.Close() }()
	ctx := t.Context()
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatal(err)
	}
	parent, err := seedAttempt(ctx, db, task.Attempt{Type: task.TypeUpdate, Source: task.SourceCLI, Status: task.StatusRunning, Phase: task.PhasePreparing, NodeID: "main", Plan: task.Plan{UpdateBackup: true}})
	if err != nil {
		t.Fatal(err)
	}
	child := task.Attempt{Type: task.TypeBackup, NodeID: "main", Source: task.SourceCLI, ParentTaskID: parent.TaskID, ParentStep: task.StepBackup}
	_, err = db.sql.ExecContext(ctx, `CREATE TRIGGER fail_child BEFORE INSERT ON tasks WHEN NEW.parent_task_id IS NOT NULL
		BEGIN SELECT RAISE(ABORT,'reject child'); END;`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.DelegateStep(ctx, child); err == nil {
		t.Fatal("expected child admission failure")
	}
	if steps, err := db.ListTaskSteps(ctx, parent.TaskID); err != nil || len(steps) != 0 {
		t.Fatalf("orphan step: %v %v", steps, err)
	}
	_, err = db.sql.ExecContext(ctx, `DROP TRIGGER fail_child;
		CREATE TRIGGER fail_outbox BEFORE INSERT ON task_outbox BEGIN SELECT RAISE(ABORT,'reject event'); END;`)
	if err != nil {
		t.Fatal(err)
	}
	child, err = db.DelegateStep(ctx, child)
	if err != nil {
		t.Fatal(err)
	}
	op, err := db.GetOperation(ctx, child.TaskID)
	if err != nil || op.OperationID != parent.OperationID || op.Total != 1 {
		t.Fatalf("child affected total: %v %v", op, err)
	}
	if err := db.RecoverControllerAttempts(ctx, time.Now()); err == nil {
		t.Fatal("expected completion rollback")
	}
	if list, count, err := db.ListOperations(ctx, []string{"running"}, nil, nil, nil, nil, nil, nil, nil, 1, 5); err != nil || count != 1 || list[0].OperationID != parent.OperationID {
		t.Fatalf("partial completion: %v %v", list, err)
	}
	if _, err := db.sql.ExecContext(ctx, "DROP TRIGGER fail_outbox"); err != nil {
		t.Fatal(err)
	}
	if err := db.RecoverControllerAttempts(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ClaimNextPendingTaskForNode(ctx, "main", time.Now(), time.Now().Add(time.Minute)); !errors.Is(err, ErrNoPendingTask) {
		t.Fatalf("abandoned work was claimable: %v", err)
	}
	if steps, err := db.ListTaskSteps(ctx, parent.TaskID); err != nil || len(steps) != 1 || steps[0].Status != task.StatusFailed {
		t.Fatalf("orphan pending step: %v %v", steps, err)
	}
}

func TestV20PublicationDrainIsRequiredAndAtomic(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	ctx := t.Context()
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	restoreV21PlanColumns(t, db)
	_, err = db.sql.ExecContext(ctx, `
		DROP TABLE operation_actions;
		DROP TABLE operation_targets;
		ALTER TABLE operations DROP COLUMN image_check_id;
		ALTER TABLE tasks ADD COLUMN publish_service INTEGER NOT NULL DEFAULT 0;
		INSERT INTO tasks(task_id,operation_id,source,type,status,created_at) VALUES
			('old','old','cli','deploy','succeeded','2026-02-01T00:00:00Z'),
			('queued','queued','cli','prune','pending','2026-02-01T00:00:00Z');
		INSERT INTO task_outbox(event_id,task_id,event_type,next_attempt_at,created_at)
			VALUES('old-event','old','task_completed','2026-02-01T00:00:00Z','2026-02-01T00:00:00Z');
		PRAGMA user_version=20;`)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if opened, err := Open(dir); err == nil {
		_ = opened.Close()
		t.Fatal("discarded pending legacy publication")
	} else if !strings.Contains(err.Error(), "old") || !strings.Contains(err.Error(), "previous controller") {
		t.Fatal(err)
	}
	raw, err := sql.Open("sqlite", filepath.Join(dir, DatabaseFileName))
	if err != nil {
		t.Fatal(err)
	}
	var version, created, pending int
	if err := raw.QueryRowContext(ctx, `SELECT user_version,
		(SELECT count(*) FROM sqlite_master WHERE name IN ('operation_actions','operation_targets')),
		(SELECT count(*) FROM task_outbox WHERE event_id='old-event' AND processed_at IS NULL)
		FROM pragma_user_version`).Scan(&version, &created, &pending); err != nil || version != 20 || created != 0 || pending != 1 {
		t.Fatalf("partial upgrade: version=%d tables=%d pending=%d err=%v", version, created, pending, err)
	}
	if _, err = raw.ExecContext(ctx, `UPDATE task_outbox SET followups_completed_at='2026-02-01T00:01:00Z' WHERE event_id='old-event'`); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var id string
	if err := db.sql.QueryRowContext(ctx, "SELECT task_id FROM operation_actions WHERE kind='agent'").Scan(&id); err != nil || id != "queued" {
		t.Fatalf("lost pending action: %s %v", id, err)
	}
	if event, err := db.NextTaskOutboxEvent(ctx, time.Now()); err != nil || event.EventID != "old-event" || !event.FollowupsCompleted {
		t.Fatalf("lost notification: %+v %v", event, err)
	}
}

func TestPreparedUpdateCommitAndDeliveryAreAtomic(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := openTestDB(t)
	defer func() { _ = db.Close() }()
	if err := db.SyncConfiguredNodes(ctx, []string{"main", "edge"}); err != nil {
		t.Fatal(err)
	}
	plan := task.Plan{ServiceDir: "app", Fingerprint: "before", Preparation: &task.Update{CommitMessage: "controller only"}}
	orig, err := encodeTaskPlan(plan)
	if err != nil {
		t.Fatal(err)
	}
	intent := task.Operation{OperationID: "edit", Type: task.TypeUpdate, Source: task.SourceCLI}
	updates, err := db.AdmitOperation(ctx, intent, []task.Attempt{
		{TaskID: "a", NodeID: "main", Status: task.StatusRunning, Phase: task.PhasePreparing, RepoRevision: "old", Plan: plan},
		{TaskID: "b", NodeID: "edge", Status: task.StatusRunning, Phase: task.PhasePreparing, RepoRevision: "old", Plan: plan},
	}, TaskAdmissionConstraints{})
	if err != nil {
		t.Fatal(err)
	}
	if err = db.BeginUpdateEdit(ctx, updates, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err = db.sql.ExecContext(ctx, `CREATE TRIGGER reject_second BEFORE INSERT ON operation_actions
		WHEN NEW.task_id='b' AND NEW.kind='agent' BEGIN SELECT RAISE(ABORT,'failed dispatch'); END;`); err != nil {
		t.Fatal(err)
	}
	for i := range updates {
		updates[i].Plan = task.Plan{ServiceDir: "changed", Fingerprint: "after"}
	}
	if err := db.QueuePreparedUpdates(ctx, updates, "new", "new", true); err == nil || !strings.Contains(err.Error(), "failed dispatch") {
		t.Fatalf("expected dispatch failure: %v", err)
	}
	check := func(status, step task.Status, revision, action string) {
		t.Helper()
		op, err := db.CurrentOperation(ctx, "edit")
		if err != nil || op.Status != status || len(op.Latest) != 2 {
			t.Fatalf("operation %+v %v", op, err)
		}
		for _, a := range op.Latest {
			steps, err := db.ListTaskSteps(ctx, a.TaskID)
			if err != nil || a.RepoRevision != revision || a.Status != status || len(steps) != 1 || steps[0].Status != step {
				t.Fatalf("split commit: %+v %+v %v", a, steps, err)
			}
			var original, actual string
			if err := db.sql.QueryRowContext(ctx, "SELECT plan_json FROM tasks WHERE task_id=?", a.TaskID).Scan(&original); err != nil || original != orig {
				t.Fatalf("changed admission plan: %s %v", original, err)
			}
			if a.Plan.ServiceDir != "app" || (action == "edit" && (a.Plan.Fingerprint != "before" || a.Plan.Preparation == nil)) || (action == "agent" && (a.Plan.Fingerprint != "after" || a.Plan.Preparation != nil)) {
				t.Fatalf("unexpected %s delivery: %+v", action, a.Plan)
			}
			if err := db.sql.QueryRowContext(ctx, "SELECT kind FROM operation_actions WHERE task_id=?", a.TaskID).Scan(&actual); err != nil || actual != action {
				t.Fatalf("action: %s %v", actual, err)
			}
		}
	}
	check(task.StatusRunning, task.StatusRunning, "old", "edit")
	if err := db.BeginUpdateEdit(ctx, updates, time.Now()); err == nil {
		t.Fatal("a completed external edit could be repeated")
	}
	if _, err := db.sql.ExecContext(ctx, "DROP TRIGGER reject_second"); err != nil {
		t.Fatal(err)
	}
	if err := db.QueuePreparedUpdates(ctx, updates, "new", "new", true); err != nil {
		t.Fatal(err)
	}
	check(task.StatusPending, task.StatusSucceeded, "new", "agent")
}

func TestMigrationEvidenceAndStepCommitTogether(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := openTestDB(t)
	defer func() { _ = db.Close() }()
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatal(err)
	}
	parent, err := seedAttempt(ctx, db, task.Attempt{Type: task.TypeMigrate, Status: task.StatusRunning, Source: task.SourceCLI, Plan: task.Plan{Migration: &backup.Migration{}}})
	if err != nil {
		t.Fatal(err)
	}
	child, err := db.DelegateStep(ctx, task.Attempt{Type: task.TypeMigrate, NodeID: "main", ParentTaskID: parent.TaskID, ParentStep: task.StepInit})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.CompleteTask(ctx, child.TaskID, task.StatusSucceeded, time.Now(), ""); err != nil {
		t.Fatal(err)
	}
	if _, err = db.sql.ExecContext(ctx, `CREATE TRIGGER reject_evidence BEFORE UPDATE ON task_steps
		BEGIN SELECT RAISE(ABORT,'checkpoint failed'); END;`); err != nil {
		t.Fatal(err)
	}
	step := task.Step{TaskID: parent.TaskID, StepName: task.StepInit, Status: task.StatusSucceeded}
	if err := db.SaveMigrationCheckpoint(ctx, step, task.Plan{Migration: &backup.Migration{Source: backup.MigrationEvidence{WasRunning: true}}}); err == nil || !strings.Contains(err.Error(), "checkpoint failed") {
		t.Fatal("expected failed checkpoint")
	}
	detail, err := db.GetTask(ctx, parent.TaskID)
	if err != nil || detail.Record.Plan.Migration.Source.WasRunning || detail.Steps[0].Status != task.StatusRunning {
		t.Fatalf("partial checkpoint: %+v %v", detail, err)
	}
	if _, err := db.sql.ExecContext(ctx, "DROP TRIGGER reject_evidence"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := db.SaveMigrationCheckpoint(ctx, step, task.Plan{Migration: &backup.Migration{Source: backup.MigrationEvidence{WasRunning: true}, TargetDigest: "unrelated"}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.SaveMigrationCheckpoint(ctx, step, task.Plan{Migration: &backup.Migration{Source: backup.MigrationEvidence{WasRunning: false}}}); !errors.Is(err, ErrTaskExecutionConflict) {
		t.Fatalf("stale checkpoint replaced evidence: %v", err)
	}
	detail, err = db.GetTask(ctx, parent.TaskID)
	if err != nil || !detail.Record.Plan.Migration.Source.WasRunning || detail.Record.Plan.Migration.TargetDigest != "" || detail.Steps[0].Status != task.StatusSucceeded {
		t.Fatalf("checkpoint changed unrelated fields: %+v %v", detail, err)
	}
}

func TestAdmissionAndRetryBindExactlyOneCurrentTarget(t *testing.T) {
	t.Parallel()
	db := openTestDB(t)
	defer func() { _ = db.Close() }()
	ctx := t.Context()
	if err := db.SyncConfiguredNodes(ctx, []string{"main", "edge"}); err != nil {
		t.Fatal(err)
	}
	if err := db.SyncDeclaredServices(ctx, map[string][]string{"app": {"main", "edge"}}); err != nil {
		t.Fatal(err)
	}
	intent := task.Operation{OperationID: "rollout", Type: task.TypeDeploy, ServiceName: "app", Source: task.SourceWeb}
	targets := []task.Attempt{{TaskID: "first", NodeID: "main"}, {TaskID: "second", NodeID: "edge"}}
	if _, err := db.sql.ExecContext(ctx, `CREATE TRIGGER reject_target BEFORE INSERT ON operation_targets
		WHEN NEW.node_id='edge' BEGIN SELECT RAISE(ABORT,'target failed'); END;`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AdmitOperation(ctx, intent, targets, TaskAdmissionConstraints{}); err == nil {
		t.Fatal("expected failed admission")
	}
	if _, err := db.CurrentOperation(ctx, "rollout"); !errors.Is(err, ErrTaskNotFound) {
		t.Fatalf("phantom operation: %v", err)
	}
	if _, err := db.ClaimNextPendingTaskForNode(ctx, "main", time.Now(), time.Now().Add(time.Minute)); !errors.Is(err, ErrNoPendingTask) {
		t.Fatalf("partial work escaped: %v", err)
	}
	if _, err := db.sql.ExecContext(ctx, "DROP TRIGGER reject_target"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AdmitOperation(ctx, intent, targets, TaskAdmissionConstraints{}); err != nil {
		t.Fatal(err)
	}
	if err := db.CompleteTask(ctx, "first", task.StatusSucceeded, time.Now(), ""); err != nil {
		t.Fatal(err)
	}
	if err := db.CompleteTask(ctx, "second", task.StatusFailed, time.Now(), "failed"); err != nil {
		t.Fatal(err)
	}
	op, err := db.CurrentOperation(ctx, "rollout")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.StartOperation(ctx, op, task.Attempt{NodeID: "main", AttemptOfTaskID: "first"}, TaskAdmissionConstraints{}); err == nil {
		t.Fatal("retried a successful target")
	}
	retry := task.Attempt{TaskID: "third", NodeID: "edge", AttemptOfTaskID: "second"}
	if _, err := db.StartOperation(ctx, op, retry, TaskAdmissionConstraints{}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.StartOperation(ctx, op, retry, TaskAdmissionConstraints{}); !errors.Is(err, ErrRetrySuperseded) {
		t.Fatalf("concurrent retry: %v", err)
	}
	for round, want := range map[uint32]bool{1: true, 2: false} {
		if changed, err := db.OperationRoundsChanged(ctx, map[string]uint32{"rollout": round}); err != nil || changed != want {
			t.Fatalf("round %d changed=%v: %v", round, changed, err)
		}
	}
	current, err := db.CurrentOperation(ctx, "second")
	if err != nil || current.Round != 2 || current.Status != task.StatusRunning || len(current.Attempts) != 0 || len(current.Latest) != 2 || current.Latest[1].TaskID != "third" || current.Succeeded != 1 {
		t.Fatalf("current targets: %+v %v", current, err)
	}
	detail, err := db.GetOperation(ctx, "rollout")
	if err != nil || len(detail.Attempts) != 3 || detail.Status != current.Status || detail.Attempts[1].Status != task.StatusFailed {
		t.Fatalf("history: %+v %v", detail, err)
	}
}

func TestOperationHistoryAndRetryTargetsUseReadSnapshot(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	dir := t.TempDir()
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	writer, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = writer.Close() }()
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatal(err)
	}
	if err := db.SyncDeclaredServices(ctx, map[string][]string{"app": {"main"}}); err != nil {
		t.Fatal(err)
	}
	parent, err := seedAttempt(ctx, db, task.Attempt{Type: task.TypeUpdate, Source: task.SourceCLI, ServiceName: "app", NodeID: "main", Phase: task.PhasePreparing, Plan: task.Plan{UpdateBackup: true}, Status: task.StatusRunning})
	if err != nil {
		t.Fatal(err)
	}
	snapshot := func(change func()) task.Operation {
		t.Helper()
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		tx, err := db.sql.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback() }()
		op, err := operationHeader(ctx, tx, parent.OperationID)
		if err != nil {
			t.Fatal(err)
		}
		change()
		if err := loadCurrentTargets(ctx, tx, &op); err != nil {
			t.Fatal(err)
		}
		if err := loadOperationHistory(ctx, tx, &op); err != nil {
			t.Fatal(err)
		}
		return op
	}
	before := snapshot(func() {
		if _, err := writer.DelegateStep(ctx, task.Attempt{ParentTaskID: parent.TaskID, ParentStep: task.StepBackup, ServiceName: "app", NodeID: "main", Type: task.TypeBackup}); err != nil {
			t.Fatal(err)
		}
	})
	if len(before.Attempts[0].Steps) != 0 {
		t.Fatal("saw a child admitted after the operation read")
	}
	now := time.Now()
	child, err := writer.ClaimNextPendingTaskForNode(ctx, "main", now, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.AcknowledgeTaskExecution(ctx, child.TaskID, child.ExecutionID, now, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := writer.UpsertTaskStep(ctx, task.Step{TaskID: child.TaskID, StepName: task.StepBackup, Status: task.StatusRunning, ExecutionID: child.ExecutionID}); err != nil {
		t.Fatal(err)
	}
	running := snapshot(func() {
		if err := writer.CompleteTaskExecution(ctx, child.TaskID, child.ExecutionID, task.StatusFailed, now, "failed"); err != nil {
			t.Fatal(err)
		}
		if err := writer.CompleteTask(ctx, parent.TaskID, task.StatusFailed, now, "backup failed"); err != nil {
			t.Fatal(err)
		}
	})
	work := running.Attempts[0].Steps[0].Delegated
	if work == nil || work.Status != task.StatusRunning || work.Executions[0].ExecutionState != task.ExecutionAccepted || work.Steps[0].Status != task.StatusRunning {
		t.Fatalf("mixed execution snapshot: %+v", work)
	}
	list, count, err := db.ListOperations(ctx, []string{"failed"}, nil, nil, nil, nil, nil, nil, nil, 1, 10)
	if err != nil || count != 1 || len(list) != 1 || len(list[0].Latest) != 1 || list[0].Latest[0].Status != task.StatusFailed {
		t.Fatalf("failed list: %+v %v", list, err)
	}
	failed := snapshot(func() {
		if _, err := writer.StartOperation(ctx, list[0], task.Attempt{NodeID: "main", AttemptOfTaskID: parent.TaskID, Source: task.SourceCLI}, TaskAdmissionConstraints{}); err != nil {
			t.Fatal(err)
		}
	})
	if failed.Status != task.StatusFailed || failed.Latest[0].Status != task.StatusFailed || len(failed.Attempts) != 1 {
		t.Fatalf("mixed retry snapshot: %+v", failed)
	}
	if _, count, err := db.ListOperations(ctx, []string{"failed"}, nil, nil, nil, nil, nil, nil, nil, 1, 10); err != nil || count != 0 {
		t.Fatalf("stale filter: %d %v", count, err)
	}
	after, err := db.GetOperation(ctx, parent.OperationID)
	if err != nil || after.Status != task.StatusRunning || after.Round != 2 || after.Attempts[0].Steps[0].Delegated.Executions[0].ExecutionState != task.ExecutionCompleted {
		t.Fatalf("missing committed retry: %+v %v", after, err)
	}
}
