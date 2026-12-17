package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"forgejo.alexma.top/alexma233/composia/internal/core/backup"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
)

func TestScheduleAdmissionOnlyAcknowledgesSelectedItems(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := openTestDB(t)
	defer func() { _ = db.Close() }()
	if err := syncDeclaredServicesForTests(ctx, db, "app"); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Minute)
	target := ScheduleTarget{Service: "app", Node: "main", Type: task.TypeBackup}
	items := []ScheduledItem{
		{ScheduleTarget: target, Name: "media", Due: true},
		{ScheduleTarget: target, Name: "db", Due: true},
		{ScheduleTarget: target, Name: "db"},
	}
	check := func(names ...string) {
		t.Helper()
		batches, err := db.PendingSchedules(ctx, items, now)
		if err != nil || len(batches) != 1 || batches[0].ScheduleTarget != target || !slices.Equal(batches[0].Names, names) {
			t.Fatalf("pending schedules: %+v %v", batches, err)
		}
	}
	check("db", "media")
	if _, err := seedAttempt(ctx, db, task.Attempt{
		Type: task.TypeBackup, Source: task.SourceSchedule,
		ServiceName: target.Service, NodeID: target.Node, CreatedAt: now, Status: task.StatusSucceeded,
		Plan: task.Plan{DataNames: []string{"db"}, ImageNames: []string{"media"}},
	}); err != nil {
		t.Fatal(err)
	}
	check("media")
}

func TestV21RestoreUpgradeIsAtomicAndResumesAcceptedExecution(t *testing.T) {
	t.Parallel()
	ctx, dir := t.Context(), t.TempDir()
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SyncControllerConfig(ctx, []string{"main"}, map[string][]string{"app": {"main"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := seedAttempt(ctx, db, task.Attempt{TaskID: "restore", Type: task.TypeRestore, Source: task.SourceCLI, NodeID: "main", ServiceName: "app", RepoRevision: "new"}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	until := now.Add(time.Minute)
	a, err := db.ClaimNextPendingTaskForNode(ctx, "main", now, until)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AcknowledgeTaskExecution(ctx, a.TaskID, a.ExecutionID, now, until); err != nil {
		t.Fatal(err)
	}
	restoreV21PlanColumns(t, db)
	const payload = `{"service_dir":"app","fingerprint":"new-pin","restore_items":[{"artifact_ref":"src"}],
		"restore":{"mode":"backup_config","action":"apply","includes":["vol"],"previous_revision":"old",
		"progress":{"phase":"cutover","sequence":2,"was_running":true,"existing_volumes":["vol"],
			"targets":{"vol":"staged"},"rollback_refs":{"vol":"protected"}}},"future":18446744073709551615}`
	if _, err := db.sql.ExecContext(ctx, `
		UPDATE tasks SET params_json=json_set(?1,'$.restore_mutation_id',execution_id) WHERE task_id='restore';
		UPDATE service_instances SET application_unknown=1,mutation_execution_id=?2,pending_deploy_revision='old';
		CREATE TRIGGER interrupt_upgrade BEFORE UPDATE OF params_json ON tasks
			BEGIN SELECT RAISE(ABORT,'injected upgrade failure'); END;`, payload, a.ExecutionID); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if opened, err := Open(dir); err == nil {
		_ = opened.Close()
		t.Fatal("interrupted upgrade succeeded")
	} else if !strings.Contains(err.Error(), "injected upgrade failure") {
		t.Fatal(err)
	}
	raw, err := sql.Open("sqlite", filepath.Join(dir, DatabaseFileName))
	if err != nil {
		t.Fatal(err)
	}
	var intact bool
	if err := raw.QueryRowContext(ctx, `SELECT user_version=21
		AND NOT EXISTS(SELECT 1 FROM sqlite_master WHERE name='task_restore_checkpoints')
		AND (SELECT pending_deploy_revision='old' FROM service_instances)
		AND (SELECT params_json->>'$.restore.progress.sequence'=2 FROM tasks)
		FROM pragma_user_version`).Scan(&intact); err != nil || !intact {
		t.Fatalf("partial upgrade: %v", err)
	}
	if _, err := raw.ExecContext(ctx, "DROP TRIGGER interrupt_upgrade"); err != nil {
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
	current, err := db.ValidateTaskExecution(ctx, a.TaskID, a.ExecutionID, a.NodeID)
	if err != nil || current.LeaseExpiresAt == nil || !current.LeaseExpiresAt.Equal(until) {
		t.Fatalf("lost accepted execution or plan: %+v %v", current, err)
	}
	var original string
	if err := db.sql.QueryRowContext(ctx, "SELECT plan_json FROM tasks WHERE task_id='restore'").Scan(&original); err != nil ||
		strings.Contains(original, "progress") || strings.Contains(original, "restore_mutation_id") || !strings.Contains(original, "artifact_ref") || !strings.Contains(original, "18446744073709551615") {
		t.Fatalf("wrong immutable input: %s %v", original, err)
	}
	p := current.Plan
	progress := p.Restore.Progress
	if progress.Sequence != 2 || progress.RollbackRefs["vol"] != "protected" || p.Restore.Action != backup.ActionApply {
		t.Fatalf("lost cutover journal: %+v", p)
	}
	checkpoint := func() error {
		return db.RecordRestoreProgress(ctx, a.TaskID, a.ExecutionID, a.NodeID, progress)
	}
	if err := checkpoint(); err != nil {
		t.Fatal(err)
	}
	progress.Sequence = 4
	if !errors.Is(checkpoint(), ErrTaskExecutionConflict) {
		t.Fatal("accepted a skipped sequence")
	}
	progress.Sequence, progress.Phase, progress.Targets["vol"] = 3, backup.PhaseSwitched, backup.PhaseSwitched
	if err := checkpoint(); err != nil {
		t.Fatal(err)
	}
	if err := db.CompleteTaskExecution(ctx, a.TaskID, a.ExecutionID, task.StatusSucceeded, now, ""); err != nil {
		t.Fatal(err)
	}
	if phase, err := db.WaitingRestorePhase(ctx, "app", "main"); err != nil || phase != backup.PhaseSwitched {
		t.Fatalf("lost confirmation: %s %v", phase, err)
	}
	if err := db.ResolveRestore(ctx, a, backup.ActionConfirm, "operator"); err != nil {
		t.Fatal(err)
	}
	if err := db.ResolveRestore(ctx, a, backup.ActionRollback, "late"); !errors.Is(err, ErrTaskExecutionConflict) {
		t.Fatalf("stale decision: %v", err)
	}
	var plan string
	if err := db.sql.QueryRowContext(ctx, "SELECT plan_json FROM tasks WHERE task_id='restore'").Scan(&plan); err != nil || plan != original {
		t.Fatalf("restore rewrote the plan: %s %v", plan, err)
	}
	op, err := db.GetOperation(ctx, a.TaskID)
	if err != nil || len(op.Attempts) != 1 || len(op.Attempts[0].Executions) != 1 || op.Attempts[0].Executions[0].Result != task.StatusSucceeded ||
		op.Latest[0].Plan.Restore.Action != backup.ActionConfirm {
		t.Fatalf("lost restore decision or execution history: %+v %v", op, err)
	}
	var actor string
	if err := db.sql.QueryRowContext(ctx, `SELECT actor FROM task_restore_checkpoints WHERE task_id=?`, a.TaskID).Scan(&actor); err != nil || actor != "operator" {
		t.Fatalf("actor %q: %v", actor, err)
	}
	if err := checkSQLiteForeignKeys(ctx, db.sql); err != nil {
		t.Fatal(err)
	}
}

func TestV21MigrationEvidenceAndGuardSurviveInterruption(t *testing.T) {
	t.Parallel()
	ctx, dir := t.Context(), t.TempDir()
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SyncControllerConfig(ctx, []string{"main", "edge"}, map[string][]string{"app": {"main", "edge"}}); err != nil {
		t.Fatal(err)
	}
	parent, err := seedAttempt(ctx, db, task.Attempt{TaskID: "move", Type: task.TypeMigrate, Source: task.SourceCLI, ServiceName: "app", Status: task.StatusRunning})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.DelegateStep(ctx, task.Attempt{TaskID: "stop", ParentTaskID: parent.TaskID, Type: task.TypeStop, ParentStep: task.StepComposeDown, ServiceName: "app", NodeID: "main"}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	child, err := db.ClaimNextPendingTaskForNode(ctx, "main", now, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AcknowledgeTaskExecution(ctx, child.TaskID, child.ExecutionID, now, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	restoreV21PlanColumns(t, db)
	if _, err := db.sql.ExecContext(ctx, `
		UPDATE tasks SET params_json='{"migration":{"final_nodes":["edge"],"source":{"was_running":true,"digest":"before"},
				"target_digest":"after"},"restore_items":[{"artifact_ref":"pinned"}],
				"source_node_id":"main","target_node_id":"edge","stop_project":"project","service_dir":"app"}' WHERE task_id='move';
		UPDATE tasks SET params_json='{"migration":{"step":"compose_down"},"migration_evidence":{"was_running":true,"digest":"receipt"}}' WHERE task_id='stop';
		INSERT INTO migration_guards VALUES('app','move','main','edge','project','app');`); err != nil {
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
	if err := db.RecoverControllerAttempts(ctx, now); err != nil {
		t.Fatal(err)
	}
	if guard, err := db.MigrationGuard(ctx, "app", "main"); err != nil || guard != "move" {
		t.Fatalf("lost source fence: %q %v", guard, err)
	}
	if err := db.AcknowledgeMigration(ctx, parent.TaskID, "early"); !errors.Is(err, ErrTaskExecutionConflict) {
		t.Fatalf("cleared the guard before a child reported: %v", err)
	}
	receipt := func(digest string) error {
		return db.RecordMigrationEvidence(ctx, child.TaskID, child.ExecutionID, child.NodeID, backup.MigrationEvidence{WasRunning: true, Digest: digest})
	}
	if err := receipt("receipt"); err != nil {
		t.Fatal(err)
	}
	if err := receipt("conflicting"); !errors.Is(err, ErrTaskExecutionConflict) {
		t.Fatalf("replaced migration evidence: %v", err)
	}
	if err := db.CompleteTaskExecution(ctx, child.TaskID, child.ExecutionID, task.StatusSucceeded, now, ""); err != nil {
		t.Fatal(err)
	}
	if err := db.AcknowledgeMigration(ctx, parent.TaskID, "operator"); err != nil {
		t.Fatal(err)
	}
	if err := db.ValidateMigrationAction(ctx, parent.TaskID); !errors.Is(err, ErrRetrySuperseded) {
		t.Fatalf("reconciled migration still retryable: %v", err)
	}
	op, err := db.GetOperation(ctx, child.TaskID)
	if err != nil || op.Status != task.StatusFailed || len(op.Attempts) != 1 || len(op.Attempts[0].Steps) != 1 || op.Attempts[0].Steps[0].Delegated == nil ||
		op.Attempts[0].Steps[0].Delegated.Evidence.Digest != "receipt" {
		t.Fatalf("lost delegated evidence: %+v %v", op, err)
	}
	p := op.Latest[0].Plan
	if p.Migration.Source.Digest != "before" || p.Migration.TargetDigest != "after" || len(p.RestoreItems) != 1 || p.RestoreItems[0].ArtifactRef != "pinned" || op.Latest[0].ReconciledBy != "operator" {
		t.Fatalf("lost evidence: %+v", p)
	}
	if _, err := db.sql.ExecContext(ctx, "UPDATE tasks SET plan_json='{}' WHERE task_id='move'"); err == nil {
		t.Fatal("mutable task plan")
	}
}

func TestCorruptPlanRejectedAtReadBoundary(t *testing.T) {
	db := openTestDB(t)
	defer func() { _ = db.Close() }()
	ctx := t.Context()
	if _, err := db.sql.ExecContext(ctx, `INSERT INTO tasks(task_id,type,source,status,created_at,plan_json) VALUES('bad','prune','cli','pending','2026-01-01T00:00:00Z','{"fingerprint":42}')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.GetTask(ctx, "bad"); err == nil || !strings.Contains(err.Error(), "decode plan") {
		t.Fatalf("invalid plan returned: %v", err)
	}
}
