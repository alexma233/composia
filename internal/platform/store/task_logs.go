package store

import (
	"context"
	"database/sql"
	"errors"
)

// Restore decisions reuse an attempt, but an old stream must never advance a new grant's cursor.
func (db *DB) AppendTaskLog(ctx context.Context, attempt, execution string, seq uint64, appendChunk func(string) error) (uint64, error) {
	db.logMu.Lock()
	defer db.logMu.Unlock()
	var confirmed uint64
	var path string
	err := db.sql.QueryRowContext(ctx, `SELECT t.log_confirmed_seq, COALESCE(t.log_path,'')
        FROM tasks t JOIN task_executions e ON t.execution_id=e.execution_id
        WHERE t.task_id=? AND t.execution_id=? AND t.status='running' AND e.state IN ('accepted','lease_lost')`, attempt, execution).Scan(&confirmed, &path)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrTaskExecutionMismatch
	}
	if err != nil || seq != confirmed+1 {
		return confirmed, err
	}
	// Do not tie up the controller's only SQLite connection during a file write.
	if err := appendChunk(path); err != nil {
		return 0, err
	}
	result, err := db.sql.ExecContext(context.WithoutCancel(ctx), `UPDATE tasks SET log_confirmed_seq=? WHERE task_id=? AND execution_id=? AND log_confirmed_seq=?`, seq, attempt, execution, confirmed)
	if err != nil {
		return 0, err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return 0, errors.Join(ErrTaskExecutionMismatch, err)
	}
	return seq, nil
}
