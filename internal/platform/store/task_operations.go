package store

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"forgejo.alexma.top/alexma233/composia/internal/core/task"
)

var ErrRetrySuperseded = errors.New("the failed task has been superseded")

// CurrentOperation deliberately excludes superseded attempts from command decisions.
func (db *DB) CurrentOperation(ctx context.Context, id string) (task.Operation, error) {
	return db.readOperation(ctx, id, false)
}

// Historical attempt links and delegated steps resolve to the same intent.
func (db *DB) GetOperation(ctx context.Context, id string) (task.Operation, error) {
	return db.readOperation(ctx, id, true)
}

func (db *DB) readOperation(ctx context.Context, id string, history bool) (task.Operation, error) {
	tx, err := db.sql.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return task.Operation{}, err
	}
	defer func() { _ = tx.Rollback() }()
	var opID string
	err = tx.QueryRowContext(ctx, `SELECT operation_id FROM operations WHERE operation_id=?1
		UNION ALL SELECT COALESCE(p.operation_id,t.operation_id) FROM tasks t LEFT JOIN tasks p ON p.task_id=t.parent_task_id
		WHERE t.task_id=?1 LIMIT 1`, id).Scan(&opID)
	if errors.Is(err, sql.ErrNoRows) {
		return task.Operation{}, ErrTaskNotFound
	}
	if err != nil {
		return task.Operation{}, err
	}
	op, err := currentOperation(ctx, tx, opID)
	if err != nil || !history {
		return op, err
	}
	if err := loadOperationHistory(ctx, tx, &op); err != nil {
		return task.Operation{}, err
	}
	return op, nil
}

// Read all facts before evaluating any Git or node-dependent capabilities outside the transaction.
func loadOperationHistory(ctx context.Context, tx *sql.Tx, op *task.Operation) error {
	attempts, err := operationAttempts(ctx, tx, op.OperationID, 0)
	if err != nil {
		return err
	}
	for i := range attempts {
		if err := loadAttemptHistory(ctx, tx, &attempts[i]); err != nil {
			return err
		}
	}
	op.Attempts = attempts
	op.IncludeHistory()
	return nil
}

func loadAttemptHistory(ctx context.Context, tx *sql.Tx, a *task.Attempt) error {
	var err error
	a.Steps, err = listTaskSteps(ctx, tx, a.TaskID)
	if err != nil {
		return err
	}
	a.Executions, err = executionHistory(ctx, tx, a.TaskID)
	if err != nil || a.ParentTaskID != "" {
		return err
	}
	children, err := taskRecords(ctx, tx, "WHERE parent_task_id=? ORDER BY rowid", a.TaskID)
	if err != nil {
		return err
	}
	for i := range children {
		child := &children[i]
		if err := loadAttemptHistory(ctx, tx, child); err != nil {
			return err
		}
		for j := range a.Steps {
			if a.Steps[j].StepName == child.ParentStep {
				a.Steps[j].Delegated = child
				break
			}
		}
	}
	return nil
}

func operationHeader(ctx context.Context, tx *sql.Tx, id string) (task.Operation, error) {
	var op task.Operation
	var created string
	err := tx.QueryRowContext(ctx, `SELECT operation_id,type,COALESCE(service_name,''),COALESCE(node_id,''),source,COALESCE(triggered_by,''),
		created_at,status,round,total,succeeded,failed,COALESCE(image_check_id,'') FROM operations WHERE operation_id=?`, id).
		Scan(&op.OperationID, &op.Type, &op.ServiceName, &op.NodeID, &op.Source, &op.TriggeredBy, &created, &op.Status, &op.Round, &op.Total, &op.Succeeded, &op.Failed, &op.ImageCheckID)
	if errors.Is(err, sql.ErrNoRows) {
		return op, ErrTaskNotFound
	}
	if err != nil {
		return op, err
	}
	op.CreatedAt, err = time.Parse(time.RFC3339, created)
	return op, err
}

func currentOperation(ctx context.Context, tx *sql.Tx, id string) (task.Operation, error) {
	op, err := operationHeader(ctx, tx, id)
	if err != nil {
		return op, err
	}
	err = loadCurrentTargets(ctx, tx, &op)
	return op, err
}

func loadCurrentTargets(ctx context.Context, tx *sql.Tx, op *task.Operation) error {
	var err error
	op.Latest, err = taskRecords(ctx, tx, `WHERE task_id IN (SELECT task_id FROM operation_targets WHERE operation_id=?)
		ORDER BY (SELECT rowid FROM operation_targets target WHERE target.task_id=tasks_current.task_id)`, op.OperationID)
	if err != nil {
		return err
	}
	if len(op.Latest) == 0 {
		return ErrTaskNotFound
	}
	return nil
}

// A delayed outbox delivery must report the original round, not a subsequent recovery.
func (db *DB) OperationAttempts(ctx context.Context, id string, throughRound uint32) ([]task.Attempt, error) {
	return operationAttempts(ctx, db.sql, id, throughRound)
}

func operationAttempts(ctx context.Context, db sqlTaskExecer, id string, throughRound uint32) ([]task.Attempt, error) {
	return taskRecords(ctx, db, `WHERE operation_id=? AND parent_task_id IS NULL AND (?=0 OR operation_round<=?) ORDER BY operation_round,rowid`, id, throughRound, throughRound)
}

func saveOperation(ctx context.Context, tx *sql.Tx, op task.Operation) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO operations(operation_id,type,service_name,node_id,source,triggered_by,created_at,status,round,total,succeeded,failed,image_check_id)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(operation_id) DO UPDATE SET
			node_id=excluded.node_id,status=excluded.status,round=excluded.round,
			total=excluded.total,succeeded=excluded.succeeded,failed=excluded.failed`,
		op.OperationID, op.Type, nullableString(op.ServiceName), nullableString(op.NodeID), op.Source, nullableString(op.TriggeredBy),
		op.CreatedAt.UTC().Format(time.RFC3339), op.Status, op.Round, op.Total, op.Succeeded, op.Failed, nullableString(op.ImageCheckID))
	return err
}

func setTarget(ctx context.Context, tx *sql.Tx, a task.Attempt) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO operation_targets(operation_id,node_id,task_id) VALUES(?,?,?)
		ON CONFLICT(operation_id,node_id) DO UPDATE SET task_id=excluded.task_id`, a.OperationID, a.NodeID, a.TaskID)
	return err
}

// A transition, its dispatch and any notification share the caller's transaction.
func applyChange(ctx context.Context, tx *sql.Tx, id string, change task.Change) error {
	a, err := scanTaskRecord(tx.QueryRowContext(ctx, selectTaskRecords+"WHERE task_id=?", id))
	if err != nil {
		return err
	}
	op, err := currentOperation(ctx, tx, a.OperationID)
	if err != nil {
		return err
	}
	before, grant := a.Status, a.ExecutionID
	action, err := op.Apply(&a, change)
	if err != nil {
		return errors.Join(ErrTaskExecutionConflict, err)
	}
	row, err := tx.ExecContext(ctx, `UPDATE tasks SET status=?,phase=?,execution_id=?,started_at=?,finished_at=?,error_summary=?
		WHERE task_id=? AND status=? AND execution_id IS ?`, a.Status, nullableString(string(a.Phase)), nullableString(a.ExecutionID),
		nullableTime(a.StartedAt), nullableTime(a.FinishedAt), nullableString(a.ErrorSummary), a.TaskID, before, nullableString(grant))
	if err != nil {
		return err
	}
	if n, err := row.RowsAffected(); err != nil || n != 1 {
		return errors.Join(ErrTaskExecutionConflict, err)
	}
	if a.ParentTaskID == "" {
		if err := saveOperation(ctx, tx, op); err != nil {
			return err
		}
	}
	if err := saveAction(ctx, tx, a, action, change.At); err != nil {
		return err
	}
	if change.Event == task.UpdatePrepared && op.ImageUpdateReady() {
		if err := enqueueTaskOutboxEvent(ctx, tx, op.ImageCheckID, "image_update_applied", change.At); err != nil {
			return err
		}
	}
	if a.Status.Terminal() {
		return finalizeTaskOutcome(ctx, tx, id, change.At)
	}
	return nil
}

func saveAction(ctx context.Context, tx *sql.Tx, a task.Attempt, action task.Action, at time.Time) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM operation_actions WHERE task_id=?", a.TaskID); err != nil {
		return err
	}
	switch action {
	case "":
		return nil
	case task.Complete:
		return enqueueTaskOutboxEvent(ctx, tx, a.TaskID, string(action), at)
	case task.Offer, task.Claim, task.Advance, task.Prepare, task.Edit, task.Publish:
		_, err := tx.ExecContext(ctx, `INSERT INTO operation_actions(task_id,operation_id,target_id,kind,created_at,next_attempt_at)
			VALUES(?1,?2,?3,?4,?5,?5)`, a.TaskID, a.OperationID, cmp.Or(a.ParentTaskID, a.TaskID), action, at.UTC().Format(time.RFC3339))
		return err
	default:
		return fmt.Errorf("invalid operation action %q", action)
	}
}

// The serial controller worker leaves the action in place until the terminal write commits.
func (db *DB) NextPublication(ctx context.Context, now time.Time) (string, int, error) {
	var id string
	var attempts int
	err := db.sql.QueryRowContext(ctx, `SELECT task_id,attempts FROM operation_actions
		WHERE kind='publish' AND next_attempt_at<=? ORDER BY created_at,rowid LIMIT 1`, now.UTC().Format(time.RFC3339)).Scan(&id, &attempts)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, ErrNoPendingTask
	}
	return id, attempts, err
}

func (db *DB) RetryPublication(ctx context.Context, id string, attempts int, next time.Time, cause error) error {
	_, err := db.sql.ExecContext(ctx, `UPDATE operation_actions SET attempts=?,next_attempt_at=?,last_error=?
		WHERE task_id=? AND kind='publish'`, attempts, next.UTC().Format(time.RFC3339), cause.Error(), id)
	return err
}

// Only asynchronous preparations are owned by the worker. Edits without backups return their commit in the RPC.
func (db *DB) PreparingUpdates(ctx context.Context) ([]task.Attempt, error) {
	return taskRecords(ctx, db.sql, `WHERE task_id IN (SELECT task_id FROM operation_actions WHERE kind='prepare') ORDER BY rowid`)
}

func (db *DB) ActiveControllerAttempt(ctx context.Context) (task.Attempt, error) {
	return scanTaskRecord(db.sql.QueryRowContext(ctx, selectTaskRecords+`WHERE task_id IN (SELECT task_id FROM operation_actions WHERE kind='advance') ORDER BY rowid LIMIT 1`))
}

func taskRecords(ctx context.Context, db sqlTaskExecer, filter string, args ...any) ([]task.Attempt, error) {
	rows, err := db.QueryContext(ctx, selectTaskRecords+filter, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var records []task.Attempt
	for rows.Next() {
		record, err := scanTaskRecord(rows)
		if err != nil {
			return nil, err
		}
		records = append(records, record)
	}
	return records, rows.Err()
}

// A retry may invalidate a failed target while live capabilities are being evaluated.
func (db *DB) OperationRoundsChanged(ctx context.Context, rounds map[string]uint32) (bool, error) {
	if len(rounds) == 0 {
		return false, nil
	}
	tx, err := db.sql.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	check, err := tx.PrepareContext(ctx, `SELECT EXISTS(SELECT 1 FROM operations WHERE operation_id=? AND round!=?)`)
	if err != nil {
		return false, err
	}
	defer func() { _ = check.Close() }()
	for id, round := range rounds {
		var changed bool
		if err := check.QueryRowContext(ctx, id, round).Scan(&changed); err != nil || changed {
			return changed, err
		}
	}
	return false, nil
}

func (db *DB) ValidateRetryTarget(ctx context.Context, record task.Attempt) error {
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
