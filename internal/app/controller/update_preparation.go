package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"connectrpc.com/connect/v2"
	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
)

// Only the controller needs this plan. Remove it before offering the update to an agent.
type updatePlan struct {
	BackupData    []string             `json:"backup_data,omitempty"`
	Images        []plannedImageUpdate `json:"images,omitempty"`
	CommitMessage string               `json:"commit_message,omitempty"`
	TargetCount   int                  `json:"target_count,omitempty"`
}

func (server *serviceCommandServer) prepareServiceUpdate(ctx context.Context, service repo.Service, nodeIDs []string, options serviceTaskCreateOptions, backup bool, override *bool) ([]task.Attempt, *repoWriteResult, error) {
	targets, err := resolveTargetNodeIDs(service, nodeIDs)
	if err != nil {
		return nil, nil, rpcError(connect.CodeFailedPrecondition, err)
	}
	plan := options.Preparation
	if plan != nil {
		plan.TargetCount = len(targets)
	}
	// A controller default may cover services without backups; an explicit request must never silently skip one.
	if backup && (override != nil || len(repo.EnabledBackupDataNames(service)) > 0) {
		if plan == nil {
			plan = &updatePlan{}
		}
		plan.BackupData, err = resolveUpdateBackupDataNames(service)
		if err != nil {
			return nil, nil, rpcError(connect.CodeFailedPrecondition, err)
		}
	}
	options.Preparation = plan
	updates, err := server.createServiceTasksWithOptions(ctx, service.Name, targets, task.TypeUpdate, nil, options)
	if err != nil || plan == nil || len(plan.BackupData) > 0 {
		return updates, nil, err
	}
	// Synchronous image edits still return the committed revision to the caller.
	executor := controllerTaskExecutor{db: server.db, cfg: server.cfg, availableNodeIDs: server.availableNodeIDs, taskQueue: server.taskQueue, repoMu: server.repoMu}
	write, err := executor.releaseUpdates(ctx, updates)
	if err != nil {
		failErr := executor.failUpdates(ctx, updates, err)
		if write == nil {
			return nil, nil, errors.Join(err, failErr)
		}
		return updates, write, failErr
	}
	return updates, write, nil
}

func (executor *controllerTaskExecutor) advanceUpdates(ctx context.Context, updates []task.Attempt) error {
	// A single Git edit needs all its backups. Otherwise one busy node must not hold back its peers.
	first, err := taskParams(updates[0].ParamsJSON)
	if err != nil {
		return executor.failUpdates(ctx, updates, err)
	}
	if first.UpdateRepoEdit {
		if first.Preparation == nil || first.Preparation.TargetCount != len(updates) {
			return executor.failUpdates(ctx, updates, errors.New("incomplete shared update plan"))
		}
		return executor.advanceUpdateGroup(ctx, updates)
	}
	var result error
	for i := range updates {
		result = errors.Join(result, executor.advanceUpdateGroup(ctx, updates[i:i+1]))
	}
	return result
}

func (executor *controllerTaskExecutor) advanceUpdateGroup(ctx context.Context, updates []task.Attempt) error {
	var failures error
	waiting := false
	for _, update := range updates {
		err := executor.updateBackup(ctx, update)
		if errors.Is(err, task.ErrWaiting) {
			waiting = true
		} else if err != nil {
			failures = errors.Join(failures, fmt.Errorf("backup on %s: %w", update.NodeID, err))
		}
	}
	if failures == nil && !waiting {
		_, failures = executor.releaseUpdates(ctx, updates)
	}
	if failures != nil {
		return executor.failUpdates(ctx, updates, failures)
	}
	return nil
}

func (executor *controllerTaskExecutor) updateBackup(ctx context.Context, update task.Attempt) error {
	steps, err := executor.db.ListTaskSteps(ctx, update.TaskID)
	if err != nil {
		return err
	}
	run := executor.execution(ctx, update, steps)
	return run.Delegate(task.StepBackup, func() error {
		child, err := executor.db.GetTaskChild(ctx, update.TaskID, task.TypeBackup)
		if err == nil {
			const timeout = 10 * time.Minute
			// The worker may first see a completed backup after its deadline.
			if child.Status == task.StatusSucceeded && child.FinishedAt != nil && child.FinishedAt.Sub(child.CreatedAt) >= timeout {
				return fmt.Errorf("backup %s completed after the update deadline", child.TaskID)
			}
			return childResult(child, timeout)
		}
		if !errors.Is(err, store.ErrTaskNotFound) {
			return err
		}
		params, err := taskParams(update.ParamsJSON)
		if err != nil {
			return err
		}
		if params.Preparation == nil || len(params.Preparation.BackupData) == 0 {
			return errors.New("update has no backup plan")
		}
		instance, err := requireCurrentVersion(ctx, executor.db, update.ServiceName, update.NodeID, desiredVersion{params.ServiceDir, params.Fingerprint})
		if err != nil {
			return err
		}
		pinned := serviceTaskParams{
			DataNames:  params.Preparation.BackupData,
			ServiceDir: instance.AppliedServiceDir, Fingerprint: instance.AppliedFingerprint,
			AppliedRevision: instance.AppliedRevision, AppliedFingerprint: instance.AppliedFingerprint,
			RusticRevision: params.RusticRevision, RusticFingerprint: params.RusticFingerprint, RusticDir: params.RusticDir,
		}
		return executor.delegate(ctx, update, task.StepBackup, update.NodeID, task.TypeBackup, instance.AppliedRevision, pinned)
	})
}

func (executor *controllerTaskExecutor) releaseUpdates(ctx context.Context, updates []task.Attempt) (*repoWriteResult, error) {
	first := updates[0]
	revision := first.RepoRevision
	var resultRevision string
	var result *repoWriteResult
	params := make([]serviceTaskParams, len(updates))
	owners := make([]string, len(updates))
	for i, update := range updates {
		p, err := taskParams(update.ParamsJSON)
		if err != nil {
			return nil, err
		}
		if p.Preparation == nil || p.UpdateRepoEdit != (len(p.Preparation.Images) > 0) || update.RepoRevision != revision {
			return nil, errors.New("inconsistent update plan")
		}
		params[i], owners[i] = p, update.TaskID
	}
	if params[0].UpdateRepoEdit {
		plan := params[0].Preparation
		service, err := repo.FindServiceAtRevision(executor.cfg.RepoDir, revision, params[0].ServiceDir, executor.availableNodeIDs)
		if err != nil {
			return nil, err
		}
		if service.Name != first.ServiceName || plan.TargetCount != len(updates) {
			return nil, errors.New("update targets changed")
		}
		if err := executor.db.BeginUpdateEdit(ctx, updates, time.Now().UTC()); err != nil {
			return nil, err
		}
		write, err := executor.applyPlannedServiceImageUpdates(ctx, service, plan.Images, revision, plan.CommitMessage, params[0].ImageCheckBatchID != "", owners...)
		if err != nil {
			return nil, err
		}
		if write != nil && write.CommitID != "" {
			result = write
			revision, resultRevision = write.CommitID, write.CommitID
			for _, update := range updates {
				if err := appendTaskLogRaw(update.LogPath, fmt.Sprintf("repo update commit=%s sync_status=%s push_error=%q\n", write.CommitID, write.SyncStatus, write.PushError)); err != nil {
					return result, err
				}
			}
		}
	}
	for i, p := range params {
		p.Preparation = nil
		if revision != first.RepoRevision {
			fingerprint, err := serviceFingerprint(ctx, executor.cfg, revision, p.ServiceDir)
			if err != nil {
				return result, err
			}
			p.Fingerprint = fingerprint
		}
		encoded, err := json.Marshal(p)
		if err != nil {
			return result, err
		}
		updates[i].ParamsJSON = string(encoded)
	}
	if err := executor.db.QueuePreparedUpdates(ctx, updates, revision, resultRevision, params[0].UpdateRepoEdit); err != nil {
		return result, err
	}
	for i := range updates {
		updates[i].Status, updates[i].Phase, updates[i].RepoRevision = task.StatusPending, "", revision
	}
	executor.taskQueue.Notify()
	return result, nil
}

func (executor *controllerTaskExecutor) failUpdates(ctx context.Context, updates []task.Attempt, cause error) error {
	finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	at := time.Now().UTC()
	if err := executor.db.FailPreparedUpdates(finishCtx, updates, at, cause.Error()); err != nil {
		return err
	}
	for i, update := range updates {
		_ = appendTaskLogRaw(update.LogPath, fmt.Sprintf("update preparation failed: %v\n", cause))
		logControllerTaskFailed(update, at, cause)
		updates[i].Status, updates[i].ErrorSummary = task.StatusFailed, cause.Error()
	}
	executor.taskQueue.Notify()
	return nil
}
