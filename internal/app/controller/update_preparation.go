package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"github.com/google/uuid"
)

type updateRepoEdit func(context.Context, []string) (*repoWriteResult, error)

func (server *serviceCommandServer) prepareServiceUpdate(ctx context.Context, service repo.Service, nodeIDs []string, options serviceTaskCreateOptions, override *bool, apply updateRepoEdit) ([]task.Record, *repoWriteResult, error) {
	targets, err := resolveTargetNodeIDs(service, nodeIDs)
	if err != nil {
		return nil, nil, rpcError(connect.CodeFailedPrecondition, err)
	}
	// A controller default may cover services without backups; an explicit request must never silently skip one.
	if override == nil && len(repo.EnabledBackupDataNames(service)) == 0 {
		options.PrepareBackup = false
	}
	var backupData []string
	if options.PrepareBackup {
		backupData, err = resolveUpdateBackupDataNames(service)
		if err != nil {
			return nil, nil, rpcError(connect.CodeFailedPrecondition, err)
		}
	}
	options.PrepareRepoEdit = apply != nil
	updates, err := server.createServiceTasksWithOptions(ctx, service.Name, targets, task.TypeUpdate, nil, options)
	if err != nil || (!options.PrepareBackup && apply == nil) {
		return updates, nil, err
	}
	return server.startPreparedUpdates(ctx, updates, backupData, apply)
}

func (server *serviceCommandServer) startPreparedUpdates(ctx context.Context, updates []task.Record, backupData []string, apply updateRepoEdit) ([]task.Record, *repoWriteResult, error) {
	if len(backupData) > 0 && server.startUpdatePreparation != nil {
		pending := append([]task.Record(nil), updates...)
		server.startUpdatePreparation(func(ctx context.Context) {
			if _, err := server.runUpdatePreparation(ctx, pending, backupData, apply); err != nil {
				log.Printf("persist update preparation result: %v", err)
			}
		})
		return updates, nil, nil
	}
	result, err := server.runUpdatePreparation(ctx, updates, backupData, apply)
	return updates, result, err
}

func (server *serviceCommandServer) runUpdatePreparation(ctx context.Context, updates []task.Record, backupData []string, apply updateRepoEdit) (*repoWriteResult, error) {
	// Only a shared Git edit requires every target's backup to finish first.
	if len(updates) > 1 && apply == nil {
		var group sync.WaitGroup
		errs := make([]error, len(updates))
		for i := range updates {
			group.Go(func() { _, errs[i] = server.runUpdatePreparation(ctx, updates[i:i+1], backupData, nil) })
		}
		group.Wait()
		return nil, errors.Join(errs...)
	}
	result, err := server.finishUpdatePreparation(ctx, updates, backupData, apply)
	if err != nil {
		finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		var persistErr error
		for i := range updates {
			update := &updates[i]
			_ = appendTaskLogRaw(update.LogPath, fmt.Sprintf("update preparation failed: %v\n", err))
			finishedAt := time.Now().UTC()
			if failErr := server.db.CompleteTask(finishCtx, update.TaskID, task.StatusFailed, finishedAt, err.Error()); failErr != nil {
				persistErr = errors.Join(persistErr, failErr)
				continue
			}
			update.Status, update.FinishedAt, update.ErrorSummary = task.StatusFailed, &finishedAt, err.Error()
			notifyTaskResult(server.taskResults, update.TaskID)
		}
		if len(backupData) == 0 && result == nil {
			return nil, errors.Join(err, persistErr)
		}
		return result, persistErr
	}
	return result, nil
}

func (server *serviceCommandServer) runUpdateBackups(ctx context.Context, updates []task.Record, backupData []string) error {
	backups := make([]task.Record, 0, len(updates))
	for _, update := range updates {
		if err := server.setUpdatePreparationStep(ctx, update.TaskID, task.StepBackup, false); err != nil {
			return err
		}
		params, err := taskParams(update.ParamsJSON)
		if err != nil {
			return err
		}
		pinned := serviceTaskParams{DataNames: backupData}
		instance, err := requireCurrentVersion(ctx, server.db, update.ServiceName, update.NodeID, desiredVersion{params.ServiceDir, params.Fingerprint})
		if err != nil {
			return err
		}
		pinned.ServiceDir, pinned.Fingerprint = instance.AppliedServiceDir, instance.AppliedFingerprint
		pinned.AppliedRevision, pinned.AppliedFingerprint = instance.AppliedRevision, instance.AppliedFingerprint
		pinned.RusticRevision, pinned.RusticFingerprint, pinned.RusticDir = params.RusticRevision, params.RusticFingerprint, params.RusticDir
		encoded, err := json.Marshal(pinned)
		if err != nil {
			return err
		}
		id := uuid.NewString()
		backup, err := server.db.CreateTask(ctx, task.Record{
			TaskID: id, Type: task.TypeBackup, Source: update.Source, TriggeredBy: update.TriggeredBy,
			ParentTaskID: update.TaskID, ServiceName: update.ServiceName, NodeID: update.NodeID,
			ParamsJSON: string(encoded), RepoRevision: instance.AppliedRevision, LogPath: filepath.Join(server.cfg.LogDir, "tasks", id+".log"),
		})
		if err != nil {
			return err
		}
		backups = append(backups, backup)
	}
	notifyTaskQueue(server.taskQueue)
	backupCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	var backupErr error
	for _, backup := range backups {
		if err := server.waitTask(backupCtx, backup.TaskID, 10*time.Minute); err != nil {
			backupErr = errors.Join(backupErr, fmt.Errorf("backup on %s: %w", backup.NodeID, err))
			continue
		}
		if err := server.setUpdatePreparationStep(ctx, backup.ParentTaskID, task.StepBackup, true); err != nil {
			return err
		}
	}
	return backupErr
}

func (server *serviceCommandServer) finishUpdatePreparation(ctx context.Context, updates []task.Record, backupData []string, applySelections updateRepoEdit) (*repoWriteResult, error) {
	if len(backupData) > 0 {
		if err := server.runUpdateBackups(ctx, updates, backupData); err != nil {
			return nil, err
		}
	}
	var result *repoWriteResult
	revision := updates[0].RepoRevision
	var resultRevision string
	if applySelections != nil {
		for _, update := range updates {
			if err := server.setUpdatePreparationStep(ctx, update.TaskID, task.StepPersistRepo, false); err != nil {
				return result, err
			}
		}
		owners := make([]string, len(updates))
		for i, update := range updates {
			owners[i] = update.TaskID
		}
		var err error
		result, err = applySelections(ctx, owners)
		if err != nil {
			return result, err
		}
		if result != nil && result.CommitID != "" {
			resultRevision = result.CommitID
			revision = resultRevision
		} else {
			result = nil
		}
		for _, update := range updates {
			if result != nil {
				if err := appendTaskLogRaw(update.LogPath, fmt.Sprintf("repo update commit=%s sync_status=%s push_error=%q\n", result.CommitID, result.SyncStatus, result.PushError)); err != nil {
					return result, err
				}
			}
			if err := server.setUpdatePreparationStep(ctx, update.TaskID, task.StepPersistRepo, true); err != nil {
				return result, err
			}
		}
	}
	if revision != updates[0].RepoRevision {
		for i := range updates {
			params, err := taskParams(updates[i].ParamsJSON)
			if err != nil {
				return result, err
			}
			params.Fingerprint, err = serviceFingerprint(ctx, server.cfg, revision, params.ServiceDir)
			if err != nil {
				return result, err
			}
			encoded, err := json.Marshal(params)
			if err != nil {
				return result, err
			}
			updates[i].ParamsJSON = string(encoded)
		}
	}
	if err := server.db.QueuePreparedUpdates(ctx, updates, revision, resultRevision); err != nil {
		return result, err
	}
	for i := range updates {
		updates[i].Status, updates[i].ExecutionState, updates[i].RepoRevision = task.StatusPending, "", revision
	}
	notifyTaskQueue(server.taskQueue)
	return result, nil
}

func (server *serviceCommandServer) setUpdatePreparationStep(ctx context.Context, id string, name task.StepName, done bool) error {
	now := time.Now().UTC()
	step := task.StepRecord{TaskID: id, StepName: name, Status: task.StatusRunning, StartedAt: &now}
	if done {
		steps, err := server.db.ListTaskSteps(ctx, id)
		if err != nil {
			return err
		}
		step.Status, step.StartedAt, step.FinishedAt = task.StatusSucceeded, findTaskStepStartedAt(steps, name), &now
	}
	return server.db.UpsertTaskStep(ctx, step)
}
