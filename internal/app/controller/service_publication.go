package controller

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"connectrpc.com/connect/v2"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
)

func caddyReloadDir(cfg *config.ControllerConfig, nodeIDs map[string]struct{}, service repo.Service) (string, error) {
	if !repo.CaddyManaged(service) {
		return "", nil
	}
	catalog, err := repo.CatalogAt(context.Background(), cfg.RepoDir, service.Commit)
	if err != nil {
		return "", rpcError(connect.CodeFailedPrecondition, err)
	}
	caddy, err := catalog.Caddy(nodeIDs)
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
	if record.Status.Terminal() {
		return nil
	}
	params := record.Plan
	service, err := repo.FindHistoricalServiceAtRevision(executor.cfg.RepoDir, record.RepoRevision, params.ServiceDir)
	if err != nil {
		return executor.finishServicePublication(ctx, record, err)
	}

	execution := executor.execution(ctx, record, detail.Steps)
	runStep := func(name task.StepName, run func(context.Context) error) (bool, error) {
		if hasTaskStepStatus(detail.Steps, name, task.StatusSucceeded) {
			return true, nil
		}
		if hasTaskStepStatus(detail.Steps, name, task.StatusRunning) {
			return false, executor.finishServicePublication(ctx, record, fmt.Errorf("publication %s outcome is uncertain; verify the external state", name))
		}
		// A log write must not make a network change look unfinished.
		if err := appendTaskLogRaw(record.LogPath, fmt.Sprintf("step %s started\n", name)); err != nil {
			return false, err
		}
		var stepErr error
		if err := execution.Step(name, func() error {
			stepCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
			defer cancel()
			stepErr = run(stepCtx)
			return stepErr
		}); err != nil {
			if stepErr != nil && ctx.Err() == nil {
				return false, executor.finishServicePublication(ctx, record, fmt.Errorf("step %s: %w", name, stepErr))
			}
			return false, err
		}
		return true, appendTaskLogRaw(record.LogPath, fmt.Sprintf("step %s succeeded\n", name))
	}

	if repo.CaddyManaged(service) && !hasTaskStepStatus(detail.Steps, task.StepCaddyReload, task.StatusSucceeded) {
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

func (executor *controllerTaskExecutor) finishServicePublication(ctx context.Context, record task.Attempt, stepErr error) error {
	line := fmt.Sprintf("%s task finished successfully\n", record.Type)
	if stepErr != nil {
		line = fmt.Sprintf("%s task failed: %v\n", record.Type, stepErr)
	}
	if err := appendTaskLogRaw(record.LogPath, line); err != nil {
		return err
	}
	return executor.finish(ctx, record, stepErr)
}
