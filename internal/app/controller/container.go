package controller

import (
	"context"
	"path/filepath"
	"sync"

	"connectrpc.com/connect/v2"

	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
	"github.com/google/uuid"
)

type dockerCommandServer struct {
	admission   *containerAdmission
	db          *store.DB
	cfg         *config.ControllerConfig
	taskQueue   *taskQueueNotifier
	links       *nodeLinks
	execManager *execTunnelManager
}

type containerAdmission struct {
	mu    sync.Mutex
	tails map[[2]string]chan struct{}
}

func (q *containerAdmission) enter(nodeID, containerID string) func() {
	key := [2]string{nodeID, containerID}
	done := make(chan struct{})
	q.mu.Lock()
	if q.tails == nil {
		q.tails = make(map[[2]string]chan struct{})
	}
	previous := q.tails[key]
	q.tails[key] = done
	q.mu.Unlock()
	if previous != nil {
		<-previous
	}
	return func() {
		q.mu.Lock()
		if q.tails[key] == done {
			delete(q.tails, key)
		}
		close(done)
		q.mu.Unlock()
	}
}

func (server *dockerCommandServer) RunContainerAction(ctx context.Context, req *controllerv1.RunContainerActionRequest) (*controllerv1.OperationActionResponse, error) {
	if req == nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "node_id, container_id, and action are required")
	}

	var taskType task.Type

	switch req.GetAction() {
	case controllerv1.ContainerAction_CONTAINER_ACTION_START:
		taskType = task.TypeDockerStart
	case controllerv1.ContainerAction_CONTAINER_ACTION_STOP:
		taskType = task.TypeDockerStop
	case controllerv1.ContainerAction_CONTAINER_ACTION_RESTART:
		taskType = task.TypeDockerRestart
	default:
		return nil, connect.NewError(connect.CodeInvalidArgument, "action is required")
	}

	record, err := server.createContainerTask(ctx, req.GetNodeId(), req.GetContainerId(), taskType, task.DockerMutation{ID: req.GetContainerId()})
	if err != nil {
		return nil, err
	}
	return taskActionResponse(record), nil
}

func (server *dockerCommandServer) RemoveContainer(ctx context.Context, req *controllerv1.RemoveContainerRequest) (*controllerv1.OperationActionResponse, error) {
	if req == nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "node_id and container_id are required")
	}

	record, err := server.createContainerTask(ctx, req.GetNodeId(), req.GetContainerId(), task.TypeDockerRemoveContainer, task.DockerMutation{
		ID:            req.GetContainerId(),
		Force:         req.GetForce(),
		RemoveVolumes: req.GetRemoveVolumes(),
	})
	if err != nil {
		return nil, err
	}
	return taskActionResponse(record), nil
}

func (server *dockerCommandServer) RemoveNetwork(ctx context.Context, req *controllerv1.RemoveNetworkRequest) (*controllerv1.OperationActionResponse, error) {
	if req == nil || req.GetNodeId() == "" || req.GetNetworkId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "node_id and network_id are required")
	}

	record, err := server.createNodeDockerTask(ctx, req.GetNodeId(), task.TypeDockerRemoveNetwork, task.DockerMutation{
		ID: req.GetNetworkId(),
	})
	if err != nil {
		return nil, err
	}
	return taskActionResponse(record), nil
}

func (server *dockerCommandServer) RemoveVolume(ctx context.Context, req *controllerv1.RemoveVolumeRequest) (*controllerv1.OperationActionResponse, error) {
	if req == nil || req.GetNodeId() == "" || req.GetVolumeName() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "node_id and volume_name are required")
	}

	record, err := server.createNodeDockerTask(ctx, req.GetNodeId(), task.TypeDockerRemoveVolume, task.DockerMutation{
		ID: req.GetVolumeName(),
	})
	if err != nil {
		return nil, err
	}
	return taskActionResponse(record), nil
}

func (server *dockerCommandServer) RemoveImage(ctx context.Context, req *controllerv1.RemoveImageRequest) (*controllerv1.OperationActionResponse, error) {
	if req == nil || req.GetNodeId() == "" || req.GetImageId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "node_id and image_id are required")
	}

	record, err := server.createNodeDockerTask(ctx, req.GetNodeId(), task.TypeDockerRemoveImage, task.DockerMutation{
		ID:    req.GetImageId(),
		Force: req.GetForce(),
	})
	if err != nil {
		return nil, err
	}
	return taskActionResponse(record), nil
}

func (server *dockerCommandServer) createContainerTask(ctx context.Context, nodeID, containerID string, taskType task.Type, params task.DockerMutation) (task.Attempt, error) {
	if nodeID == "" || containerID == "" {
		return task.Attempt{}, connect.NewError(connect.CodeInvalidArgument, "node_id and container_id are required")
	}
	leave := server.admission.enter(nodeID, containerID)
	defer leave()
	return server.createNodeDockerTask(ctx, nodeID, taskType, params)
}

func (server *dockerCommandServer) createNodeDockerTask(ctx context.Context, nodeID string, taskType task.Type, params task.DockerMutation) (task.Attempt, error) {
	if nodeID == "" {
		return task.Attempt{}, connect.NewError(connect.CodeInvalidArgument, "node_id is required")
	}
	if err := validateTaskTargetNode(ctx, server.db, server.cfg, nodeID, taskType); err != nil {
		return task.Attempt{}, err
	}

	triggeredBy, _ := rpcutil.BearerSubject(ctx)
	taskID := uuid.NewString()
	createdTask, err := startOperation(ctx, server.db, task.Operation{OperationID: taskID, Type: taskType, Source: requestTaskSource(ctx), TriggeredBy: triggeredBy}, task.Attempt{
		TaskID:  taskID,
		NodeID:  nodeID,
		Status:  task.StatusPending,
		Plan:    task.Plan{DockerMutation: params},
		LogPath: filepath.Join(server.cfg.LogDir, "tasks", taskID+".log"),
	}, store.TaskAdmissionConstraints{})
	if err != nil {
		return task.Attempt{}, rpcError(connect.CodeInternal, err)
	}
	server.taskQueue.Notify()
	return createdTask, nil
}
