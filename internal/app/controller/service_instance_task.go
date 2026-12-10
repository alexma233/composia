package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"

	"connectrpc.com/connect/v2"
	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
	"github.com/google/uuid"
)

func (executor *controllerTaskExecutor) createMigrationChild(ctx context.Context, parent task.Record, service repo.Service, nodeID string, kind task.Type, params serviceTaskParams) (task.Record, error) {
	if child, err := executor.db.GetTaskChild(ctx, parent.TaskID, kind); !errors.Is(err, store.ErrTaskNotFound) {
		return child, err
	}
	if nodeID == "" {
		return task.Record{}, connect.NewError(connect.CodeInvalidArgument, "node_id is required")
	}
	if params.ServiceDir == "" {
		return task.Record{}, connect.NewError(connect.CodeInvalidArgument, "service_dir is required")
	}
	if err := validateTaskTargetNode(ctx, executor.db, executor.cfg, nodeID, kind); err != nil {
		return task.Record{}, err
	}
	if publishesService(kind) {
		params.PublishService = true
		// The migration updates DNS itself using the intended source or target topology.
		params.SkipDNS = true
		dir, err := caddyReloadDir(executor.cfg, executor.availableNodeIDs, service)
		if err != nil {
			return task.Record{}, err
		}
		params.CaddyReloadDir = dir
	}
	paramsJSON, err := json.Marshal(params)
	if err != nil {
		return task.Record{}, rpcError(connect.CodeInternal, fmt.Errorf("encode task params: %w", err))
	}
	taskSource := parent.Source
	if taskSource == "" {
		taskSource = task.SourceSystem
	}
	taskID := uuid.NewString()
	createdTask, err := executor.db.CreateTaskIfNoActiveServiceInstanceTask(ctx, task.Record{
		TaskID:       taskID,
		Type:         kind,
		Source:       taskSource,
		ServiceName:  parent.ServiceName,
		NodeID:       nodeID,
		Status:       task.StatusPending,
		ParamsJSON:   string(paramsJSON),
		RepoRevision: parent.RepoRevision,
		ParentTaskID: parent.TaskID,
		LogPath:      filepath.Join(executor.cfg.LogDir, "tasks", taskID+".log"),
	})
	if err != nil {
		return task.Record{}, connectTaskAdmissionError(err)
	}
	notifyTaskQueue(executor.taskQueue)
	return createdTask, nil
}
