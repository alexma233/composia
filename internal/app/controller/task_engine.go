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

	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
	"github.com/google/uuid"
)

type controllerTaskExecutor struct {
	db               *store.DB
	cfg              *config.ControllerConfig
	availableNodeIDs map[string]struct{}
	taskQueue        *taskQueueNotifier
	dnsProviders     dnsProviderFactory
	// Publication and standalone tasks can touch the same network state.
	networkMu sync.Mutex
	repoMu    *sync.Mutex
}

func runControllerTasks(ctx context.Context, executor *controllerTaskExecutor) {
	// Image resolution and Git edits must not stall a migration with its source stopped.
	var workers sync.WaitGroup
	workers.Go(func() { executor.runWorker(ctx, executor.advanceUpdatePreparations) })
	executor.runWorker(ctx, executor.advance)
	workers.Wait()
}

func (executor *controllerTaskExecutor) runWorker(ctx context.Context, advance func(context.Context) error) {
	wake := executor.taskQueue.Subscribe()
	defer executor.taskQueue.Unsubscribe(wake)
	// Notifications are hints. Deadlines and missed wakeups still need a bounded check.
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for ctx.Err() == nil {
		if err := advance(ctx); err != nil && ctx.Err() == nil {
			if logErr := appendTaskLogRaw(filepath.Join(executor.cfg.LogDir, "tasks", "controller.log"), fmt.Sprintf("controller task worker error: %v\n", err)); logErr != nil {
				log.Printf("append controller task worker log: %v", logErr)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-wake:
		case <-tick.C:
		}
	}
}

func (executor *controllerTaskExecutor) advanceUpdatePreparations(ctx context.Context) error {
	active, err := executor.db.PreparingUpdates(ctx)
	if err != nil {
		return err
	}
	var updates [][]task.Attempt
	type round struct {
		operation string
		number    uint32
	}
	positions := make(map[round]int)
	for _, record := range active {
		key := round{record.OperationID, record.Round}
		i, ok := positions[key]
		if !ok {
			i = len(updates)
			positions[key] = i
			updates = append(updates, nil)
		}
		updates[i] = append(updates[i], record)
	}
	var result error
	for _, group := range updates {
		if err := executor.advanceUpdates(ctx, group); err != nil {
			result = errors.Join(result, err)
		}
	}
	return result
}

// Migrations and standalone network changes remain serialized.
func (executor *controllerTaskExecutor) advance(ctx context.Context) error {
	active, err := executor.db.ActiveControllerAttempt(ctx)
	if err == nil {
		if active.Type == task.TypeMigrate || active.Type == task.TypeMigrateRollback {
			return executor.runControllerTask(ctx, active)
		}
		// Network I/O may already have run. Only the final SQLite write is safe to retry.
		steps, err := executor.db.ListTaskSteps(ctx, active.TaskID)
		if err != nil {
			return err
		}
		if hasTaskStepStatus(steps, task.StepName(active.Type), task.StatusSucceeded) {
			return executor.finish(ctx, active, nil)
		}
		return executor.finish(ctx, active, errors.New("network outcome is uncertain; verify the external state"))
	}
	if !errors.Is(err, store.ErrTaskNotFound) {
		return err
	}
	for _, kind := range task.ControllerTypes() {
		record, err := executor.db.ClaimNextPendingTaskOfType(ctx, kind, time.Now().UTC())
		if errors.Is(err, store.ErrNoPendingTask) {
			continue
		}
		if err != nil {
			return err
		}
		logControllerTaskStarted(record)
		return executor.runControllerTask(ctx, record)
	}
	return nil
}

func (executor *controllerTaskExecutor) runControllerTask(ctx context.Context, record task.Attempt) error {
	var err error
	switch record.Type {
	case task.TypeDNSUpdate:
		err = executor.runNetworkTask(ctx, record, task.StepDNSUpdate, executor.updateDNS)
	case task.TypeCloudflareTunnelSync:
		err = executor.runNetworkTask(ctx, record, task.StepCloudflareTunnelSync, executor.syncTunnel)
	case task.TypeMigrate, task.TypeMigrateRollback:
		err = executor.runMigration(ctx, record)
	default:
		err = fmt.Errorf("unsupported controller task %q", record.Type)
	}
	if errors.Is(err, task.ErrWaiting) {
		return nil
	}
	if err != nil {
		_ = appendTaskLogRaw(record.LogPath, fmt.Sprintf("task failed: %v\n", err))
	}
	return errors.Join(err, executor.finish(ctx, record, err))
}

func (executor *controllerTaskExecutor) runNetworkTask(ctx context.Context, record task.Attempt, name task.StepName, work func(context.Context, task.Attempt, serviceTaskParams) error) error {
	run := executor.execution(ctx, record, nil)
	return run.Step(name, func() error {
		if err := appendTaskLogRaw(record.LogPath, fmt.Sprintf("starting controller %s task for service=%s repo_revision=%s\n", record.Type, record.ServiceName, record.RepoRevision)); err != nil {
			return err
		}
		params, err := taskParams(record.ParamsJSON)
		if err != nil {
			return err
		}
		if err := work(ctx, record, params); err != nil {
			return err
		}
		return appendTaskLogRaw(record.LogPath, fmt.Sprintf("%s task finished successfully\n", record.Type))
	})
}

func (executor *controllerTaskExecutor) execution(ctx context.Context, record task.Attempt, steps []task.Step) task.Workflow {
	return task.Workflow{TaskID: record.TaskID, Steps: steps, Save: func(step task.Step, cause error) error {
		if cause != nil {
			// CompleteTask closes unfinished steps atomically. Retryable outbox errors must leave them open.
			logControllerTaskStepFailed(record, step.StepName, cause)
			return nil
		}
		if err := executor.db.UpsertTaskStep(ctx, step); err != nil {
			return err
		}
		if step.Status == task.StatusRunning {
			logControllerTaskStepStarted(record, step.StepName)
		} else if step.StartedAt != nil {
			logControllerTaskStepSucceeded(record, step.StepName, *step.StartedAt, *step.FinishedAt)
		}
		return nil
	}}
}

func (executor *controllerTaskExecutor) finish(ctx context.Context, record task.Attempt, cause error) error {
	status, summary := task.StatusSucceeded, ""
	if cause != nil {
		status, summary = task.StatusFailed, cause.Error()
	}
	at := time.Now().UTC()
	if err := executor.db.CompleteTask(ctx, record.TaskID, status, at, summary); err != nil {
		return err
	}
	executor.taskQueue.Notify()
	if cause != nil {
		logControllerTaskFailed(record, at, cause)
	} else {
		logControllerTaskFinished(record, at)
	}
	return nil
}

func (executor *controllerTaskExecutor) delegate(ctx context.Context, parent task.Attempt, step task.StepName, node string, kind task.Type, revision string, params serviceTaskParams) error {
	encoded, err := json.Marshal(params)
	if err != nil {
		return err
	}
	id := uuid.NewString()
	child := task.Attempt{
		TaskID: id, ParentTaskID: parent.TaskID, ParentStep: step, Type: kind, NodeID: node, ServiceName: parent.ServiceName,
		Source: parent.Source, TriggeredBy: parent.TriggeredBy, RepoRevision: revision,
		ParamsJSON: string(encoded), LogPath: filepath.Join(executor.cfg.LogDir, "tasks", id+".log"),
	}
	_, err = executor.db.DelegateStep(ctx, child)
	if err != nil {
		return err
	}
	logControllerTaskStepStarted(parent, step)
	executor.taskQueue.Notify()
	return task.ErrWaiting
}

func childResult(child task.Attempt, timeout time.Duration) error {
	switch child.Status {
	case task.StatusSucceeded:
		return nil
	case task.StatusFailed, task.StatusCancelled:
		return fmt.Errorf("task %s failed: %s", child.TaskID, child.ErrorSummary)
	case task.StatusPending, task.StatusRunning, task.StatusAwaitingConfirmation:
		if time.Since(child.CreatedAt) >= timeout {
			return fmt.Errorf("timeout waiting for task %s", child.TaskID)
		}
		return task.ErrWaiting
	default:
		return fmt.Errorf("unexpected child status %q", child.Status)
	}
}
