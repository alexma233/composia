package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"github.com/google/uuid"
)

var (
	ErrNoPendingTask         = errors.New("no pending task")
	ErrTaskNotFound          = errors.New("task not found")
	ErrTaskExecutionMismatch = errors.New("task execution does not match")
	ErrTaskExecutionConflict = errors.New("task execution result conflicts with the persisted result")
)

type ActiveServiceTaskError struct {
	ServiceName string
}

func (err ActiveServiceTaskError) Error() string {
	return fmt.Sprintf("service %q already has an active task", err.ServiceName)
}

type ActiveServiceInstanceTaskError struct {
	ServiceName string
	NodeID      string
}

type DuplicateTaskError struct{ DedupeKey string }

func (err DuplicateTaskError) Error() string {
	return fmt.Sprintf("task with dedupe key %q already exists", err.DedupeKey)
}

func (err ActiveServiceInstanceTaskError) Error() string {
	return fmt.Sprintf("service instance %q@%q already has an active task", err.ServiceName, err.NodeID)
}

type TaskAdmissionConstraints struct {
	// EnsureServiceInstances prepares missing service_instances rows as undeclared placeholders
	// inside the admission transaction, so tasks that own a not yet declared target instance can
	// be inserted. Existing rows are left untouched.
	EnsureServiceInstances []ServiceInstanceTarget
}

type ServiceInstanceTarget struct {
	ServiceName string
	NodeID      string
}

type TaskDetail struct {
	Record task.Attempt
	Steps  []task.Step
}

type sqlTaskExecer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func (db *DB) StartOperation(ctx context.Context, op task.Operation, target task.Attempt, c TaskAdmissionConstraints) (task.Attempt, error) {
	created, err := db.AdmitOperation(ctx, op, []task.Attempt{target}, c)
	if err != nil {
		return task.Attempt{}, err
	}
	return created[0], nil
}

// All top-level work starts here. Recheck a retry against the committed round under the same lock.
func (db *DB) AdmitOperation(ctx context.Context, op task.Operation, targets []task.Attempt, c TaskAdmissionConstraints) ([]task.Attempt, error) {
	if len(targets) == 0 {
		return nil, errors.New("an operation requires at least one target")
	}
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if op.Round == 0 {
		if op.OperationID == "" {
			op.OperationID = uuid.NewString()
		}
		if op.CreatedAt.IsZero() {
			op.CreatedAt = time.Now().UTC()
		}
		if op.Source == "" {
			return nil, errors.New("source is required")
		}
		var exists bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM operations WHERE operation_id=?)", op.OperationID).Scan(&exists); err != nil {
			return nil, err
		}
		if exists {
			return nil, ErrTaskExecutionConflict
		}
	} else {
		current, err := currentOperation(ctx, tx, op.OperationID)
		if err != nil {
			return nil, err
		}
		if current.Round != op.Round || current.Status != task.StatusFailed || current.Type != op.Type || current.ServiceName != op.ServiceName {
			return nil, ErrRetrySuperseded
		}
		op = current
	}
	plans := append([]task.Attempt(nil), targets...)
	for i := range plans {
		if plans[i].TaskID == "" {
			plans[i].TaskID = uuid.NewString()
		}
		if plans[i].CreatedAt.IsZero() {
			plans[i].CreatedAt = time.Now().UTC()
		}
	}
	if err := op.Admit(plans); err != nil {
		return nil, err
	}
	if op.RequiresInactiveService() {
		active, err := hasActiveServiceTaskTx(ctx, tx, op.ServiceName)
		if err != nil {
			return nil, err
		}
		if active {
			return nil, ActiveServiceTaskError{ServiceName: op.ServiceName}
		}
	}
	if err := ensureServiceInstancesTx(ctx, tx, c.EnsureServiceInstances); err != nil {
		return nil, err
	}
	if op.RequiresInactiveTargets() {
		for _, a := range plans {
			if err := checkTarget(ctx, tx, a); err != nil {
				return nil, err
			}
		}
	}
	if err := saveOperation(ctx, tx, op); err != nil {
		return nil, err
	}
	for _, r := range plans {
		if r.Round > 1 && r.Type != task.TypeMigrate {
			if err := validateRetryTarget(ctx, tx, r.AttemptOfTaskID, r.OperationID, r.Round-1); err != nil {
				return nil, err
			}
		}
		if err := insertTaskRecord(ctx, tx, r); err != nil {
			return nil, err
		}
		if err := setTarget(ctx, tx, r); err != nil {
			return nil, err
		}
		action, err := op.Next(r)
		if err != nil {
			return nil, err
		}
		if action != task.Complete {
			if err := saveAction(ctx, tx, r, action, r.CreatedAt); err != nil {
				return nil, err
			}
		}
	}
	if op.ImageUpdateReady() {
		if err := enqueueTaskOutboxEvent(ctx, tx, op.ImageCheckID, "image_update_applied", op.CreatedAt); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return plans, nil
}

func checkTarget(ctx context.Context, tx *sql.Tx, a task.Attempt) error {
	if a.ServiceName == "" || a.NodeID == "" {
		return errors.New("service_name and node_id are required")
	}
	active, err := hasActiveServiceInstanceTask(ctx, tx, a.ServiceName, a.NodeID, a.Type)
	if err != nil {
		return err
	}
	if active {
		return ActiveServiceInstanceTaskError{ServiceName: a.ServiceName, NodeID: a.NodeID}
	}
	return nil
}

func (db *DB) DelegateStep(ctx context.Context, child task.Attempt) (task.Attempt, error) {
	if child.ParentTaskID == "" || child.ParentStep == "" || child.OperationID != "" {
		return task.Attempt{}, ErrTaskExecutionConflict
	}
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return task.Attempt{}, err
	}
	defer func() { _ = tx.Rollback() }()
	parent, err := scanTaskRecord(tx.QueryRowContext(ctx, selectTaskRecords+"WHERE task_id=?", child.ParentTaskID))
	if err != nil {
		return task.Attempt{}, err
	}
	op, err := operationHeader(ctx, tx, parent.OperationID)
	if err != nil {
		return task.Attempt{}, err
	}
	if err := op.Delegate(parent, &child); err != nil {
		return task.Attempt{}, err
	}
	if child.TaskID == "" {
		child.TaskID = uuid.NewString()
	}
	if child.CreatedAt.IsZero() {
		child.CreatedAt = time.Now().UTC()
	}
	if parent.Type != task.TypeUpdate && child.ServiceName != "" {
		if err := checkTarget(ctx, tx, child); err != nil {
			return task.Attempt{}, err
		}
	}
	if err := insertTaskRecord(ctx, tx, child); err != nil {
		return task.Attempt{}, err
	}
	child.OperationID = op.OperationID
	action, err := op.Next(child)
	if err != nil {
		return task.Attempt{}, err
	}
	if err := saveAction(ctx, tx, child, action, child.CreatedAt); err != nil {
		return task.Attempt{}, err
	}
	if err := tx.Commit(); err != nil {
		return task.Attempt{}, err
	}
	return child, nil
}

func ensureServiceInstancesTx(ctx context.Context, execer sqlTaskExecer, targets []ServiceInstanceTarget) error {
	if len(targets) == 0 {
		return nil
	}
	updatedAt := time.Now().UTC().Format(time.RFC3339)
	for _, target := range targets {
		if target.ServiceName == "" || target.NodeID == "" {
			return errors.New("service_name and node_id are required")
		}
		if _, err := execer.ExecContext(ctx, `
			INSERT INTO service_instances (service_name, node_id, is_declared, runtime_status, updated_at)
			VALUES (?, ?, 0, ?, ?)
			ON CONFLICT(service_name, node_id) DO NOTHING
		`, target.ServiceName, target.NodeID, ServiceRuntimeUnknown, updatedAt); err != nil {
			return fmt.Errorf("ensure service instance %q@%q: %w", target.ServiceName, target.NodeID, err)
		}
	}
	return nil
}

var ErrNodeRetired = errors.New("target node is no longer configured")

func insertTaskRecord(ctx context.Context, execer *sql.Tx, record task.Attempt) error {
	if record.OriginalRevision == "" && record.Round <= 1 {
		record.OriginalRevision = record.RepoRevision
	}
	if (record.ParentTaskID == "") != (record.ParentStep == "") || record.ParentTaskID != "" && record.OperationID != "" {
		return ErrTaskExecutionConflict
	}
	if record.ParentStep != "" {
		result, err := execer.ExecContext(ctx, `INSERT INTO task_steps(task_id,step_name,status,started_at)
			SELECT task_id,?,'running',? FROM tasks WHERE task_id=? AND status='running' AND parent_task_id IS NULL`, record.ParentStep, record.CreatedAt.UTC().Format(time.RFC3339), record.ParentTaskID)
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil || n != 1 {
			return errors.Join(ErrTaskExecutionConflict, err)
		}
	}
	// A configuration reload may retire a node while a command is awaiting remote discovery.
	if !record.Status.Terminal() {
		var targets []string
		switch {
		case record.ParentTaskID == "" && record.IsMigration():
			targets = []string{record.Plan.SourceNodeID, record.Plan.TargetNodeID}
		case record.ParentTaskID != "" || task.RequiresOnlineNode(record.Type):
			targets = []string{record.NodeID}
		}
		for _, node := range targets {
			if node == "" {
				continue
			}
			var configured bool
			if err := execer.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM nodes WHERE node_id=? AND is_configured=1)", node).Scan(&configured); err != nil {
				return err
			}
			if !configured {
				return fmt.Errorf("%w: %q", ErrNodeRetired, node)
			}
		}
	}
	inputs := record.Plan
	plan, err := encodeTaskPlan(inputs)
	if err != nil {
		return fmt.Errorf("encode plan for task %q: %w", record.TaskID, err)
	}
	if record.ServiceName != "" && record.ParentTaskID == "" {
		if err := checkMigrationGuard(ctx, execer, record, inputs); err != nil {
			return err
		}
		var busy bool
		if err := execer.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM tasks WHERE service_name=? AND parent_task_id IS NULL AND type IN ('migrate','migrate_rollback') AND status IN ('pending','running','awaiting_confirmation'))`, record.ServiceName).Scan(&busy); err != nil {
			return err
		}
		if busy {
			return ActiveServiceTaskError{ServiceName: record.ServiceName}
		}
		if (record.Type == task.TypeMigrate && record.Round > 1) || record.Type == task.TypeMigrateRollback {
			if err := validateMigrationAction(ctx, execer, record.AttemptOfTaskID); err != nil {
				return err
			}
		}
	}
	if record.Type == task.TypeBackup || record.Type == task.TypeUpdate || record.Type == task.TypeRestart || record.Type == task.TypeImageCheck || (record.Type == task.TypeMigrate && record.ParentTaskID == "") || record.Type == task.TypeMigrateRollback || (record.Type == task.TypeRestore && record.ParentTaskID == "" && inputs.Restore != nil) {
		if err := checkAppliedVersion(ctx, execer, record, inputs); err != nil {
			return err
		}
	}
	_, err = execer.ExecContext(ctx, `
		INSERT INTO tasks (
			task_id,
			type,
			source,
			triggered_by,
			service_name,
			node_id,
			status,
			plan_json, service_dir, fingerprint, rustic_infra, stop_project, source_node_id, target_node_id, image_check_batch_id, docker_project,
			log_path,
			repo_revision,
			result_revision,
			attempt_of_task_id,
			created_at,
			started_at,
			finished_at,
			error_summary,
			dedupe_key,
			parent_task_id,
			operation_id, operation_round, original_revision,
			phase, parent_step
		)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		record.TaskID,
		string(record.Type),
		string(record.Source),
		nullableString(record.TriggeredBy),
		nullableString(record.ServiceName),
		nullableString(record.NodeID),
		string(record.Status),
		plan, nullableString(inputs.ServiceDir), nullableString(inputs.Fingerprint), inputs.RusticInfra, nullableString(inputs.StopProject),
		nullableString(inputs.SourceNodeID), nullableString(inputs.TargetNodeID), nullableString(inputs.ImageCheckBatchID), nil,
		nullableString(record.LogPath),
		nullableString(record.RepoRevision),
		nullableString(record.ResultRevision),
		nullableString(record.AttemptOfTaskID),
		record.CreatedAt.UTC().Format(time.RFC3339),
		nullableTime(record.StartedAt),
		nullableTime(record.FinishedAt),
		nullableString(record.ErrorSummary),
		nullableString(record.DedupeKey),
		nullableString(record.ParentTaskID),
		nullableString(record.OperationID), record.Round, nullableString(record.OriginalRevision),
		nullableString(string(record.Phase)), nullableString(string(record.ParentStep)),
	)
	if err != nil {
		if record.DedupeKey != "" && strings.Contains(strings.ToLower(err.Error()), "tasks.dedupe_key") {
			return DuplicateTaskError{DedupeKey: record.DedupeKey}
		}
		if isSQLiteUniqueConstraintError(err) {
			switch {
			case record.ServiceName != "" && record.NodeID != "":
				return ActiveServiceInstanceTaskError{ServiceName: record.ServiceName, NodeID: record.NodeID}
			case record.ServiceName != "":
				return ActiveServiceTaskError{ServiceName: record.ServiceName}
			}
		}
		return fmt.Errorf("create task %q: %w", record.TaskID, err)
	}
	if err := saveCheckpoints(ctx, execer, record.TaskID, inputs); err != nil {
		return err
	}
	if record.Source == task.SourceSchedule && record.ParentTaskID == "" {
		return acknowledgeSchedule(ctx, execer, record, inputs)
	}
	return nil
}

func (db *DB) GetTaskByDedupeKey(ctx context.Context, dedupeKey string) (task.Attempt, error) {
	var taskID string
	if err := db.sql.QueryRowContext(ctx, `SELECT task_id FROM tasks WHERE dedupe_key = ?`, dedupeKey).Scan(&taskID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return task.Attempt{}, ErrTaskNotFound
		}
		return task.Attempt{}, fmt.Errorf("get task by dedupe key %q: %w", dedupeKey, err)
	}
	detail, err := db.GetTask(ctx, taskID)
	if err != nil {
		return task.Attempt{}, err
	}
	detail.Record.DedupeKey = dedupeKey
	return detail.Record, nil
}

func isSQLiteUniqueConstraintError(err error) bool {
	if err == nil {
		return false
	}
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "unique constraint failed") && !strings.Contains(message, "tasks.task_id")
}

func (db *DB) ClaimNextPendingTaskOfType(ctx context.Context, kind task.Type, startedAt time.Time) (task.Attempt, error) {
	return db.claimTask(ctx, startedAt, nil, "WHERE task_id IN (SELECT task_id FROM operation_actions WHERE kind='controller') AND type=? ORDER BY created_at, task_id", kind)
}

func (db *DB) ClaimNextPendingTaskForNode(ctx context.Context, nodeID string, startedAt, leaseExpiresAt time.Time) (task.Attempt, error) {
	where := "WHERE task_id IN (SELECT task_id FROM operation_actions WHERE kind='agent') AND node_id=? ORDER BY created_at,rowid"
	return db.claimTask(ctx, startedAt, &leaseExpiresAt, where, nodeID)
}

func (db *DB) claimTask(ctx context.Context, startedAt time.Time, lease *time.Time, filter string, args ...any) (task.Attempt, error) {
	db.claimMu.Lock()
	defer db.claimMu.Unlock()

	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return task.Attempt{}, fmt.Errorf("begin claim task transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	record, err := scanTaskRecord(tx.QueryRowContext(ctx, selectTaskRecords+filter+" LIMIT 1", args...))
	if errors.Is(err, ErrTaskNotFound) {
		return task.Attempt{}, ErrNoPendingTask
	}
	if err != nil {
		return task.Attempt{}, err
	}

	var grant string
	if lease != nil {
		grant = uuid.NewString()
		if _, err := tx.ExecContext(ctx, `INSERT INTO task_executions(execution_id,task_id,state,offered_at,lease_expires_at) VALUES(?,?,?,?,?)`, grant, record.TaskID, task.ExecutionOffered, startedAt.UTC().Format(time.RFC3339), nullableTime(lease)); err != nil {
			return task.Attempt{}, err
		}
	}
	if err := applyChange(ctx, tx, record.TaskID, task.Change{Event: task.Claimed, At: startedAt.UTC(), ExecutionID: grant}); err != nil {
		return task.Attempt{}, err
	}
	record, err = scanTaskRecord(tx.QueryRowContext(ctx, selectTaskRecords+"WHERE task_id=?", record.TaskID))
	if err != nil {
		return task.Attempt{}, err
	}
	if err := tx.Commit(); err != nil {
		return task.Attempt{}, fmt.Errorf("commit claim task transaction: %w", err)
	}
	return record, nil
}

func (db *DB) DeferRestore(ctx context.Context, offer task.Attempt, reason string) error {
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	now := time.Now().UTC()
	if err := applyChange(ctx, tx, offer.TaskID, task.Change{Event: task.RestoreDeferred, At: now, ExecutionID: offer.ExecutionID, ErrorSummary: reason}); err != nil {
		return err
	}
	if err := closeExecution(ctx, tx, offer.TaskID, task.StatusFailed, reason, now); err != nil {
		return err
	}
	return tx.Commit()
}

func (db *DB) CompleteTask(ctx context.Context, taskID string, status task.Status, finishedAt time.Time, errorSummary string) error {
	if taskID == "" {
		return errors.New("task_id is required")
	}
	if !status.Terminal() {
		return fmt.Errorf("invalid terminal task status %q", status)
	}

	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin complete task transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := completeAttempt(ctx, tx, taskID, status, finishedAt, errorSummary); err != nil {
		return err
	}
	return tx.Commit()
}

func completeAttempt(ctx context.Context, tx *sql.Tx, taskID string, status task.Status, finishedAt time.Time, errorSummary string) error {
	if err := applyChange(ctx, tx, taskID, task.Change{Event: task.Finished, At: finishedAt, Status: status, ErrorSummary: errorSummary}); err != nil {
		return err
	}
	if err := closeExecution(ctx, tx, taskID, status, errorSummary, finishedAt); err != nil {
		return err
	}
	if status != task.StatusSucceeded {
		// An accepted child still owns its execution and must report the actual outcome.
		children, err := queryIDs(ctx, tx, `SELECT task_id FROM tasks WHERE parent_task_id=? AND (status='pending' OR (status='running' AND EXISTS(
			SELECT 1 FROM task_executions e WHERE e.execution_id=tasks.execution_id AND e.state='offered')))`, taskID)
		if err != nil {
			return err
		}
		for _, id := range children {
			if err := applyChange(ctx, tx, id, task.Change{Event: task.Finished, Status: task.StatusCancelled, At: finishedAt}); err != nil {
				return err
			}
			if err := closeExecution(ctx, tx, id, task.StatusCancelled, "", finishedAt); err != nil {
				return err
			}
		}
	}
	if err := finishRunningSteps(ctx, tx, taskID, status, finishedAt); err != nil {
		return err
	}
	return nil
}

func updateRuntimeFromAgentTask(ctx context.Context, tx *sql.Tx, a task.Attempt, status task.Status, at time.Time) error {
	if a.ServiceName == "" || a.NodeID == "" || (!a.Type.PublishesService() && a.Type != task.TypeRestart) {
		return nil
	}
	if status == task.StatusFailed {
		var touched, installed, publishing bool
		step := task.StepComposeUp
		if a.Type == task.TypeStop {
			step = task.StepComposeDown
		}
		if err := tx.QueryRowContext(ctx, `SELECT
			EXISTS(SELECT 1 FROM task_steps WHERE task_id=?1 AND step_name IN ('compose_up','compose_down')),
			EXISTS(SELECT 1 FROM task_steps WHERE task_id=?1 AND execution_id=?2 AND step_name=?3 AND status='succeeded'),
			EXISTS(SELECT 1 FROM task_steps WHERE task_id=?1 AND execution_id=?2 AND step_name IN ('caddy_sync','caddy_reload'))`,
			a.TaskID, a.ExecutionID, step).Scan(&touched, &installed, &publishing); err != nil {
			return err
		}
		// A Caddy step alone is not proof of installation. Keep the last explicit runtime report.
		switch {
		case a.PublishesService() && installed:
			status = task.StatusSucceeded
		case !touched || a.PublishesService() && publishing:
			return nil
		default:
			return updateServiceRuntime(ctx, tx, a.ServiceName, a.NodeID, ServiceRuntimeError, at)
		}
	}
	if status != task.StatusSucceeded {
		return nil
	}
	if a.Type == task.TypeDeploy || a.Type == task.TypeUpdate {
		if err := confirmServiceInstall(ctx, tx, a.TaskID, a.ExecutionID); err != nil {
			return err
		}
	}
	runtime := ServiceRuntimeRunning
	if a.Type == task.TypeStop {
		runtime = ServiceRuntimeStopped
	}
	return updateServiceRuntime(ctx, tx, a.ServiceName, a.NodeID, runtime, at)
}

func (db *DB) ValidateTaskExecution(ctx context.Context, taskID, executionID, nodeID string) (task.Attempt, error) {
	record, err := db.getTaskRecord(ctx, taskID)
	if err != nil {
		return task.Attempt{}, err
	}
	if executionID == "" || record.ExecutionID != executionID || record.NodeID != nodeID || record.Status != task.StatusRunning || !record.CanReport() {
		return task.Attempt{}, ErrTaskExecutionMismatch
	}
	return record, nil
}

func (db *DB) CompleteTaskExecution(ctx context.Context, taskID, executionID string, status task.Status, finishedAt time.Time, errorSummary string) error {
	if !status.Terminal() {
		return fmt.Errorf("invalid terminal task status %q", status)
	}
	if executionID == "" {
		return ErrTaskExecutionMismatch
	}
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin complete task execution transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	attempt, err := scanTaskRecord(tx.QueryRowContext(ctx, selectTaskRecords+" WHERE task_id=?", taskID))
	if err != nil {
		return err
	}
	if attempt.ExecutionID != executionID {
		return ErrTaskExecutionMismatch
	}
	if attempt.ExecutionState == task.ExecutionCompleted {
		if attempt.Result == status && attempt.ResultError == errorSummary {
			return nil
		}
		return ErrTaskExecutionConflict
	}
	if attempt.Status != task.StatusRunning || !attempt.CanReport() {
		return ErrTaskExecutionMismatch
	}
	outcome := status
	if plan := attempt.Plan.Restore; attempt.Type == task.TypeRestore && plan != nil {
		outcome, err = finishRestore(ctx, tx, taskID, *plan, status, finishedAt)
		if err != nil {
			return err
		}
	}
	if err := applyChange(ctx, tx, taskID, task.Change{Event: task.Reported, Status: outcome, At: finishedAt, ErrorSummary: errorSummary, ExecutionID: executionID}); err != nil {
		return err
	}
	if err := closeExecution(ctx, tx, taskID, status, errorSummary, finishedAt); err != nil {
		return err
	}
	if err := updateRuntimeFromAgentTask(ctx, tx, attempt, status, finishedAt); err != nil {
		return err
	}
	if err := finishRunningSteps(ctx, tx, taskID, status, finishedAt); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit completed task execution %q: %w", taskID, err)
	}
	return nil
}

func (db *DB) FailLostExecution(ctx context.Context, executionID string, finishedAt time.Time, summary string) (task.Attempt, error) {
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return task.Attempt{}, err
	}
	defer func() { _ = tx.Rollback() }()
	var id string
	err = tx.QueryRowContext(ctx, `SELECT task_id FROM tasks WHERE status='running' AND execution_id=?1 AND task_id=(
			SELECT task_id FROM task_executions WHERE execution_id=?1 AND state='lease_lost')
		AND NOT (type='restore' AND parent_task_id IS NULL AND EXISTS(SELECT 1 FROM task_restore_checkpoints r WHERE r.task_id=tasks.task_id AND r.action IN ('apply','confirm','rollback')))`, executionID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return task.Attempt{}, ErrTaskExecutionMismatch
	}
	if err != nil {
		return task.Attempt{}, err
	}
	if err := completeAttempt(ctx, tx, id, task.StatusFailed, finishedAt, summary); err != nil {
		return task.Attempt{}, err
	}
	record, err := scanTaskRecord(tx.QueryRowContext(ctx, selectTaskRecords+" WHERE task_id=?", id))
	if err != nil {
		return task.Attempt{}, err
	}
	if err := updateRuntimeFromAgentTask(ctx, tx, record, task.StatusFailed, finishedAt); err != nil {
		return task.Attempt{}, err
	}
	return record, tx.Commit()
}

func (db *DB) HasActiveServiceTask(ctx context.Context, serviceName string, except ...string) (bool, error) {
	return hasActiveServiceTask(ctx, db.sql, serviceName, true, except...)
}

func hasActiveServiceTaskTx(ctx context.Context, tx *sql.Tx, serviceName string) (bool, error) {
	return hasActiveServiceTask(ctx, tx, serviceName, false)
}

func hasActiveServiceTask(ctx context.Context, queryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, serviceName string, allowWaitingRestore bool, except ...string,
) (bool, error) {
	var count int
	query, args := appendStringFilterNotInClause(
		`SELECT COUNT(*) FROM tasks WHERE service_name = ? AND status IN (?, ?, ?) AND NOT (? AND type='restore' AND status='awaiting_confirmation')`,
		[]any{serviceName, task.StatusPending, task.StatusRunning, task.StatusAwaitingConfirmation, allowWaitingRestore}, "task_id", except)
	err := queryer.QueryRowContext(ctx, query, args...).Scan(&count)
	if err != nil {
		return false, fmt.Errorf("count active tasks for service %q: %w", serviceName, err)
	}
	return count > 0, nil
}

// A recovery target may not be in Git yet. Its owner pins the stop identity.
func (db *DB) RecoveryTarget(ctx context.Context, service, node string) (task.Attempt, error) {
	r, err := scanTaskRecord(db.sql.QueryRowContext(ctx, selectTaskRecords+`WHERE service_name=?1 AND parent_task_id IS NULL AND (
 (node_id=?2 AND type='restore' AND status='awaiting_confirmation' AND r.phase='switched') OR
 (type='migrate' AND operation_round=1 AND operation_id IN (SELECT operation_id FROM migration_guards WHERE service_name=?1 AND target_node=?2)))`, service, node))
	if errors.Is(err, ErrTaskNotFound) {
		return task.Attempt{}, nil
	}
	return r, err
}

func (db *DB) HasActiveServiceInstanceTask(ctx context.Context, serviceName, nodeID string) (bool, error) {
	return hasActiveServiceInstanceTask(ctx, db.sql, serviceName, nodeID, "")
}

func (db *DB) HasConflictingServiceInstanceTask(ctx context.Context, serviceName, nodeID string, kind task.Type) (bool, error) {
	return hasActiveServiceInstanceTask(ctx, db.sql, serviceName, nodeID, kind)
}

func hasActiveServiceInstanceTask(ctx context.Context, db sqlTaskExecer, serviceName, nodeID string, kind task.Type) (bool, error) {
	inspect := kind == task.TypeStop || kind == task.TypeImageCheck
	verify := kind == task.TypeBackup || kind == task.TypeRestart
	var active bool
	err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM tasks WHERE service_name=? AND node_id=? AND status IN ('pending','running','awaiting_confirmation')
    AND NOT (type='restore' AND status='awaiting_confirmation' AND (? OR (? AND EXISTS(SELECT 1 FROM task_restore_checkpoints r WHERE r.task_id=tasks.task_id AND r.phase='switched')))))`, serviceName, nodeID, inspect, verify).Scan(&active)
	return active, err
}

func (db *DB) HasMatchingTaskInWindow(ctx context.Context, source task.Source, taskType task.Type, serviceName, nodeID string, input task.Plan, windowStart time.Time) (bool, error) {
	expected, err := encodeTaskPlan(input)
	if err != nil {
		return false, err
	}
	windowEnd := windowStart.UTC().Add(time.Minute)
	rows, err := db.sql.QueryContext(ctx, `
		SELECT COALESCE(plan_json, '') FROM tasks
		WHERE source=? AND type=? AND service_name IS ? AND node_id IS ?
		AND created_at>=? AND created_at<?`, source, taskType, nullableString(serviceName), nullableString(nodeID),
		windowStart.UTC().Format(time.RFC3339), windowEnd.Format(time.RFC3339))
	if err != nil {
		return false, fmt.Errorf("find matching tasks in window: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var plan string
		if err := rows.Scan(&plan); err != nil {
			return false, err
		}
		if plan == expected {
			return true, nil
		}
	}
	return false, rows.Err()
}

func (db *DB) TaskNodeID(ctx context.Context, taskID string) (string, error) {
	var nodeID string
	if err := db.sql.QueryRowContext(ctx, `SELECT COALESCE(node_id, '') FROM tasks WHERE task_id = ?`, taskID).Scan(&nodeID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", ErrTaskNotFound
		}
		return "", fmt.Errorf("read task node_id for %q: %w", taskID, err)
	}
	return nodeID, nil
}

func (db *DB) ListOperations(
	ctx context.Context,
	statusFilters, serviceNameFilters, nodeIDFilters, typeFilters []string,
	excludeStatusFilters, excludeServiceNameFilters, excludeNodeIDFilters, excludeTypeFilters []string,
	page, limit uint32,
) ([]task.Operation, uint32, error) {
	if limit == 0 {
		limit = 100
	}
	if page == 0 {
		page = 1
	}

	whereClause := "WHERE 1"
	args := make([]any, 0, 20)
	whereClause, args = appendTaskFilterInClause(whereClause, args, "service_name", serviceNameFilters)
	whereClause, args = appendTaskFilterInClause(whereClause, args, "type", typeFilters)
	whereClause, args = appendTaskFilterNotInClause(whereClause, args, "service_name", excludeServiceNameFilters)
	whereClause, args = appendTaskFilterNotInClause(whereClause, args, "type", excludeTypeFilters)
	// Node filters select operations, never a subset of their outcomes.
	for i, nodes := range [][]string{nodeIDFilters, excludeNodeIDFilters} {
		if len(nodes) == 0 {
			continue
		}
		whereClause += " AND operation_id"
		if i == 1 {
			whereClause += " NOT"
		}
		whereClause, args = appendTaskFilterInClause(whereClause+" IN (SELECT operation_id FROM operation_targets WHERE 1", args, "node_id", nodes)
		whereClause += ")"
	}
	whereClause, args = appendTaskFilterInClause(whereClause, args, "status", statusFilters)
	whereClause, args = appendTaskFilterNotInClause(whereClause, args, "status", excludeStatusFilters)

	tx, err := db.sql.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = tx.Rollback() }()
	var totalCount uint32
	countQuery := `SELECT COUNT(*) FROM operations ` + whereClause
	if err := tx.QueryRowContext(ctx, countQuery, args...).Scan(&totalCount); err != nil {
		return nil, 0, fmt.Errorf("count tasks: %w", err)
	}

	offset := uint64(page-1) * uint64(limit)
	if offset >= uint64(totalCount) {
		return nil, totalCount, nil
	}
	query := `SELECT operation_id, type, status, COALESCE(service_name, ''), COALESCE(node_id, ''), created_at, total, succeeded, failed, round FROM operations ` + whereClause
	query += ` ORDER BY created_at DESC, operation_id DESC LIMIT ? OFFSET ?`
	args = append(args, limit, offset)

	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("list tasks: %w", err)
	}
	defer func() { _ = rows.Close() }()

	tasks := make([]task.Operation, 0, min(limit, totalCount))
	for rows.Next() {
		var record task.Operation
		var created string
		if err := rows.Scan(&record.OperationID, &record.Type, &record.Status, &record.ServiceName, &record.NodeID, &created, &record.Total, &record.Succeeded, &record.Failed, &record.Round); err != nil {
			return nil, 0, fmt.Errorf("scan task summary: %w", err)
		}
		record.CreatedAt, err = time.Parse(time.RFC3339, created)
		if err != nil {
			return nil, 0, err
		}
		tasks = append(tasks, record)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate task summaries: %w", err)
	}

	// Keep the filtered status and the failed targets that determine retry eligibility on one snapshot.
	for i := range tasks {
		if tasks[i].Status == task.StatusFailed {
			if err := loadCurrentTargets(ctx, tx, &tasks[i]); err != nil {
				return nil, 0, err
			}
			if tasks[i].Type == task.TypeMigrate {
				if err := loadAttemptHistory(ctx, tx, &tasks[i].Latest[0]); err != nil {
					return nil, 0, err
				}
			}
		}
	}
	return tasks, totalCount, nil
}

func appendTaskFilterInClause(whereClause string, args []any, column string, values []string) (string, []any) {
	return appendStringFilterInClause(whereClause, args, column, values)
}

func appendTaskFilterNotInClause(whereClause string, args []any, column string, values []string) (string, []any) {
	return appendStringFilterNotInClause(whereClause, args, column, values)
}

func (db *DB) GetTask(ctx context.Context, taskID string) (TaskDetail, error) {
	record, err := db.getTaskRecord(ctx, taskID)
	if err != nil {
		return TaskDetail{}, err
	}
	steps, err := db.ListTaskSteps(ctx, taskID)
	if err != nil {
		return TaskDetail{}, err
	}
	return TaskDetail{Record: record, Steps: steps}, nil
}

func (db *DB) ListTaskSteps(ctx context.Context, taskID string) ([]task.Step, error) {
	return listTaskSteps(ctx, db.sql, taskID)
}

func listTaskSteps(ctx context.Context, q sqlTaskExecer, taskID string) ([]task.Step, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT step_name, status, COALESCE(started_at, ''), COALESCE(finished_at, ''), COALESCE(execution_id,'')
		FROM task_steps
		WHERE task_id = ?
		ORDER BY started_at ASC, rowid ASC
	`, taskID)
	if err != nil {
		return nil, fmt.Errorf("list task steps for %q: %w", taskID, err)
	}
	defer func() { _ = rows.Close() }()

	steps := make([]task.Step, 0)
	for rows.Next() {
		var stepName string
		var status string
		var startedAt string
		var finishedAt string
		var executionID string
		if err := rows.Scan(&stepName, &status, &startedAt, &finishedAt, &executionID); err != nil {
			return nil, fmt.Errorf("scan task step for %q: %w", taskID, err)
		}
		parsedStartedAt, err := parseNullableRFC3339(startedAt, fmt.Sprintf("task %q step %q started_at", taskID, stepName))
		if err != nil {
			return nil, err
		}
		parsedFinishedAt, err := parseNullableRFC3339(finishedAt, fmt.Sprintf("task %q step %q finished_at", taskID, stepName))
		if err != nil {
			return nil, err
		}
		steps = append(steps, task.Step{
			ExecutionID: executionID,
			TaskID:      taskID,
			StepName:    task.StepName(stepName),
			Status:      task.Status(status),
			StartedAt:   parsedStartedAt,
			FinishedAt:  parsedFinishedAt,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate task steps for %q: %w", taskID, err)
	}
	return steps, nil
}

func (db *DB) UpsertTaskStep(ctx context.Context, step task.Step) error {
	if step.TaskID == "" {
		return errors.New("task step task_id is required")
	}
	if step.StepName == "" {
		return errors.New("task step step_name is required")
	}
	if step.Status == "" {
		return errors.New("task step status is required")
	}

	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin task step upsert: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := saveStep(ctx, tx, step); err != nil {
		return err
	}
	return tx.Commit()
}

func saveStep(ctx context.Context, tx *sql.Tx, step task.Step) error {
	if step.ExecutionID != "" {
		var allowed bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM task_executions e JOIN tasks t ON t.execution_id=e.execution_id
			WHERE t.task_id=? AND e.execution_id=? AND t.status='running' AND e.state IN ('accepted','lease_lost'))`, step.TaskID, step.ExecutionID).Scan(&allowed); err != nil {
			return err
		}
		if !allowed {
			return ErrTaskExecutionMismatch
		}
	}
	var current string
	err := tx.QueryRowContext(ctx, `SELECT status FROM task_steps WHERE task_id = ? AND step_name = ?`, step.TaskID, string(step.StepName)).Scan(&current)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("read task step %q for task %q: %w", step.StepName, step.TaskID, err)
	}
	if err == nil {
		currentStatus := task.Status(current)
		if currentStatus.Terminal() {
			if currentStatus == step.Status {
				return nil
			}
			return ErrTaskExecutionConflict
		}
		if currentStatus == task.StatusRunning && step.Status == task.StatusPending {
			return ErrTaskExecutionConflict
		}
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO task_steps (task_id, step_name, status, started_at, finished_at,execution_id)
		VALUES (?, ?, ?, ?, ?,?)
		ON CONFLICT(task_id, step_name) DO UPDATE SET
			status = excluded.status,
			started_at = excluded.started_at,
			finished_at = excluded.finished_at,
			execution_id=COALESCE(excluded.execution_id,task_steps.execution_id)
	`,
		step.TaskID,
		string(step.StepName),
		string(step.Status),
		nullableTime(step.StartedAt),
		nullableTime(step.FinishedAt), nullableString(step.ExecutionID),
	)
	if err != nil {
		return fmt.Errorf("upsert task step %q for task %q: %w", step.StepName, step.TaskID, err)
	}
	return nil
}

func finishRunningSteps(ctx context.Context, tx *sql.Tx, taskID string, status task.Status, finishedAt time.Time) error {
	if _, err := tx.ExecContext(ctx, `
		UPDATE task_steps SET status = ?, finished_at = COALESCE(finished_at, ?)
		WHERE task_id = ? AND status = ?
	`, status, finishedAt.UTC().Format(time.RFC3339), taskID, task.StatusRunning); err != nil {
		return fmt.Errorf("finalize running steps for task %q: %w", taskID, err)
	}
	return nil
}

const taskRecordColumns = `
		SELECT task_id, type, source, COALESCE(triggered_by, ''), COALESCE(service_name, ''), COALESCE(node_id, ''),
		       status, COALESCE(log_path, ''), COALESCE(repo_revision, ''),
		       COALESCE(result_revision, ''), COALESCE(attempt_of_task_id, ''), created_at,
		       COALESCE(started_at, ''), COALESCE(finished_at, ''), COALESCE(error_summary, ''),
		       COALESCE(execution_id, ''), COALESCE(execution_state, ''), COALESCE(lease_expires_at, ''),
		       COALESCE(execution_accepted_at, ''), COALESCE(execution_heartbeat_at, ''), COALESCE(parent_task_id, ''), COALESCE(operation_id,owner_id,''), COALESCE(owner_round,operation_round), COALESCE(original_revision,''),COALESCE(tasks_current.phase,''),COALESCE(parent_step,''),
		       COALESCE(result,''),COALESCE(result_error,''),`

const taskRecordFrom = `
		FROM (SELECT t.*,t.rowid AS rowid,w.kind AS work_kind,p.operation_id AS owner_id,p.operation_round AS owner_round,e.state AS execution_state,e.lease_expires_at,e.result,e.result_error,
			e.accepted_at AS execution_accepted_at,e.heartbeat_at AS execution_heartbeat_at
			FROM tasks t LEFT JOIN tasks p ON t.parent_task_id=p.task_id LEFT JOIN operation_actions w ON w.task_id=t.task_id LEFT JOIN task_executions e ON e.execution_id=t.execution_id) AS tasks_current `

const selectTaskRecords = taskRecordColumns + `
		COALESCE(plan_json,''), prepared_fingerprint, r.action, r.progress_json,
		m.source_json, m.target_digest, m.restore_items_json, m.evidence_json, m.reconciled_by` +
	taskRecordFrom + `
		LEFT JOIN task_restore_checkpoints r USING(task_id)
		LEFT JOIN task_migration_checkpoints m USING(task_id) `

func (db *DB) getTaskRecord(ctx context.Context, taskID string) (task.Attempt, error) {
	return scanTaskRecord(db.sql.QueryRowContext(ctx, selectTaskRecords+`WHERE task_id = ?`, taskID))
}

func scanTaskRecord(row interface{ Scan(...any) error }) (task.Attempt, error) {
	var c taskCheckpoints
	record, err := scanTaskFields(row, &c.preparedFingerprint, &c.action, &c.progress,
		&c.source, &c.targetDigest, &c.items, &c.evidence, &c.reconciledBy)
	if err != nil {
		return task.Attempt{}, err
	}
	if err := c.apply(&record); err != nil {
		return task.Attempt{}, fmt.Errorf("read checkpoints for %q: %w", record.TaskID, err)
	}
	return record, nil
}

func scanTaskFields(row interface{ Scan(...any) error }, extra ...any) (task.Attempt, error) {
	var record task.Attempt
	var rawPlan []byte
	var rawType string
	var rawSource string
	var rawStatus string
	var createdAt string
	var startedAt string
	var finishedAt string
	var leaseExpiresAt, executionAcceptedAt, executionHeartbeatAt string
	if err := row.Scan(append([]any{
		&record.TaskID,
		&rawType,
		&rawSource,
		&record.TriggeredBy,
		&record.ServiceName,
		&record.NodeID,
		&rawStatus,
		&record.LogPath,
		&record.RepoRevision,
		&record.ResultRevision,
		&record.AttemptOfTaskID,
		&createdAt,
		&startedAt,
		&finishedAt,
		&record.ErrorSummary,
		&record.ExecutionID,
		&record.ExecutionState,
		&leaseExpiresAt,
		&executionAcceptedAt,
		&executionHeartbeatAt,
		&record.ParentTaskID, &record.OperationID, &record.Round, &record.OriginalRevision, &record.Phase, &record.ParentStep, &record.Result, &record.ResultError,
		&rawPlan,
	}, extra...)...); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return task.Attempt{}, ErrTaskNotFound
		}
		return task.Attempt{}, fmt.Errorf("get task %q: %w", record.TaskID, err)
	}

	if len(rawPlan) > 0 {
		if err := json.Unmarshal(rawPlan, &record.Plan); err != nil {
			return task.Attempt{}, fmt.Errorf("decode plan for task %q: %w", record.TaskID, err)
		}
	}
	parsedCreatedAt, err := time.Parse(time.RFC3339, createdAt)
	if err != nil {
		return task.Attempt{}, fmt.Errorf("parse task %q created_at: %w", record.TaskID, err)
	}

	record.Type = task.Type(rawType)
	record.Source = task.Source(rawSource)
	record.Status = task.Status(rawStatus)
	record.CreatedAt = parsedCreatedAt.UTC()
	parsedStartedAt, err := parseNullableRFC3339(startedAt, fmt.Sprintf("task %q started_at", record.TaskID))
	if err != nil {
		return task.Attempt{}, err
	}
	parsedFinishedAt, err := parseNullableRFC3339(finishedAt, fmt.Sprintf("task %q finished_at", record.TaskID))
	if err != nil {
		return task.Attempt{}, err
	}
	record.StartedAt = parsedStartedAt
	record.FinishedAt = parsedFinishedAt
	record.LeaseExpiresAt, err = parseNullableRFC3339(leaseExpiresAt, fmt.Sprintf("task %q lease_expires_at", record.TaskID))
	if err != nil {
		return task.Attempt{}, err
	}
	record.ExecutionAcceptedAt, err = parseNullableRFC3339(executionAcceptedAt, fmt.Sprintf("task %q execution_accepted_at", record.TaskID))
	if err != nil {
		return task.Attempt{}, err
	}
	record.ExecutionHeartbeatAt, err = parseNullableRFC3339(executionHeartbeatAt, fmt.Sprintf("task %q execution_heartbeat_at", record.TaskID))
	if err != nil {
		return task.Attempt{}, err
	}
	return record, nil
}

func nullableString(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func nullableTime(value *time.Time) any {
	if value == nil {
		return nil
	}
	return value.UTC().Format(time.RFC3339)
}

func parseNullableRFC3339(value, label string) (*time.Time, error) {
	if value == "" {
		return nil, nil //nolint:nilnil
	}
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", label, err)
	}
	parsed = parsed.UTC()
	return &parsed, nil
}

func finalizeTaskOutcome(ctx context.Context, tx *sql.Tx, taskID string, finishedAt time.Time) error {
	var serviceName, nodeID, parentID string
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(service_name, ''), COALESCE(node_id, ''), COALESCE(parent_task_id, '') FROM tasks WHERE task_id = ?`, taskID).Scan(&serviceName, &nodeID, &parentID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrTaskNotFound
		}
		return fmt.Errorf("read completed task %q for service refresh: %w", taskID, err)
	}
	if serviceName == "" || parentID != "" {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE services
		SET last_task_id = ?, updated_at = ?
		WHERE service_name = ?
	`, taskID, finishedAt.UTC().Format(time.RFC3339), serviceName); err != nil {
		return fmt.Errorf("update service summary for %q: %w", serviceName, err)
	}
	if nodeID != "" {
		if _, err := tx.ExecContext(ctx, `
			UPDATE service_instances
			SET last_task_id = ?, updated_at = ?
			WHERE service_name = ? AND node_id = ?
		`, taskID, finishedAt.UTC().Format(time.RFC3339), serviceName, nodeID); err != nil {
			return fmt.Errorf("update service instance summary for %q@%q: %w", serviceName, nodeID, err)
		}
	}
	return nil
}
