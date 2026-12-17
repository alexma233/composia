package store

import (
	"context"
	"errors"
	"time"

	"forgejo.alexma.top/alexma233/composia/internal/core/task"
)

func (db *DB) GetTaskChild(ctx context.Context, parentID string, kind task.Type) (task.Attempt, error) {
	return scanTaskRecord(db.sql.QueryRowContext(ctx, selectTaskRecords+"WHERE parent_task_id=? AND type=?", parentID, kind))
}

func (db *DB) ListTaskChildren(ctx context.Context, parentID string) ([]task.Attempt, error) {
	return taskRecords(ctx, db.sql, `WHERE parent_task_id=? ORDER BY rowid`, parentID)
}

func queryIDs(ctx context.Context, db sqlTaskExecer, query string, args ...any) ([]string, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// The Git write is external. Persist its intent for all targets before making it.
func (db *DB) BeginUpdateEdit(ctx context.Context, updates []task.Attempt, startedAt time.Time) error {
	if len(updates) == 0 {
		return ErrTaskExecutionConflict
	}
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, a := range updates {
		result, err := tx.ExecContext(ctx, `INSERT INTO task_steps(task_id,step_name,status,started_at)
			SELECT t.task_id,'persist_repo','running',? FROM tasks t JOIN operation_actions w ON w.task_id=t.task_id
			WHERE t.task_id=? AND t.operation_id=? AND t.operation_round=? AND t.phase='preparing'
			AND (w.kind='edit' OR (w.kind='prepare' AND EXISTS(SELECT 1 FROM tasks c WHERE c.parent_task_id=t.task_id AND c.type='backup' AND c.status='succeeded')))`,
			startedAt.UTC().Format(time.RFC3339), a.TaskID, updates[0].OperationID, updates[0].Round)
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil || n != 1 {
			return errors.Join(ErrTaskExecutionConflict, err)
		}
	}
	return tx.Commit()
}

// A successful edit, its revision pins and every target's delivery must become visible together.
func (db *DB) QueuePreparedUpdates(ctx context.Context, records []task.Attempt, revision, resultRevision string, edited bool) error {
	if len(records) == 0 {
		return ErrTaskExecutionConflict
	}
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, record := range records {
		if record.OperationID != records[0].OperationID || record.Round != records[0].Round {
			return ErrTaskExecutionConflict
		}
		if edited {
			result, err := tx.ExecContext(ctx, `UPDATE task_steps SET status='succeeded',finished_at=? WHERE task_id=? AND step_name='persist_repo' AND status='running'`, time.Now().UTC().Format(time.RFC3339), record.TaskID)
			if err != nil {
				return err
			}
			if n, err := result.RowsAffected(); err != nil || n != 1 {
				return errors.Join(ErrTaskExecutionConflict, err)
			}
		}

		result, err := tx.ExecContext(ctx, `UPDATE tasks SET repo_revision=?,result_revision=?,prepared_fingerprint=?
			WHERE task_id=? AND operation_id=? AND operation_round=? AND status='running' AND phase='preparing'
			AND (?3!='' OR COALESCE(fingerprint,'')='')
			AND EXISTS(SELECT 1 FROM operation_actions w WHERE w.task_id=tasks.task_id AND (w.kind='edit' OR
				(w.kind='prepare' AND EXISTS(SELECT 1 FROM tasks child WHERE child.parent_task_id=tasks.task_id AND child.type='backup' AND child.status='succeeded'))))`,
			revision, nullableString(resultRevision), record.Plan.Fingerprint, record.TaskID, record.OperationID, record.Round)
		if err != nil {
			return err
		}
		if count, err := result.RowsAffected(); err != nil || count != 1 {
			return errors.Join(ErrTaskExecutionConflict, err)
		}
		if err := applyChange(ctx, tx, record.TaskID, task.Change{Event: task.UpdatePrepared, At: time.Now().UTC()}); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (db *DB) FailPreparedUpdates(ctx context.Context, records []task.Attempt, at time.Time, reason string) error {
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, a := range records {
		var active bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM operation_actions WHERE task_id=? AND operation_id=? AND kind IN ('prepare','edit'))`, a.TaskID, a.OperationID).Scan(&active); err != nil {
			return err
		}
		if !active {
			return ErrTaskExecutionConflict
		}
		if err := completeAttempt(ctx, tx, a.TaskID, task.StatusFailed, at, reason); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// A finalized migration only needs its terminal write. Never repeat an uncertain external change.
func (db *DB) RecoverControllerAttempts(ctx context.Context, now time.Time) error {
	interrupted, err := taskRecords(ctx, db.sql, `WHERE work_kind IN ('prepare','edit','advance','controller')`)
	if err != nil {
		return err
	}
	for _, a := range interrupted {
		var finalized bool
		if a.IsMigration() {
			if err := db.sql.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM task_steps WHERE task_id=? AND step_name='finalize' AND status='succeeded')`, a.TaskID).Scan(&finalized); err != nil {
				return err
			}
		}
		reason := a.InterruptionReason(finalized)
		if reason == "" {
			continue
		}
		if err := db.CompleteTask(ctx, a.TaskID, task.StatusFailed, now, reason); err != nil {
			return err
		}
	}
	return nil
}
