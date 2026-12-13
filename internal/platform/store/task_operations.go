package store

import (
	"context"
	"errors"

	"forgejo.alexma.top/alexma233/composia/internal/core/task"
)

var ErrRetrySuperseded = errors.New("the failed task has been superseded")

// A delayed outbox delivery must report the original round, not a subsequent recovery.
func (db *DB) OperationAttempts(ctx context.Context, id string, throughRound uint32) ([]task.Record, error) {
	rows, err := db.sql.QueryContext(ctx, selectTaskRecords+`WHERE operation_id=? AND parent_task_id IS NULL AND (?=0 OR operation_round<=?) ORDER BY operation_round,rowid`, id, throughRound, throughRound)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var attempts []task.Record
	for rows.Next() {
		record, err := scanTaskRecord(rows)
		if err != nil {
			return nil, err
		}
		attempts = append(attempts, record)
	}
	return attempts, rows.Err()
}

func (db *DB) ValidateRetryTarget(ctx context.Context, record task.Record) error {
	return validateRetryTarget(ctx, db.sql, record.TaskID, record.OperationID, record.Round)
}

// Repeat the check in the admission transaction. Timestamps have only second precision.
func validateRetryTarget(ctx context.Context, db sqlTaskExecer, id, operationID string, round uint32) error {
	var valid bool
	err := db.QueryRowContext(ctx, `SELECT EXISTS (
 SELECT 1 FROM tasks t WHERE task_id=? AND operation_id=? AND operation_round=? AND status='failed' AND parent_task_id IS NULL
 AND NOT EXISTS (SELECT 1 FROM tasks n WHERE n.service_name=t.service_name AND n.rowid>t.rowid
 AND n.parent_task_id IS NULL AND (n.node_id=t.node_id OR n.type IN ('migrate','migrate_rollback'))
 AND (n.type=t.type OR n.type IN ('deploy','update','restore','migrate','migrate_rollback')
 OR (t.type IN ('deploy','update','stop','restart') AND n.type IN ('stop','restart')))))`, id, operationID, round).Scan(&valid)
	if err != nil {
		return err
	}
	if !valid {
		return ErrRetrySuperseded
	}
	return nil
}
