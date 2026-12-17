package store

import (
	"context"
	"database/sql"
	"time"

	"forgejo.alexma.top/alexma233/composia/internal/core/task"
)

func (db *DB) Executions(ctx context.Context, id string) ([]task.Execution, error) {
	return executionHistory(ctx, db.sql, id)
}

func executionHistory(ctx context.Context, q sqlTaskExecer, id string) ([]task.Execution, error) {
	rows, err := q.QueryContext(ctx, `SELECT execution_id,state,COALESCE(result,''),COALESCE(offered_at,''),COALESCE(accepted_at,''),COALESCE(heartbeat_at,''),COALESCE(lease_expires_at,''),COALESCE(completed_at,'')
		FROM task_executions WHERE task_id=? ORDER BY rowid`, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var history []task.Execution
	for rows.Next() {
		var e task.Execution
		var offered, accepted, heartbeat, expires, completed string
		if err := rows.Scan(&e.ExecutionID, &e.ExecutionState, &e.Result, &offered, &accepted, &heartbeat, &expires, &completed); err != nil {
			return nil, err
		}
		if e.OfferedAt, err = parseNullableRFC3339(offered, "offered_at"); err != nil {
			return nil, err
		}
		if e.ExecutionAcceptedAt, err = parseNullableRFC3339(accepted, "accepted_at"); err != nil {
			return nil, err
		}
		if e.ExecutionHeartbeatAt, err = parseNullableRFC3339(heartbeat, "heartbeat_at"); err != nil {
			return nil, err
		}
		if e.LeaseExpiresAt, err = parseNullableRFC3339(expires, "lease_expires_at"); err != nil {
			return nil, err
		}
		if e.CompletedAt, err = parseNullableRFC3339(completed, "completed_at"); err != nil {
			return nil, err
		}
		history = append(history, e)
	}
	return history, rows.Err()
}

func (db *DB) AcknowledgeTaskExecution(ctx context.Context, id, execution string, at, expires time.Time) error {
	return db.extendExecution(ctx, id, execution, at, expires, true)
}

func (db *DB) RenewTaskExecution(ctx context.Context, id, execution string, at, expires time.Time) error {
	return db.extendExecution(ctx, id, execution, at, expires, false)
}

func (db *DB) extendExecution(ctx context.Context, id, execution string, at, expires time.Time, acknowledge bool) error {
	result, err := db.sql.ExecContext(ctx, `UPDATE task_executions SET state='accepted', accepted_at=COALESCE(accepted_at,?1),
		heartbeat_at=?1, lease_expires_at=?2 WHERE task_id=?3 AND execution_id=?4
		AND (state='accepted' OR (?5 AND state='offered' AND lease_expires_at>=?1) OR (NOT ?5 AND state='lease_lost'))
		AND EXISTS(SELECT 1 FROM tasks WHERE task_id=?3 AND execution_id=?4 AND status='running')`,
		at.UTC().Format(time.RFC3339), expires.UTC().Format(time.RFC3339), id, execution, acknowledge)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil {
		return err
	} else if n != 1 {
		return ErrTaskExecutionMismatch
	}
	return nil
}

// Publication and confirmation can finish after a grant has already been closed.
func closeExecution(ctx context.Context, tx *sql.Tx, id string, result task.Status, summary string, at time.Time) error {
	_, err := tx.ExecContext(ctx, `UPDATE task_executions SET state='completed',lease_expires_at=NULL,result=?,result_error=?,completed_at=?
		WHERE task_id=? AND state IN ('offered','accepted','lease_lost')`, result, nullableString(summary), at.UTC().Format(time.RFC3339), id)
	return err
}

func (db *DB) SweepExpiredTaskExecutions(ctx context.Context, now time.Time) (int64, int64, error) {
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, err
	}
	defer func() { _ = tx.Rollback() }()
	at := now.UTC().Format(time.RFC3339)
	expired, err := queryIDs(ctx, tx, `UPDATE task_executions SET state='expired',completed_at=?1
		WHERE state='offered' AND lease_expires_at<?1 RETURNING task_id`, at)
	if err != nil {
		return 0, 0, err
	}
	for _, id := range expired {
		if err := applyChange(ctx, tx, id, task.Change{Event: task.OfferExpired, At: now}); err != nil {
			return 0, 0, err
		}
	}
	lost, err := tx.ExecContext(ctx, `UPDATE task_executions SET state='lease_lost' WHERE state='accepted' AND lease_expires_at<?`, at)
	if err != nil {
		return 0, 0, err
	}
	count, err := lost.RowsAffected()
	if err != nil {
		return 0, 0, err
	}
	return int64(len(expired)), count, tx.Commit()
}
