package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"forgejo.alexma.top/alexma233/composia/internal/core/backup"
	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
)

func (db *DB) WaitingRestore(ctx context.Context, service, node string) (bool, error) {
	var waiting bool
	err := db.sql.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM tasks WHERE service_name=? AND (?='' OR node_id=?) AND type='restore' AND status='awaiting_confirmation')`, service, node, node).Scan(&waiting)
	return waiting, err
}

func (db *DB) WaitingRestorePhase(ctx context.Context, service, node string) (string, error) {
	var phase string
	err := db.sql.QueryRowContext(ctx, `SELECT COALESCE((SELECT params_json->>'$.restore.progress.phase' FROM tasks WHERE service_name=? AND node_id=? AND type='restore' AND status='awaiting_confirmation'),'')`, service, node).Scan(&phase)
	return phase, err
}

// A checkpoint and any invalidation it authorizes must survive a crash together.
func (db *DB) RecordRestoreProgress(ctx context.Context, taskID, executionID, node string, next backup.RestoreProgress) error {
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var raw string
	err = tx.QueryRowContext(ctx, `SELECT params_json FROM tasks WHERE task_id=? AND execution_id=? AND node_id=? AND type='restore' AND status='running' AND execution_id IN (SELECT execution_id FROM task_executions WHERE state='accepted')`, taskID, executionID, node).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) || executionID == "" {
		return ErrTaskExecutionMismatch
	}
	if err != nil {
		return err
	}
	var params struct {
		Restore *backup.RestorePlan `json:"restore"`
		Items   []struct {
			Artifact string `json:"artifact_ref"`
		} `json:"restore_items"`
	}
	if err := json.Unmarshal([]byte(raw), &params); err != nil {
		return err
	}
	plan := params.Restore
	if plan == nil || plan.Action == backup.ActionImport || next.Sequence == 0 {
		return ErrTaskExecutionMismatch
	}
	prev := plan.Progress
	if prev.Sequence == next.Sequence && prev.Phase == next.Phase && prev.WasRunning == next.WasRunning && slices.Equal(prev.ExistingVolumes, next.ExistingVolumes) && maps.Equal(prev.Targets, next.Targets) && maps.Equal(prev.RollbackRefs, next.RollbackRefs) {
		return nil
	}
	if next.Sequence != prev.Sequence+1 || !validRestoreTransition(plan.Action, prev.Phase, next.Phase) {
		return ErrTaskExecutionConflict
	}
	if prev.Sequence > 0 && (next.WasRunning != prev.WasRunning || !slices.Equal(prev.ExistingVolumes, next.ExistingVolumes)) {
		return ErrTaskExecutionConflict
	}
	for key, ref := range prev.RollbackRefs {
		if next.RollbackRefs[key] != ref {
			return ErrTaskExecutionConflict
		}
	}
	for key, ref := range next.RollbackRefs {
		if !slices.Contains(next.ExistingVolumes, key) || strings.TrimSpace(ref) == "" {
			return ErrTaskExecutionConflict
		}
		for _, item := range params.Items {
			if item.Artifact == ref {
				return errors.New("source snapshot cannot be a rollback snapshot")
			}
		}
	}
	for _, key := range next.ExistingVolumes {
		kind, _, err := repo.ClassifyDataInclude(key)
		if err != nil || kind != repo.DataIncludeKindDockerVolume || !slices.Contains(plan.Includes, key) {
			return ErrTaskExecutionConflict
		}
		if next.Phase != backup.PhaseStaging && next.RollbackRefs[key] == "" {
			return fmt.Errorf("missing protected rollback snapshot for volume %q", key)
		}
	}
	if len(next.Targets) != len(plan.Includes) {
		return errors.New("restore checkpoint must describe all targets")
	}
	for _, key := range plan.Includes {
		if next.Targets[key] == "" {
			return fmt.Errorf("restore checkpoint missing %q", key)
		}
	}
	if next.Phase == backup.PhaseSwitched || next.Phase == backup.PhaseRecovered || (next.Phase == backup.PhaseCutover && prev.Phase == backup.PhaseStaging) {
		required := next.Phase
		if required == backup.PhaseCutover {
			required = "staged"
		}
		for _, state := range next.Targets {
			if state != required {
				return fmt.Errorf("all restore targets must be %s", required)
			}
		}
	}
	encoded, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE tasks SET params_json=json_set(params_json,'$.restore.progress',json(?)) WHERE task_id=?`, string(encoded), taskID); err != nil {
		return err
	}
	startMutation := next.Phase != prev.Phase && (next.Phase == backup.PhaseCutover || next.Phase == backup.PhaseRollingBack)
	if startMutation && plan.Mode == backup.ModeBackupConfig {
		if _, err = tx.ExecContext(ctx, `UPDATE tasks SET params_json=json_set(params_json,'$.restore_mutation_id',execution_id) WHERE task_id=?`, taskID); err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, `UPDATE service_instances AS s SET application_unknown=1,applied_revision='',applied_fingerprint='',applied_service_dir='',applied_rustic=0,consistency_json=NULL,mutation_execution_id=?
        FROM tasks t WHERE t.task_id=? AND s.service_name=t.service_name AND s.node_id=t.node_id`, executionID, taskID)
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil || n != 1 {
			return errors.Join(ErrTaskExecutionMismatch, err)
		}
	}
	return tx.Commit()
}

func validRestoreTransition(action, from, to string) bool {
	if from == to && to != "" {
		return true
	}
	switch action {
	case backup.ActionApply, backup.ActionMigration:
		return from == "" && to == backup.PhaseStaging ||
			from == backup.PhaseStaging && to == backup.PhaseCutover ||
			from == backup.PhaseCutover && (to == backup.PhaseSwitched || to == backup.PhaseRecovered)
	case backup.ActionConfirm:
		return from == backup.PhaseSwitched && to == backup.PhaseCleaning
	case backup.ActionRollback:
		return (from == backup.PhaseSwitched || from == backup.PhaseCutover) && to == backup.PhaseRollingBack ||
			from == backup.PhaseRollingBack && to == backup.PhaseRecovered ||
			from == backup.PhaseRecovered && to == backup.PhaseCleaning
	}
	return false
}

// Reuse the task and journal but never the execution ID. A concurrent Backup or Stop must finish first.
func (db *DB) ResolveRestore(ctx context.Context, record task.Attempt, action, actor string) error {
	if action != backup.ActionRollback && action != backup.ActionConfirm {
		return ErrTaskExecutionConflict
	}
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	result, err := tx.ExecContext(ctx, `UPDATE tasks SET log_confirmed_seq=0,
        params_json=json_set(params_json,'$.restore.action',?1,'$.restore_actor',?2),error_summary=NULL
        WHERE task_id=?3 AND execution_id=?4 AND type='restore' AND parent_task_id IS NULL AND status='awaiting_confirmation'
        AND (params_json->>'$.restore.progress.phase'='switched'
        OR (?1='rollback' AND params_json->>'$.restore.progress.phase' IN ('cutover','rolling_back','recovered'))
        OR (params_json->>'$.restore.progress.phase'='cleaning' AND params_json->>'$.restore.action'=?1))
        AND NOT EXISTS(SELECT 1 FROM tasks busy WHERE busy.service_name=tasks.service_name AND busy.node_id=tasks.node_id AND busy.status IN ('pending','running'))`, action, actor, record.TaskID, record.ExecutionID)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return errors.Join(ErrTaskExecutionConflict, err)
	}
	if err := applyChange(ctx, tx, record.TaskID, task.Change{Event: task.Confirmed, At: time.Now().UTC()}); err != nil {
		return err
	}
	return tx.Commit()
}

func finishRestore(ctx context.Context, tx *sql.Tx, id string, plan backup.RestorePlan, status task.Status, now time.Time) (task.Status, error) {
	phase := plan.Progress.Phase
	success := status == task.StatusSucceeded
	waiting := false
	previous := false
	switch plan.Action {
	case backup.ActionMigration:
		if success && phase != backup.PhaseSwitched {
			return "", ErrTaskExecutionConflict
		}
		return status, nil
	case backup.ActionApply:
		if success && phase != backup.PhaseSwitched {
			return "", ErrTaskExecutionConflict
		}
		waiting = phase == backup.PhaseCutover || phase == backup.PhaseSwitched
		previous = phase == backup.PhaseRecovered
	case backup.ActionConfirm, backup.ActionRollback:
		if success && phase != backup.PhaseCleaning {
			return "", ErrTaskExecutionConflict
		}
		waiting = !success
		previous = success && plan.Action == backup.ActionRollback
	default:
		return status, nil
	}
	if plan.Mode == backup.ModeBackupConfig && (success || previous) {
		var alreadyApplied bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM service_instances s JOIN tasks t ON s.service_name=t.service_name AND s.node_id=t.node_id
        WHERE t.task_id=? AND s.application_unknown=0 AND s.applied_revision=t.repo_revision AND s.applied_fingerprint=t.params_json->>'fingerprint')`, id).Scan(&alreadyApplied); err != nil {
			return "", err
		}
		if !alreadyApplied || previous {
			// An unresolved restore owns the instance across executions, including manual verification.
			if _, err := tx.ExecContext(ctx, `DELETE FROM service_image_update_checks WHERE (service_name,node_id) IN (SELECT service_name,node_id FROM tasks WHERE task_id=?)`, id); err != nil {
				return "", err
			}
			result, err := tx.ExecContext(ctx, `UPDATE service_instances AS s SET application_unknown=0,mutation_execution_id=NULL,consistency_json=NULL,
            applied_revision=CASE WHEN ?1 THEN ?2 ELSE t.repo_revision END,
            applied_fingerprint=CASE WHEN ?1 THEN ?3 ELSE t.params_json->>'fingerprint' END,
            applied_service_dir=CASE WHEN ?1 AND ?2='' THEN '' ELSE t.params_json->>'service_dir' END
            FROM tasks t WHERE t.task_id=?4 AND s.service_name=t.service_name AND s.node_id=t.node_id AND s.mutation_execution_id=t.params_json->>'restore_mutation_id'`, previous, plan.PreviousRevision, plan.PreviousFingerprint, id)
			if err != nil {
				return "", err
			}
			if n, err := result.RowsAffected(); err != nil || n != 1 {
				return "", errors.Join(ErrTaskExecutionMismatch, err)
			}
		}
	}
	if waiting {
		if _, err := tx.ExecContext(ctx, `INSERT INTO task_steps(task_id,step_name,status,started_at) VALUES (?,'awaiting_confirmation','awaiting_confirmation',?) ON CONFLICT(task_id,step_name) DO NOTHING`, id, now.UTC().Format(time.RFC3339)); err != nil {
			return "", err
		}
		return task.StatusAwaitingConfirmation, nil
	}
	if _, err := tx.ExecContext(ctx, `UPDATE task_steps SET status=?,finished_at=? WHERE task_id=? AND step_name='awaiting_confirmation'`, status, now.UTC().Format(time.RFC3339), id); err != nil {
		return "", err
	}
	return status, nil
}
