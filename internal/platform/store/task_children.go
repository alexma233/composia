package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"forgejo.alexma.top/alexma233/composia/internal/core/task"
)

func (db *DB) GetTaskChild(ctx context.Context, parentID string, kind task.Type) (task.Record, error) {
	var id string
	if err := db.sql.QueryRowContext(ctx, `SELECT task_id FROM tasks WHERE parent_task_id = ? AND type = ?`, parentID, kind).Scan(&id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return task.Record{}, ErrTaskNotFound
		}
		return task.Record{}, err
	}
	return db.getTaskRecord(ctx, id)
}

func (db *DB) ListTaskChildren(ctx context.Context, parentID string) ([]task.Record, error) {
	ids, err := db.taskIDs(ctx, `SELECT task_id FROM tasks WHERE parent_task_id = ? ORDER BY rowid`, parentID)
	if err != nil {
		return nil, err
	}
	children := make([]task.Record, 0, len(ids))
	for _, id := range ids {
		child, err := db.getTaskRecord(ctx, id)
		if err != nil {
			return nil, err
		}
		children = append(children, child)
	}
	return children, nil
}

func (db *DB) taskIDs(ctx context.Context, query string, arg any) ([]string, error) {
	rows, err := db.sql.QueryContext(ctx, query, arg)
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

func (db *DB) QueuePreparedUpdates(ctx context.Context, records []task.Record, revision, resultRevision string) error {
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, record := range records {
		result, err := tx.ExecContext(ctx, `
			UPDATE tasks SET status = ?, execution_state = NULL, repo_revision = ?, result_revision = ?, params_json = ?
			WHERE task_id = ? AND execution_state = ? AND (
				COALESCE(json_extract(params_json, '$.update_backup'), 0) = 0 OR EXISTS (
					SELECT 1 FROM tasks AS backup WHERE backup.parent_task_id = tasks.task_id AND backup.type = ? AND backup.status = ?
				)
			)
		`, task.StatusPending, revision, nullableString(resultRevision), record.ParamsJSON, record.TaskID, task.ExecutionPreparing, task.TypeBackup, task.StatusSucceeded)
		if err != nil {
			return err
		}
		if count, err := result.RowsAffected(); err != nil || count != 1 {
			return errors.Join(ErrTaskExecutionConflict, err)
		}
	}
	return tx.Commit()
}

func (db *DB) FailInterruptedUpdatePreparations(ctx context.Context, now time.Time) error {
	ids, err := db.taskIDs(ctx, `SELECT task_id FROM tasks WHERE execution_state = ?`, task.ExecutionPreparing)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := db.CompleteTask(ctx, id, task.StatusFailed, now, "update preparation was interrupted by a controller restart"); err != nil {
			return err
		}
	}
	return nil
}
