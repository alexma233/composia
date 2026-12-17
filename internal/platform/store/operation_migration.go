package store

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"

	"forgejo.alexma.top/alexma233/composia/internal/core/task"
)

// Keep task IDs stable: backups, local journals and log paths refer to them.
var operationMigration = sqliteMigration{
	version: 20,
	statements: []string{
		`CREATE TABLE IF NOT EXISTS operations (
			operation_id TEXT PRIMARY KEY, type TEXT NOT NULL, service_name TEXT, node_id TEXT,
			source TEXT NOT NULL, triggered_by TEXT, created_at TEXT NOT NULL, status TEXT NOT NULL,
			round INTEGER NOT NULL, total INTEGER NOT NULL, succeeded INTEGER NOT NULL, failed INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS operations_history ON operations(created_at DESC, operation_id DESC)`,
		`CREATE INDEX IF NOT EXISTS operations_status ON operations(status,created_at DESC)`,
		`CREATE INDEX IF NOT EXISTS operations_service ON operations(service_name,created_at DESC)`,
		`CREATE TABLE IF NOT EXISTS task_executions (
			execution_id TEXT PRIMARY KEY, task_id TEXT NOT NULL REFERENCES tasks(task_id),
			state TEXT NOT NULL CHECK(state IN ('offered','accepted','lease_lost','expired','completed')),
			offered_at TEXT, accepted_at TEXT, heartbeat_at TEXT, lease_expires_at TEXT, completed_at TEXT, result TEXT, result_error TEXT
		)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS active_execution ON task_executions(task_id) WHERE state IN ('offered','accepted','lease_lost')`,
		`CREATE INDEX IF NOT EXISTS execution_history ON task_executions(task_id)`,
		`CREATE INDEX IF NOT EXISTS execution_deadlines ON task_executions(lease_expires_at) WHERE state IN ('offered','accepted')`,
		`ALTER TABLE task_steps ADD COLUMN execution_id TEXT REFERENCES task_executions(execution_id)`,
		`ALTER TABLE tasks ADD COLUMN phase TEXT`,
		`ALTER TABLE tasks ADD COLUMN parent_step TEXT`,
		`ALTER TABLE tasks ADD COLUMN publish_service INTEGER NOT NULL DEFAULT 0 CHECK(publish_service IN (0,1))`,
		`UPDATE tasks SET publish_service=1 WHERE parent_task_id IS NULL AND params_json->>'publish_deploy'=1`,
		`UPDATE tasks SET operation_id=task_id WHERE parent_task_id IS NULL AND operation_id IS NULL`,
		`UPDATE tasks SET phase='preparing' WHERE execution_state='preparing'`,
		`UPDATE tasks SET phase='publishing' WHERE status='running' AND execution_state='completed'
			AND EXISTS(SELECT 1 FROM task_outbox WHERE task_id=tasks.task_id AND event_type='deploy_publication')`,
		`UPDATE tasks SET parent_step=COALESCE(params_json->>'$.migration.step',
			CASE type WHEN 'deploy' THEN 'compose_up' WHEN 'stop' THEN 'compose_down' ELSE type END)
			WHERE parent_task_id IS NOT NULL`,
		`INSERT INTO task_executions(execution_id,task_id,state,accepted_at,heartbeat_at,lease_expires_at,completed_at,result,result_error)
			SELECT execution_id,task_id,CASE WHEN status='awaiting_confirmation' THEN 'completed' ELSE execution_state END,
			execution_accepted_at,execution_heartbeat_at,CASE WHEN status='running' THEN lease_expires_at END,
			finished_at,CASE WHEN execution_state='completed' THEN
			CASE WHEN EXISTS(SELECT 1 FROM task_outbox WHERE task_id=tasks.task_id AND event_type='deploy_publication') THEN 'succeeded'
			WHEN status='awaiting_confirmation' THEN params_json->>'restore_result' ELSE status END END,
			CASE WHEN execution_state='completed' AND NOT EXISTS(SELECT 1 FROM task_outbox WHERE task_id=tasks.task_id AND event_type='deploy_publication') THEN error_summary END
			FROM tasks WHERE execution_id IS NOT NULL`,
		`DROP INDEX IF EXISTS idx_tasks_execution_lease`,
		`ALTER TABLE tasks DROP COLUMN execution_state`,
		`ALTER TABLE tasks DROP COLUMN lease_expires_at`,
		`ALTER TABLE tasks DROP COLUMN execution_accepted_at`,
		`ALTER TABLE tasks DROP COLUMN execution_heartbeat_at`,
	},
}

// Old independent publication jobs cannot be safely replayed by the integrated publisher.
var operationStateMigration = sqliteMigration{
	version: 21,
	statements: []string{
		`ALTER TABLE operations ADD COLUMN image_check_id TEXT REFERENCES tasks(task_id)`,
		`CREATE TABLE IF NOT EXISTS operation_targets(
			operation_id TEXT NOT NULL REFERENCES operations(operation_id),
			node_id TEXT NOT NULL, task_id TEXT NOT NULL UNIQUE REFERENCES tasks(task_id),
			PRIMARY KEY(operation_id,node_id), UNIQUE(operation_id,task_id))`,
		`CREATE TABLE IF NOT EXISTS operation_actions(
			task_id TEXT PRIMARY KEY REFERENCES tasks(task_id), operation_id TEXT NOT NULL, target_id TEXT NOT NULL,
			kind TEXT NOT NULL CHECK(kind IN ('agent','controller','advance','prepare','edit')),
			FOREIGN KEY(operation_id,target_id) REFERENCES operation_targets(operation_id,task_id))`,
		`CREATE INDEX IF NOT EXISTS operation_ready ON operation_actions(kind,task_id)`,
	},
	backfill: backfillOperationState,
}

// v21 must decide whether publication can drain before the plan tables exist.
func v21Attempts(ctx context.Context, tx *sql.Tx, filter string, args ...any) ([]task.Attempt, error) {
	rows, err := tx.QueryContext(ctx, taskRecordColumns+" COALESCE(params_json,'')"+taskRecordFrom+filter, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var attempts []task.Attempt
	for rows.Next() {
		a, err := scanTaskFields(rows)
		if err != nil {
			return nil, err
		}
		attempts = append(attempts, a)
	}
	return attempts, rows.Err()
}

func backfillOperationState(ctx context.Context, tx *sql.Tx) error {
	var blocked string
	err := tx.QueryRowContext(ctx, `SELECT t.task_id FROM tasks t WHERE t.parent_task_id IS NULL AND (
		(t.type IN ('deploy','update','stop') AND t.publish_service=0 AND (
			t.status IN ('pending','running','awaiting_confirmation') OR
			(t.status='succeeded' AND EXISTS(SELECT 1 FROM task_outbox e WHERE e.task_id=t.task_id
				AND e.event_type='task_completed' AND e.processed_at IS NULL AND e.followups_completed_at IS NULL))))
		OR (t.dedupe_key LIKE 'post:%' AND t.type IN ('caddy_reload','dns_update','cloudflare_tunnel_sync')
			AND t.status IN ('pending','running','awaiting_confirmation'))) LIMIT 1`).Scan(&blocked)
	if err == nil {
		return fmt.Errorf("legacy service publication for task %s is unfinished; drain the publication queue with the previous controller before upgrading", blocked)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if _, err := tx.ExecContext(ctx, "ALTER TABLE tasks DROP COLUMN publish_service"); err != nil {
		return err
	}
	ids, err := queryIDs(ctx, tx, "SELECT DISTINCT operation_id FROM tasks WHERE parent_task_id IS NULL")
	if err != nil {
		return err
	}
	for _, id := range ids {
		attempts, err := v21Attempts(ctx, tx, "WHERE operation_id=? AND parent_task_id IS NULL ORDER BY operation_round,rowid", id)
		if err != nil {
			return err
		}
		op := task.Summarize(attempts)
		if err := saveOperation(ctx, tx, op); err != nil {
			return err
		}
		for _, a := range op.Latest {
			if err := setTarget(ctx, tx, a); err != nil {
				return err
			}
		}
	}
	active, err := v21Attempts(ctx, tx, "WHERE status IN ('pending','running','awaiting_confirmation')")
	if err != nil {
		return err
	}
	for _, a := range active {
		op, err := operationHeader(ctx, tx, a.OperationID)
		if err != nil {
			return err
		}

		action, err := op.Next(a)
		if err != nil {
			return err
		}
		// The v21 table has no scheduling columns. Publication is imported separately.
		if action == "" || action == task.Publish {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO operation_actions(task_id,operation_id,target_id,kind) VALUES(?,?,?,?)`,
			a.TaskID, a.OperationID, cmp.Or(a.ParentTaskID, a.TaskID), action); err != nil {
			return err
		}
	}
	return nil
}

// A publisher can have committed the terminal transition just before the old
// consumer crashed. Retire those deliveries without repeating their effects.
var operationPublicationMigration = sqliteMigration{
	version: 23,
	statements: []string{
		`ALTER TABLE operation_actions RENAME TO previous_actions`,
		`CREATE TABLE operation_actions(
			task_id TEXT PRIMARY KEY REFERENCES tasks(task_id), operation_id TEXT NOT NULL, target_id TEXT NOT NULL,
			kind TEXT NOT NULL CHECK(kind IN ('agent','controller','advance','prepare','edit','publish')),
			created_at TEXT NOT NULL, attempts INTEGER NOT NULL DEFAULT 0, next_attempt_at TEXT NOT NULL, last_error TEXT,
			FOREIGN KEY(operation_id,target_id) REFERENCES operation_targets(operation_id,task_id))`,
		`INSERT INTO operation_actions(task_id,operation_id,target_id,kind,created_at,next_attempt_at)
			SELECT w.task_id,w.operation_id,w.target_id,w.kind,t.created_at,t.created_at
			FROM previous_actions w JOIN tasks t ON t.task_id=w.task_id ORDER BY w.rowid`,
		`DROP TABLE previous_actions`,
		`CREATE INDEX operation_ready ON operation_actions(kind,created_at)`,
		`INSERT INTO operation_actions(task_id,operation_id,target_id,kind,created_at,attempts,next_attempt_at,last_error)
			SELECT t.task_id,t.operation_id,t.task_id,'publish',COALESCE(e.created_at,t.created_at),
				COALESCE(e.attempts,0),COALESCE(e.next_attempt_at,t.created_at),e.last_error
			FROM tasks t LEFT JOIN task_outbox e ON e.task_id=t.task_id AND e.event_type='deploy_publication'
			WHERE t.status='running' AND t.phase='publishing' AND e.processed_at IS NULL
			ORDER BY e.created_at,e.rowid`,
		`UPDATE task_outbox SET processed_at=strftime('%Y-%m-%dT%H:%M:%SZ','now')
			WHERE event_type='deploy_publication' AND processed_at IS NULL`,
	},
}
