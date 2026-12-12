package controller

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"connectrpc.com/connect/v2"

	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
	"github.com/google/uuid"
)

type nodeQueryServer struct {
	db          *store.DB
	cfg         *config.ControllerConfig
	taskQueue   *taskQueueNotifier
	taskResults *taskResultNotifier
}

type nodeMaintenanceServer struct {
	db          *store.DB
	cfg         *config.ControllerConfig
	taskQueue   *taskQueueNotifier
	taskResults *taskResultNotifier
}

func (server *nodeQueryServer) ListNodes(ctx context.Context, _ *controllerv1.ListNodesRequest) (*controllerv1.ListNodesResponse, error) {
	snapshotByNodeID, err := buildNodeSnapshotMap(ctx, server.db)
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}

	response := &controllerv1.ListNodesResponse{
		Nodes: make([]*controllerv1.NodeSummary, 0, len(server.cfg.Nodes)),
	}
	for _, node := range server.cfg.Nodes {
		summary := nodeSummary(node, snapshotByNodeID[node.ID])
		summary.Actions = buildNodeActionCapabilities(server.cfg, configuredNodeIDs(server.cfg), snapshotByNodeID, node.ID)
		response.Nodes = append(response.Nodes, summary)
	}

	return response, nil
}

func (server *nodeQueryServer) GetNode(ctx context.Context, req *controllerv1.GetNodeRequest) (*controllerv1.GetNodeResponse, error) {
	if req == nil || req.GetNodeId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "node_id is required")
	}
	snapshotByNodeID, err := buildNodeSnapshotMap(ctx, server.db)
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
	for _, node := range server.cfg.Nodes {
		if node.ID == req.GetNodeId() {
			summary := nodeSummary(node, snapshotByNodeID[node.ID])
			summary.Actions = buildNodeActionCapabilities(server.cfg, configuredNodeIDs(server.cfg), snapshotByNodeID, node.ID)
			return &controllerv1.GetNodeResponse{Node: summary}, nil
		}
	}
	return nil, connect.Errorf(connect.CodeNotFound, "node %q is not configured", req.GetNodeId())
}

func (server *nodeQueryServer) GetNodeDockerStats(ctx context.Context, req *controllerv1.GetNodeDockerStatsRequest) (*controllerv1.GetNodeDockerStatsResponse, error) {
	if req == nil || req.GetNodeId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "node_id is required")
	}

	stats, err := server.db.GetNodeDockerStats(ctx, req.GetNodeId())
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}

	return &controllerv1.GetNodeDockerStatsResponse{
		Stats: &controllerv1.DockerStats{
			ContainersTotal:     stats.ContainersTotal,
			ContainersRunning:   stats.ContainersRunning,
			ContainersStopped:   stats.ContainersStopped,
			ContainersPaused:    stats.ContainersPaused,
			Images:              stats.Images,
			Networks:            stats.Networks,
			Volumes:             stats.Volumes,
			VolumesSizeBytes:    stats.VolumesSizeBytes,
			DisksUsageBytes:     stats.DisksUsageBytes,
			DockerServerVersion: stats.DockerServerVersion,
		},
	}, nil
}

func (server *nodeMaintenanceServer) ReloadNodeCaddy(ctx context.Context, req *controllerv1.ReloadNodeCaddyRequest) (*controllerv1.ReloadNodeCaddyResponse, error) {
	if req == nil || req.GetNodeId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "node_id is required")
	}
	createdTask, err := createNodeCaddyReloadTask(ctx, server.db, server.cfg, configuredNodeIDs(server.cfg), req.GetNodeId(), requestTaskSource(ctx))
	if err != nil {
		return nil, err
	}

	notifyTaskQueue(server.taskQueue)

	return &controllerv1.ReloadNodeCaddyResponse{TaskId: createdTask.TaskID}, nil
}

func (server *nodeMaintenanceServer) SyncNodeCaddyFiles(ctx context.Context, req *controllerv1.SyncNodeCaddyFilesRequest) (*controllerv1.SyncNodeCaddyFilesResponse, error) {
	if req == nil || req.GetNodeId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "node_id is required")
	}
	createdTask, err := createNodeCaddySyncTask(ctx, server.db, server.cfg, configuredNodeIDs(server.cfg), req.GetNodeId(), req.GetServiceName(), req.GetFullRebuild(), requestTaskSource(ctx))
	if err != nil {
		return nil, err
	}
	notifyTaskQueue(server.taskQueue)
	return &controllerv1.SyncNodeCaddyFilesResponse{TaskId: createdTask.TaskID}, nil
}

func (server *nodeMaintenanceServer) PruneNodeDocker(ctx context.Context, req *controllerv1.PruneNodeDockerRequest) (*controllerv1.PruneNodeDockerResponse, error) {
	if req == nil || req.GetNodeId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "node_id is required")
	}

	target, err := validateDockerPruneTarget(req.GetTarget())
	if err != nil {
		return nil, rpcError(connect.CodeInvalidArgument, err)
	}

	snapshot, err := server.db.GetNodeSnapshot(ctx, req.GetNodeId())
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
	if !snapshot.IsOnline {
		return nil, connect.Errorf(connect.CodeFailedPrecondition, "node %q is offline", req.GetNodeId())
	}

	triggeredBy, _ := rpcutil.BearerSubject(ctx)
	taskID := uuid.NewString()
	paramsJSON := fmt.Sprintf(`{"target":%q}`, target)

	createdTask, err := server.db.CreateTask(ctx, task.Record{
		TaskID:      taskID,
		Type:        task.TypePrune,
		Source:      requestTaskSource(ctx),
		TriggeredBy: triggeredBy,
		NodeID:      req.GetNodeId(),
		Status:      task.StatusPending,
		ParamsJSON:  paramsJSON,
		LogPath:     filepath.Join(server.cfg.LogDir, "tasks", taskID+".log"),
	})
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
	if err := os.WriteFile(createdTask.LogPath, []byte(""), 0o600); err != nil {
		return nil, rpcError(connect.CodeInternal, fmt.Errorf("create task log file: %w", err))
	}
	notifyTaskQueue(server.taskQueue)

	return &controllerv1.PruneNodeDockerResponse{
		TaskId: taskID,
	}, nil
}

func (server *nodeMaintenanceServer) PruneNodeRustic(ctx context.Context, req *controllerv1.PruneNodeRusticRequest) (*controllerv1.PruneNodeRusticResponse, error) {
	if req == nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "request is required")
	}
	nodeID := req.GetNodeId()
	var err error
	if nodeID == "" {
		nodeID, err = chooseRusticMainNode(ctx, server.db, server.cfg, configuredNodeIDs(server.cfg), task.TypeRusticPrune)
		if err != nil {
			return nil, rpcError(connect.CodeFailedPrecondition, err)
		}
	}
	createdTask, err := createNodeRusticMaintenanceTask(ctx, server.db, server.cfg, configuredNodeIDs(server.cfg), nodeID, task.TypeRusticPrune, rusticMaintenanceTaskParams{ServiceName: req.GetServiceName(), DataName: req.GetDataName()}, requestTaskSource(ctx), nil)
	if err != nil {
		return nil, err
	}
	notifyTaskQueue(server.taskQueue)
	return &controllerv1.PruneNodeRusticResponse{TaskId: createdTask.TaskID}, nil
}

func (server *nodeMaintenanceServer) InitNodeRustic(ctx context.Context, req *controllerv1.InitNodeRusticRequest) (*controllerv1.InitNodeRusticResponse, error) {
	if req == nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "request is required")
	}
	nodeID := req.GetNodeId()
	var err error
	if nodeID == "" {
		nodeID, err = chooseRusticMainNode(ctx, server.db, server.cfg, configuredNodeIDs(server.cfg), task.TypeRusticInit)
		if err != nil {
			return nil, rpcError(connect.CodeFailedPrecondition, err)
		}
	}
	createdTask, err := createNodeRusticMaintenanceTask(ctx, server.db, server.cfg, configuredNodeIDs(server.cfg), nodeID, task.TypeRusticInit, rusticMaintenanceTaskParams{}, requestTaskSource(ctx), nil)
	if err != nil {
		return nil, err
	}
	notifyTaskQueue(server.taskQueue)
	return &controllerv1.InitNodeRusticResponse{TaskId: createdTask.TaskID}, nil
}

func (server *nodeMaintenanceServer) ForgetNodeRustic(ctx context.Context, req *controllerv1.ForgetNodeRusticRequest) (*controllerv1.ForgetNodeRusticResponse, error) {
	if req == nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "request is required")
	}
	nodeID := req.GetNodeId()
	var err error
	if nodeID == "" {
		nodeID, err = chooseRusticMainNode(ctx, server.db, server.cfg, configuredNodeIDs(server.cfg), task.TypeRusticForget)
		if err != nil {
			return nil, rpcError(connect.CodeFailedPrecondition, err)
		}
	}
	createdTask, err := createNodeRusticMaintenanceTask(ctx, server.db, server.cfg, configuredNodeIDs(server.cfg), nodeID, task.TypeRusticForget, rusticMaintenanceTaskParams{ServiceName: req.GetServiceName(), DataName: req.GetDataName()}, requestTaskSource(ctx), nil)
	if err != nil {
		return nil, err
	}
	notifyTaskQueue(server.taskQueue)
	return &controllerv1.ForgetNodeRusticResponse{TaskId: createdTask.TaskID}, nil
}

func validateDockerPruneTarget(target string) (string, error) {
	if strings.TrimSpace(target) == "" {
		return "", errors.New("target is required")
	}
	switch target {
	case "all", "containers", "networks", "images", "images_all", "volumes", "builder", "system", "system_all", "system_all_volumes":
		return target, nil
	default:
		return "", fmt.Errorf("unknown prune target: %q", target)
	}
}

func nodeSummary(node config.NodeConfig, snapshot store.NodeSnapshot) *controllerv1.NodeSummary {
	displayName := node.DisplayName
	if displayName == "" {
		displayName = node.ID
	}
	return &controllerv1.NodeSummary{
		NodeId:        node.ID,
		DisplayName:   displayName,
		Enabled:       node.Enabled == nil || *node.Enabled,
		IsOnline:      snapshot.IsOnline,
		LastHeartbeat: snapshot.LastHeartbeat,
	}
}
