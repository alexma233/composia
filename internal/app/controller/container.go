package controller

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"connectrpc.com/connect/v2"

	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1/controllerv1connect"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
	"github.com/google/uuid"
)

type dockerCommandServer struct {
	db            *store.DB
	cfg           *config.ControllerConfig
	taskQueue     *taskQueueNotifier
	taskResults   *taskResultNotifier
	dockerQueries *dockerQueryBroker
	execManager   *execTunnelManager
	logManager    *containerLogTunnelManager
}

func (server *dockerCommandServer) RunContainerAction(ctx context.Context, req *controllerv1.RunContainerActionRequest) (*controllerv1.TaskActionResponse, error) {
	if req == nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "node_id, container_id, and action are required")
	}

	var taskType task.Type
	var action string
	switch req.GetAction() {
	case controllerv1.ContainerAction_CONTAINER_ACTION_START:
		taskType = task.TypeDockerStart
		action = dockerActionStart
	case controllerv1.ContainerAction_CONTAINER_ACTION_STOP:
		taskType = task.TypeDockerStop
		action = dockerActionStop
	case controllerv1.ContainerAction_CONTAINER_ACTION_RESTART:
		taskType = task.TypeDockerRestart
		action = dockerActionRestart
	default:
		return nil, connect.NewError(connect.CodeInvalidArgument, "action is required")
	}

	record, err := server.createContainerTask(ctx, req.GetNodeId(), req.GetContainerId(), taskType, map[string]any{dockerParamAction: action, dockerParamResource: dockerResourceContainer, dockerParamID: req.GetContainerId()})
	if err != nil {
		return nil, err
	}
	return taskActionResponse(record), nil
}

func (server *dockerCommandServer) RemoveContainer(ctx context.Context, req *controllerv1.RemoveContainerRequest) (*controllerv1.TaskActionResponse, error) {
	if req == nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "node_id and container_id are required")
	}

	record, err := server.createContainerTask(ctx, req.GetNodeId(), req.GetContainerId(), task.TypeDockerRemoveContainer, map[string]any{
		dockerParamAction:   dockerActionRemove,
		dockerParamResource: dockerResourceContainer,
		dockerParamID:       req.GetContainerId(),
		"force":             req.GetForce(),
		"remove_volumes":    req.GetRemoveVolumes(),
	})
	if err != nil {
		return nil, err
	}
	return taskActionResponse(record), nil
}

func (server *dockerCommandServer) RemoveNetwork(ctx context.Context, req *controllerv1.RemoveNetworkRequest) (*controllerv1.TaskActionResponse, error) {
	if req == nil || req.GetNodeId() == "" || req.GetNetworkId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "node_id and network_id are required")
	}

	record, err := server.createNodeDockerTask(ctx, req.GetNodeId(), task.TypeDockerRemoveNetwork, map[string]any{
		dockerParamAction:   dockerActionRemove,
		dockerParamResource: dockerResourceNetwork,
		dockerParamID:       req.GetNetworkId(),
	})
	if err != nil {
		return nil, err
	}
	return taskActionResponse(record), nil
}

func (server *dockerCommandServer) RemoveVolume(ctx context.Context, req *controllerv1.RemoveVolumeRequest) (*controllerv1.TaskActionResponse, error) {
	if req == nil || req.GetNodeId() == "" || req.GetVolumeName() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "node_id and volume_name are required")
	}

	record, err := server.createNodeDockerTask(ctx, req.GetNodeId(), task.TypeDockerRemoveVolume, map[string]any{
		dockerParamAction:   dockerActionRemove,
		dockerParamResource: dockerResourceVolume,
		dockerParamID:       req.GetVolumeName(),
	})
	if err != nil {
		return nil, err
	}
	return taskActionResponse(record), nil
}

func (server *dockerCommandServer) RemoveImage(ctx context.Context, req *controllerv1.RemoveImageRequest) (*controllerv1.TaskActionResponse, error) {
	if req == nil || req.GetNodeId() == "" || req.GetImageId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "node_id and image_id are required")
	}

	record, err := server.createNodeDockerTask(ctx, req.GetNodeId(), task.TypeDockerRemoveImage, map[string]any{
		dockerParamAction:   dockerActionRemove,
		dockerParamResource: dockerResourceImage,
		dockerParamID:       req.GetImageId(),
		"force":             req.GetForce(),
	})
	if err != nil {
		return nil, err
	}
	return taskActionResponse(record), nil
}

func (server *dockerCommandServer) GetContainerLogs(ctx context.Context, req *controllerv1.GetContainerLogsRequest, stream controllerv1connect.DockerCommandServiceGetContainerLogsServerStream) error {
	if req == nil || req.GetNodeId() == "" || req.GetContainerId() == "" {
		return connect.NewError(connect.CodeInvalidArgument, "node_id and container_id are required")
	}
	if err := validateNodeForDockerQuery(ctx, server.db, server.cfg, req.GetNodeId()); err != nil {
		return err
	}
	session, err := server.openContainerLogSession(req.GetNodeId(), req.GetContainerId(), req.GetTail(), req.GetTimestamps())
	if err != nil {
		return err
	}
	defer server.logManager.closeSession(session.id)

	for {
		select {
		case <-ctx.Done():
			return nil
		case message, ok := <-session.incoming:
			if !ok {
				return nil
			}
			switch message.GetKind() {
			case containerLogKindChunk:
				if message.GetContent() == "" {
					continue
				}
				if err := stream.Send(&controllerv1.GetContainerLogsResponse{Content: message.GetContent()}); err != nil {
					return err
				}
			case containerLogKindError:
				return containerLogStreamError(message)
			case containerLogKindClosed:
				return nil
			}
		}
	}
}

func (server *dockerCommandServer) createContainerTask(ctx context.Context, nodeID, containerID string, taskType task.Type, params map[string]any) (task.Record, error) {
	if nodeID == "" || containerID == "" {
		return task.Record{}, connect.NewError(connect.CodeInvalidArgument, "node_id and container_id are required")
	}
	if err := validateTaskTargetNode(ctx, server.db, server.cfg, nodeID, taskType); err != nil {
		return task.Record{}, err
	}
	paramsJSON, err := json.Marshal(params)
	if err != nil {
		return task.Record{}, rpcError(connect.CodeInternal, fmt.Errorf("marshal params: %w", err))
	}
	triggeredBy, _ := rpcutil.BearerSubject(ctx)
	taskID := uuid.NewString()
	createdTask, err := server.db.CreateTask(ctx, task.Record{
		TaskID:      taskID,
		Type:        taskType,
		Source:      requestTaskSource(ctx),
		TriggeredBy: triggeredBy,
		NodeID:      nodeID,
		Status:      task.StatusPending,
		ParamsJSON:  string(paramsJSON),
		LogPath:     filepath.Join(server.cfg.LogDir, "tasks", taskID+".log"),
	})
	if err != nil {
		return task.Record{}, rpcError(connect.CodeInternal, err)
	}
	if err := os.WriteFile(createdTask.LogPath, []byte(""), 0o600); err != nil {
		return task.Record{}, rpcError(connect.CodeInternal, fmt.Errorf("create task log file: %w", err))
	}
	notifyTaskQueue(server.taskQueue)
	return createdTask, nil
}

func (server *dockerCommandServer) createNodeDockerTask(ctx context.Context, nodeID string, taskType task.Type, params map[string]any) (task.Record, error) {
	if nodeID == "" {
		return task.Record{}, connect.NewError(connect.CodeInvalidArgument, "node_id is required")
	}
	if err := validateTaskTargetNode(ctx, server.db, server.cfg, nodeID, taskType); err != nil {
		return task.Record{}, err
	}
	paramsJSON, err := json.Marshal(params)
	if err != nil {
		return task.Record{}, rpcError(connect.CodeInternal, fmt.Errorf("marshal params: %w", err))
	}
	triggeredBy, _ := rpcutil.BearerSubject(ctx)
	taskID := uuid.NewString()
	createdTask, err := server.db.CreateTask(ctx, task.Record{
		TaskID:      taskID,
		Type:        taskType,
		Source:      requestTaskSource(ctx),
		TriggeredBy: triggeredBy,
		NodeID:      nodeID,
		Status:      task.StatusPending,
		ParamsJSON:  string(paramsJSON),
		LogPath:     filepath.Join(server.cfg.LogDir, "tasks", taskID+".log"),
	})
	if err != nil {
		return task.Record{}, rpcError(connect.CodeInternal, err)
	}
	if err := os.WriteFile(createdTask.LogPath, []byte(""), 0o600); err != nil {
		return task.Record{}, rpcError(connect.CodeInternal, fmt.Errorf("create task log file: %w", err))
	}
	notifyTaskQueue(server.taskQueue)
	return createdTask, nil
}
