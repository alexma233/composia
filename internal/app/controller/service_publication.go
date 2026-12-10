package controller

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"time"

	"connectrpc.com/connect/v2"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
)

func publishesService(kind task.Type) bool {
	return kind == task.TypeDeploy || kind == task.TypeUpdate || kind == task.TypeStop
}

func caddyReloadDir(cfg *config.ControllerConfig, nodeIDs map[string]struct{}, service repo.Service) (string, error) {
	if !repo.CaddyManaged(service) {
		return "", nil
	}
	caddy, err := repo.FindCaddyInfraService(cfg.RepoDir, nodeIDs)
	if err != nil {
		return "", rpcError(connect.CodeFailedPrecondition, err)
	}
	dir, err := filepath.Rel(cfg.RepoDir, caddy.Directory)
	if err != nil {
		return "", rpcError(connect.CodeInternal, err)
	}
	return dir, nil
}

func (executor *controllerTaskExecutor) publishService(ctx context.Context, detail store.TaskDetail) error {
	record := detail.Record
	if isTerminalTaskStatus(record.Status) {
		return executor.db.EnqueueTaskOutboxEvent(ctx, record.TaskID, "task_completed", *record.FinishedAt)
	}
	params, err := taskParams(record.ParamsJSON)
	if err != nil {
		return executor.finishServicePublication(ctx, record, err)
	}
	service, err := repo.FindServiceAtRevision(executor.cfg.RepoDir, record.RepoRevision, params.ServiceDir, executor.availableNodeIDs)
	if err != nil {
		return executor.finishServicePublication(ctx, record, err)
	}

	stepSucceeded := func(name task.StepName) bool {
		return slices.ContainsFunc(detail.Steps, func(step task.StepRecord) bool {
			return step.StepName == name && step.Status == task.StatusSucceeded
		})
	}
	runStep := func(name task.StepName, run func(context.Context) error) (bool, error) {
		if stepSucceeded(name) {
			return true, nil
		}
		var stepErr error
		if err := executor.runControllerStep(ctx, record, name, func() error {
			if err := appendTaskLogRaw(record.LogPath, fmt.Sprintf("step %s started\n", name)); err != nil {
				return err
			}
			stepCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
			defer cancel()
			stepErr = run(stepCtx)
			if stepErr != nil {
				return stepErr
			}
			return appendTaskLogRaw(record.LogPath, fmt.Sprintf("step %s succeeded\n", name))
		}); err != nil {
			if stepErr != nil && ctx.Err() == nil {
				return false, executor.finishServicePublication(ctx, record, fmt.Errorf("step %s: %w", name, stepErr))
			}
			return false, err
		}
		return true, nil
	}

	if repo.CaddyManaged(service) && !stepSucceeded(task.StepCaddyReload) {
		_, err := runStep(task.StepCaddyReload, func(context.Context) error {
			return errors.New("reload was not completed by the agent; check the step report or upgrade the agent")
		})
		return err
	}
	if record.Type == task.TypeDeploy && !params.SkipDNS && service.Meta.Network != nil && service.Meta.Network.DNS != nil && len(service.Meta.Network.DNS.Entries()) > 0 {
		ok, err := runStep(task.StepDNSUpdate, func(ctx context.Context) error {
			return executor.syncServiceDNSForService(ctx, service, record.LogPath)
		})
		if !ok || err != nil {
			return err
		}
	}
	if repo.CloudflareTunnelManaged(service) {
		excludedDir := ""
		if record.Type == task.TypeStop {
			excludedDir = params.ServiceDir
		}
		ok, err := runStep(task.StepCloudflareTunnelSync, func(ctx context.Context) error {
			return executor.syncTaskCloudflareTunnels(ctx, record, excludedDir, params.TunnelTargetNodes)
		})
		if !ok || err != nil {
			return err
		}
	}
	return executor.finishServicePublication(ctx, record, nil)
}

func (executor *controllerTaskExecutor) finishServicePublication(ctx context.Context, record task.Record, stepErr error) error {
	status, summary := task.StatusSucceeded, ""
	line := fmt.Sprintf("%s task finished successfully\n", record.Type)
	if stepErr != nil {
		status, summary = task.StatusFailed, stepErr.Error()
		line = fmt.Sprintf("%s task failed: %v\n", record.Type, stepErr)
	}
	if err := appendTaskLogRaw(record.LogPath, line); err != nil {
		return err
	}
	finishedAt := time.Now().UTC()
	if err := executor.db.CompleteTask(ctx, record.TaskID, status, finishedAt, summary); err != nil {
		return err
	}
	notifyTaskResult(executor.taskResults, record.TaskID)
	return executor.db.EnqueueTaskOutboxEvent(ctx, record.TaskID, "task_completed", finishedAt)
}
