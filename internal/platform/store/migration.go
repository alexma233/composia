package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"forgejo.alexma.top/alexma233/composia/internal/core/backup"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
)

func (db *DB) RecordMigrationEvidence(ctx context.Context, id, execution, node string, evidence backup.MigrationEvidence) error {
	raw, err := json.Marshal(evidence)
	if err != nil {
		return err
	}
	result, err := db.sql.ExecContext(ctx, `UPDATE tasks SET params_json=json_set(params_json,'$.migration_evidence',json(?1)) WHERE task_id=?2 AND execution_id=?3 AND node_id=?4 AND parent_task_id IS NOT NULL AND params_json->'migration' IS NOT NULL AND type IN ('migrate','stop','restore') AND status='running' AND execution_id IN (SELECT execution_id FROM task_executions WHERE state='accepted') AND (params_json->'migration_evidence' IS NULL OR params_json->'migration_evidence'=json(?1))`, string(raw), id, execution, node)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return errors.Join(err, ErrTaskExecutionConflict)
	}
	return nil
}

func (db *DB) ValidateMigrationAction(ctx context.Context, id string) error {
	return validateMigrationAction(ctx, db.sql, id)
}

// A later service mutation invalidates even a retry requested through an old execution ID.
func validateMigrationAction(ctx context.Context, db sqlTaskExecer, id string) error {
	var ok bool
	err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM tasks t WHERE t.task_id=? AND t.type='migrate' AND t.parent_task_id IS NULL AND t.status='failed' AND t.operation_id IS NOT NULL AND t.params_json->>'reconciled_by' IS NULL AND NOT EXISTS (
 SELECT 1 FROM tasks n WHERE (n.service_name=t.service_name AND (n.status IN ('pending','running','awaiting_confirmation') OR (n.rowid>t.rowid AND n.parent_task_id IS NULL AND n.type NOT IN ('image_check','backup','stop'))))
 OR (n.rowid>t.rowid AND n.type IN ('docker_start','docker_restart') AND n.node_id IN (t.params_json->>'source_node_id',t.params_json->>'target_node_id') AND n.params_json->>'docker_project'=t.params_json->>'stop_project')))`, id).Scan(&ok)
	if err != nil {
		return err
	}
	if !ok {
		return ErrRetrySuperseded
	}
	return nil
}

// Evidence and the step that consumed it must never diverge on a failed commit.
func (db *DB) SaveMigrationCheckpoint(ctx context.Context, step task.Step, params string) error {
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	result, err := tx.ExecContext(ctx, `UPDATE tasks SET params_json=? WHERE task_id=? AND status='running'
		AND type IN ('migrate','migrate_rollback') AND parent_task_id IS NULL
		AND EXISTS(SELECT 1 FROM tasks child WHERE child.parent_task_id=tasks.task_id AND child.parent_step=? AND child.status='succeeded')`, params, step.TaskID, step.StepName)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return errors.Join(ErrTaskExecutionConflict, err)
	}
	if err := saveStep(ctx, tx, step); err != nil {
		return err
	}
	return tx.Commit()
}

// The migration bundle is not addressable by Git until the topology commit exists.
func (db *DB) ConfirmMigrationInstall(ctx context.Context, record task.Attempt, revision, fingerprint string, pushed bool) error {
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// Retrying a failed push after unrelated commits must keep the original topology revision.
	result, err := tx.ExecContext(ctx, `UPDATE service_instances AS s SET application_unknown=0,
 applied_revision=CASE WHEN s.mutation_execution_id=d.execution_id THEN ?1 ELSE s.applied_revision END,
 applied_fingerprint=?2, applied_service_dir=d.params_json->>'service_dir', applied_rustic=COALESCE(d.params_json->>'rustic_infra',0),mutation_execution_id=NULL
 FROM tasks d JOIN tasks p ON d.parent_task_id=p.task_id WHERE p.operation_id=?3 AND p.type='migrate' AND d.type='deploy' AND d.status='succeeded' AND d.execution_id IN (SELECT execution_id FROM task_executions WHERE state='completed') AND d.params_json->>'fingerprint'=?2 AND d.service_name=s.service_name AND d.node_id=s.node_id
 AND (s.mutation_execution_id=d.execution_id OR (s.application_unknown=0 AND s.applied_fingerprint=?2 AND s.applied_revision IN (SELECT result_revision FROM tasks WHERE operation_id=?3)))`, revision, fingerprint, record.OperationID)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return errors.Join(err, ErrTaskExecutionMismatch)
	}
	result, err = tx.ExecContext(ctx, `UPDATE tasks SET result_revision=(SELECT applied_revision FROM service_instances WHERE service_name=tasks.service_name AND node_id=tasks.params_json->>'target_node_id') WHERE task_id=? AND operation_id=? AND status='running'`, record.TaskID, record.OperationID)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return errors.Join(err, ErrTaskExecutionMismatch)
	}
	if pushed {
		if _, err := tx.ExecContext(ctx, `UPDATE task_steps SET status='succeeded',finished_at=?
			WHERE task_id=? AND step_name='persist_repo' AND status='running'`, time.Now().UTC().Format(time.RFC3339), record.TaskID); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM migration_guards WHERE operation_id=?`, record.OperationID); err != nil {
		return err
	}
	return tx.Commit()
}

func (db *DB) ResolveMigrationConfirmation(ctx context.Context, id string, status task.Status, now time.Time, summary string) error {
	step := task.StatusSucceeded
	event := task.Confirmed
	if status == task.StatusCancelled {
		step, event = task.StatusCancelled, task.Finished
	} else if status != task.StatusPending {
		return ErrTaskExecutionConflict
	}
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var awaiting bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM tasks WHERE task_id=? AND status='awaiting_confirmation' AND type='migrate' AND parent_task_id IS NULL)`, id).Scan(&awaiting); err != nil {
		return err
	}
	if !awaiting {
		return ErrTaskExecutionConflict
	}
	if err := applyChange(ctx, tx, id, task.Change{Event: event, At: now, Status: status, ErrorSummary: summary}); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO task_steps(task_id,step_name,status,finished_at)
		VALUES(?,'awaiting_confirmation',?,?) ON CONFLICT(task_id,step_name) DO UPDATE SET status=excluded.status,finished_at=excluded.finished_at`,
		id, step, now.UTC().Format(time.RFC3339)); err != nil {
		return err
	}
	if status == task.StatusCancelled {
		if err := finishRunningSteps(ctx, tx, id, status, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

var ErrMigrationGuarded = errors.New("migration target may have accepted writes; reconcile the target before starting the source")

// Commit the source fence before the agent can invoke Compose on the target.
func (db *DB) BeginMigrationStartup(ctx context.Context, id, execution, node string) error {
	result, err := db.sql.ExecContext(ctx, `INSERT INTO migration_guards(service_name,operation_id,source_node,target_node,project,service_dir)
 SELECT p.service_name,p.operation_id,p.params_json->>'source_node_id',d.node_id,p.params_json->>'stop_project',p.params_json->>'service_dir'
 FROM tasks d JOIN tasks p ON p.task_id=d.parent_task_id JOIN service_instances s ON d.service_name=s.service_name AND d.node_id=s.node_id
 WHERE d.task_id=?1 AND d.execution_id=?2 AND d.node_id=?3 AND d.status='running' AND d.execution_id IN (SELECT execution_id FROM task_executions WHERE state='accepted')
 AND s.mutation_execution_id=d.execution_id AND d.type='deploy' AND p.type='migrate' AND p.status='running' AND p.params_json->>'target_node_id'=d.node_id
 ON CONFLICT(operation_id) DO UPDATE SET operation_id=excluded.operation_id`, id, execution, node)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return errors.Join(err, ErrTaskExecutionMismatch)
	}
	return nil
}

func (db *DB) MigrationGuard(ctx context.Context, service, node string) (string, error) {
	var operation string
	err := db.sql.QueryRowContext(ctx, `SELECT COALESCE((SELECT operation_id FROM migration_guards WHERE service_name=? AND (source_node=? OR ?='')),'')`, service, node, node).Scan(&operation)
	return operation, err
}

func (db *DB) MigrationBlocked(ctx context.Context, service string) (bool, error) {
	var blocked bool
	err := db.sql.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM migration_guards WHERE service_name=?1)
 OR EXISTS(SELECT 1 FROM tasks WHERE service_name=?1 AND status IN ('pending','running','awaiting_confirmation'))`, service).Scan(&blocked)
	return blocked, err
}

func checkMigrationGuard(ctx context.Context, db sqlTaskExecer, r task.Attempt) error {
	var guarded bool
	switch r.Type {
	case task.TypeMigrate, task.TypeMigrateRollback:
		err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM migration_guards WHERE operation_id!=?2
 AND (service_name=?1 OR (source_node IN (?3->>'source_node_id',?3->>'target_node_id') AND project=?3->>'stop_project')))
 OR EXISTS(SELECT 1 FROM tasks WHERE status IN ('pending','running','awaiting_confirmation')
 AND node_id IN (?3->>'source_node_id',?3->>'target_node_id')
 AND ((type IN ('docker_start','docker_restart') AND params_json->>'docker_project'=?3->>'stop_project')
 OR (type IN ('deploy','update','restart','restore') AND params_json->>'stop_project'=?3->>'stop_project')))`, r.ServiceName, r.OperationID, nullableString(r.ParamsJSON)).Scan(&guarded)
		if err != nil {
			return err
		}
	case task.TypeDeploy, task.TypeRestart, task.TypeUpdate, task.TypeRestore:
		if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM migration_guards WHERE (service_name=?1 OR service_dir=?3->>'service_dir' OR project=?3->>'stop_project') AND source_node=?2)
 OR EXISTS(SELECT 1 FROM tasks WHERE type IN ('migrate','migrate_rollback') AND parent_task_id IS NULL AND status IN ('pending','running') AND params_json->>'stop_project'=?3->>'stop_project' AND ?2 IN (params_json->>'source_node_id',params_json->>'target_node_id'))`, r.ServiceName, r.NodeID, nullableString(r.ParamsJSON)).Scan(&guarded); err != nil {
			return err
		}
	}
	if guarded {
		return ErrMigrationGuarded
	}
	return nil
}

func (db *DB) AuthorizeContainerStartup(ctx context.Context, id, execution, node, project string) error {
	result, err := db.sql.ExecContext(ctx, `UPDATE tasks SET params_json=json_set(params_json,'$.docker_project',?1)
 WHERE task_id=?2 AND execution_id=?3 AND node_id=?4 AND status='running' AND execution_id IN (SELECT execution_id FROM task_executions WHERE state='accepted') AND type IN ('docker_start','docker_restart')
 AND NOT EXISTS(SELECT 1 FROM migration_guards WHERE source_node=?4 AND project=?1)
 AND NOT EXISTS(SELECT 1 FROM tasks p WHERE p.parent_task_id IS NULL AND p.type IN ('migrate','migrate_rollback') AND p.status IN ('pending','running') AND p.params_json->>'stop_project'=?1 AND ?4 IN (p.params_json->>'source_node_id',p.params_json->>'target_node_id'))`, project, id, execution, node)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return errors.Join(err, ErrMigrationGuarded)
	}
	return nil
}

const canAcknowledgeMigration = `type='migrate' AND status='failed' AND parent_task_id IS NULL
 AND operation_id IN (SELECT operation_id FROM migration_guards)
 AND NOT EXISTS(SELECT 1 FROM tasks n WHERE n.operation_id=tasks.operation_id AND n.operation_round>tasks.operation_round)
 AND NOT EXISTS(SELECT 1 FROM tasks n WHERE n.status IN ('pending','running','awaiting_confirmation') AND
 (n.service_name=tasks.service_name OR (n.type IN ('docker_start','docker_restart') AND n.node_id=tasks.params_json->>'target_node_id' AND (n.params_json->>'docker_project' IS NULL OR n.params_json->>'docker_project'=tasks.params_json->>'stop_project'))))`

func (db *DB) CanAcknowledgeMigration(ctx context.Context, id string) (bool, error) {
	var ok bool
	err := db.sql.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM tasks WHERE task_id=? AND `+canAcknowledgeMigration+`)`, id).Scan(&ok)
	return ok, err
}

func (db *DB) AcknowledgeMigration(ctx context.Context, id, actor string) error {
	if actor == "" {
		return ErrTaskExecutionMismatch
	}
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	result, err := tx.ExecContext(ctx, `UPDATE tasks SET params_json=json_set(params_json,'$.reconciled_by',?,'$.reconciled_at',?) WHERE task_id=? AND `+canAcknowledgeMigration, actor, time.Now().UTC().Format(time.RFC3339Nano), id)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return errors.Join(err, ErrTaskExecutionConflict)
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM migration_guards WHERE operation_id=(SELECT operation_id FROM tasks WHERE task_id=?)`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// The deploy completion and execution fence are durable even if the controller
// restarted before marking its own Compose step successful.
func (db *DB) VerifiedMigrationTarget(ctx context.Context, operation string) (bool, error) {
	var ok bool
	err := db.sql.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM tasks p JOIN tasks d ON d.parent_task_id=p.task_id
 JOIN service_instances s ON s.service_name=p.service_name AND s.node_id=d.node_id
 WHERE p.operation_id=?1 AND p.operation_round=1 AND p.type='migrate' AND d.type='deploy' AND d.service_name=p.service_name
 AND d.node_id=p.params_json->>'target_node_id' AND d.params_json->>'fingerprint'=p.params_json->>'fingerprint'
 AND d.status='succeeded' AND d.execution_id IN (SELECT execution_id FROM task_executions WHERE state='completed') AND d.execution_id!='' AND s.runtime_status='running'
 AND ((s.mutation_execution_id=d.execution_id AND EXISTS(SELECT 1 FROM migration_guards WHERE operation_id=?1))
 OR (s.application_unknown=0 AND s.applied_fingerprint=p.params_json->>'fingerprint' AND s.applied_revision IN (SELECT result_revision FROM tasks WHERE operation_id=?1))))`, operation).Scan(&ok)
	return ok, err
}

// Tunnel updates replace every route, including other services awaiting a Git retry.
func (db *DB) MigratingTunnelTargets(ctx context.Context) (map[string][]string, error) {
	rows, err := db.sql.QueryContext(ctx, `SELECT DISTINCT g.service_name,p.params_json->>'$.migration.final_nodes'
 FROM migration_guards g JOIN tasks p ON g.operation_id=p.operation_id
 JOIN task_steps st ON st.task_id=p.task_id AND st.step_name='cloudflare_tunnel_sync'
 JOIN service_instances s ON s.service_name=g.service_name AND s.node_id=g.target_node WHERE s.runtime_status='running'`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	targets := map[string][]string{}
	for rows.Next() {
		var name, raw string
		var nodes []string
		if err := rows.Scan(&name, &raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &nodes); err != nil {
			return nil, err
		}
		targets[name] = nodes
	}
	return targets, rows.Err()
}
