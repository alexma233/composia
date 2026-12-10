package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"time"

	"connectrpc.com/connect/v2"
	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"github.com/google/uuid"
)

func (server *serviceCommandServer) prepareUpdateWithBackups(ctx context.Context, service repo.Service, nodeIDs []string, options serviceTaskCreateOptions, applySelections func(context.Context) (*repoWriteResult, error)) ([]task.Record, error) {
	dataNames, err := resolveUpdateBackupDataNames(service)
	if err != nil {
		return nil, rpcError(connect.CodeFailedPrecondition, err)
	}
	if len(dataNames) == 0 {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "the update requires a backup but no backup data is enabled")
	}
	nodeIDs, err = resolveTargetNodeIDs(service, nodeIDs)
	if err != nil {
		return nil, rpcError(connect.CodeFailedPrecondition, err)
	}
	rustic, err := repo.FindRusticInfraService(server.cfg.RepoDir, server.availableNodeIDs)
	if err != nil {
		return nil, rpcError(connect.CodeFailedPrecondition, err)
	}
	for _, nodeID := range nodeIDs {
		if err := validateRusticServiceTargetNode(rustic, nodeID); err != nil {
			return nil, rpcError(connect.CodeFailedPrecondition, err)
		}
	}
	serviceDir, err := filepath.Rel(server.cfg.RepoDir, service.Directory)
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
	backupParams, err := json.Marshal(serviceTaskParams{ServiceDir: serviceDir, DataNames: dataNames})
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
	options.PrepareUpdate = true
	options.PrepareRepoEdit = applySelections != nil
	updates, err := server.createServiceTasksWithOptions(ctx, service.Name, nodeIDs, task.TypeUpdate, nil, options)
	if err != nil {
		return nil, err
	}
	if server.startUpdatePreparation != nil {
		pending := append([]task.Record(nil), updates...)
		server.startUpdatePreparation(func(ctx context.Context) {
			if _, err := server.runUpdatePreparation(ctx, pending, string(backupParams), applySelections); err != nil {
				log.Printf("persist update preparation result: %v", err)
			}
		})
		return updates, nil
	}
	return server.runUpdatePreparation(ctx, updates, string(backupParams), applySelections)
}

func (server *serviceCommandServer) runUpdatePreparation(ctx context.Context, updates []task.Record, backupParams string, applySelections func(context.Context) (*repoWriteResult, error)) ([]task.Record, error) {
	if err := server.finishUpdatePreparation(ctx, updates, backupParams, applySelections); err != nil {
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
			if enqueueErr := server.db.EnqueueTaskOutboxEvent(finishCtx, update.TaskID, "task_completed", finishedAt); enqueueErr != nil {
				log.Printf("enqueue failed update %q notification: %v", update.TaskID, enqueueErr)
			}
			update.Status, update.FinishedAt, update.ErrorSummary = task.StatusFailed, &finishedAt, err.Error()
			notifyTaskResult(server.taskResults, update.TaskID)
		}
		return updates, persistErr
	}
	return updates, nil
}

func (server *serviceCommandServer) finishUpdatePreparation(ctx context.Context, updates []task.Record, backupParams string, applySelections func(context.Context) (*repoWriteResult, error)) error {
	backups := make([]task.Record, 0, len(updates))
	for _, update := range updates {
		if err := server.setUpdatePreparationStep(ctx, update.TaskID, task.StepBackup, false); err != nil {
			return err
		}
		id := uuid.NewString()
		backup, err := server.db.CreateTask(ctx, task.Record{
			TaskID: id, Type: task.TypeBackup, Source: update.Source, TriggeredBy: update.TriggeredBy,
			ParentTaskID: update.TaskID, ServiceName: update.ServiceName, NodeID: update.NodeID,
			ParamsJSON: backupParams, RepoRevision: update.RepoRevision, LogPath: filepath.Join(server.cfg.LogDir, "tasks", id+".log"),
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
			backupErr = errors.Join(backupErr, err)
			continue
		}
		if err := server.setUpdatePreparationStep(ctx, backup.ParentTaskID, task.StepBackup, true); err != nil {
			return err
		}
	}
	if backupErr != nil {
		return backupErr
	}
	revision := updates[0].RepoRevision
	var resultRevision string
	if applySelections != nil {
		for _, update := range updates {
			if err := server.setUpdatePreparationStep(ctx, update.TaskID, task.StepPersistRepo, false); err != nil {
				return err
			}
		}
		result, err := applySelections(ctx)
		if err != nil {
			return err
		}
		if result != nil {
			resultRevision = result.CommitID
			revision = resultRevision
		} else {
			revision, err = repo.CurrentRevision(server.cfg.RepoDir)
			if err != nil {
				return err
			}
		}
		for _, update := range updates {
			if result != nil {
				if err := appendTaskLogRaw(update.LogPath, fmt.Sprintf("repo update commit=%s sync_status=%s push_error=%q\n", result.CommitID, result.SyncStatus, result.PushError)); err != nil {
					return err
				}
			}
			if err := server.setUpdatePreparationStep(ctx, update.TaskID, task.StepPersistRepo, true); err != nil {
				return err
			}
		}
	}
	if err := server.db.QueuePreparedUpdates(ctx, updates, revision, resultRevision); err != nil {
		return err
	}
	for i := range updates {
		updates[i].Status, updates[i].ExecutionState, updates[i].RepoRevision = task.StatusPending, "", revision
	}
	if err := server.db.ClearServicePendingDeploy(ctx, updates[0].ServiceName); err != nil {
		log.Printf("clear pending deploy for %q failed: %v", updates[0].ServiceName, err)
	}
	notifyTaskQueue(server.taskQueue)
	return nil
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
