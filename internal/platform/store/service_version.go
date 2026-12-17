package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"forgejo.alexma.top/alexma233/composia/internal/core/task"
)

var ErrAppliedVersionChanged = errors.New("applied configuration changed; refresh the service and try again")

// BeginServiceInstall must commit before the agent can rename any live directory.
func (db *DB) BeginServiceInstall(ctx context.Context, taskID, executionID, nodeID string) error {
	if executionID == "" {
		return ErrTaskExecutionMismatch
	}
	result, err := db.sql.ExecContext(ctx, `UPDATE service_instances
 SET application_unknown=1, applied_revision='', applied_fingerprint='', applied_service_dir='', applied_rustic=0, consistency_json=NULL, mutation_execution_id=?
 WHERE node_id=? AND service_name=(SELECT service_name FROM tasks WHERE task_id=? AND execution_id=? AND node_id=?
 AND type IN ('deploy','update') AND status='running' AND execution_id IN (SELECT execution_id FROM task_executions WHERE state='accepted')
 AND repo_revision != '' AND params_json->>'fingerprint' != '')`, executionID, nodeID, taskID, executionID, nodeID)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return errors.Join(ErrTaskExecutionMismatch, err)
	}
	return nil
}

func (db *DB) ReportExecutionRuntime(ctx context.Context, attemptID, executionID, service, node, status string, at time.Time) error {
	if attemptID == "" || executionID == "" {
		return ErrTaskExecutionMismatch
	}
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	a, err := scanTaskRecord(tx.QueryRowContext(ctx, selectTaskRecords+"WHERE task_id=?", attemptID))
	if err != nil {
		return err
	}
	if a.NodeID != node || a.ServiceName != service || a.ExecutionID != executionID || a.Status != task.StatusRunning || !a.CanReport() {
		return ErrTaskExecutionMismatch
	}
	// An install reports running before publishing, even when there is no Compose step.
	if status == ServiceRuntimeRunning && a.ParentTaskID == "" && (a.Type == task.TypeDeploy || a.Type == task.TypeUpdate) {
		if err := confirmServiceInstall(ctx, tx, attemptID, executionID); err != nil {
			return err
		}
		// A repeated receipt can find the fence already cleared, but must still prove the same pin.
		var confirmed bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM service_instances
			WHERE service_name=? AND node_id=? AND application_unknown=0 AND mutation_execution_id IS NULL
			AND applied_revision=? AND applied_fingerprint=?->>'fingerprint' AND applied_service_dir=?->>'service_dir')`,
			service, node, a.RepoRevision, a.ParamsJSON, a.ParamsJSON).Scan(&confirmed); err != nil {
			return err
		}
		if !confirmed {
			return ErrTaskExecutionMismatch
		}
	}
	if err := updateServiceRuntime(ctx, tx, service, node, status, at); err != nil {
		return err
	}
	return tx.Commit()
}

// Only the execution that invalidated trust can restore it, before publication starts.
func confirmServiceInstall(ctx context.Context, tx *sql.Tx, taskID, executionID string) error {
	// A candidate observed on the previous configuration cannot drive the next update.
	if _, err := tx.ExecContext(ctx, `DELETE FROM service_image_update_checks WHERE (service_name,node_id) IN (
        SELECT service_name,node_id FROM service_instances WHERE mutation_execution_id=?
    )`, executionID); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE service_instances AS s SET application_unknown=0, applied_revision=t.repo_revision,
 applied_fingerprint=t.params_json->>'fingerprint', applied_service_dir=t.params_json->>'service_dir', applied_rustic=COALESCE(t.params_json->>'rustic_infra',0), mutation_execution_id=NULL
 FROM tasks AS t WHERE t.task_id=? AND t.execution_id=? AND t.type IN ('deploy','update') AND t.params_json->'migration' IS NULL
 AND t.service_name=s.service_name AND t.node_id=s.node_id AND s.mutation_execution_id=t.execution_id`, taskID, executionID)
	return err
}

func (db *DB) AppliedRusticInstance(ctx context.Context, nodeID string) (ServiceInstanceSnapshot, error) {
	var name string
	var count int
	if err := db.sql.QueryRowContext(ctx, `SELECT count(*),COALESCE(min(service_name),'') FROM service_instances WHERE node_id=? AND is_declared=1 AND applied_rustic=1 AND application_unknown=0`, nodeID).Scan(&count, &name); err != nil {
		return ServiceInstanceSnapshot{}, err
	}
	if count != 1 {
		return ServiceInstanceSnapshot{}, errors.New("exactly one trusted applied rustic infra service is required on the target node")
	}
	return db.GetServiceInstanceSnapshot(ctx, name, nodeID)
}

// Recheck the snapshot under the admission lock in case another execution just completed.
func checkAppliedVersion(ctx context.Context, db sqlTaskExecer, record task.Attempt) error {
	if record.Type == task.TypeUpdate && record.DedupeKey != "" {
		var current bool
		if err := db.QueryRowContext(ctx, `SELECT COALESCE((SELECT params_json->>'image_check_batch_id'
			FROM tasks WHERE service_name=? AND node_id=? AND type='image_check' ORDER BY rowid DESC LIMIT 1)
			= ?->>'image_check_batch_id', 0)`, record.ServiceName, record.NodeID, record.ParamsJSON).Scan(&current); err != nil {
			return err
		}
		if !current {
			return ErrRetrySuperseded
		}
	}
	var changed bool
	err := db.QueryRowContext(ctx, `SELECT (COALESCE(?1->>'applied_revision','') != '' OR ?4='restore') AND NOT EXISTS (
     SELECT 1 FROM service_instances WHERE service_name=?2 AND node_id=COALESCE(?3,?1->>'source_node_id')
       AND application_unknown=0 AND applied_revision=COALESCE(?1->>'applied_revision','')
       AND applied_fingerprint=COALESCE(?1->>'applied_fingerprint','')
 )`, record.ParamsJSON, record.ServiceName, nullableString(record.NodeID), record.Type).Scan(&changed)
	if err != nil {
		return err
	}
	if changed {
		return ErrAppliedVersionChanged
	}
	return nil
}
