package controller

import (
	"context"
	"errors"
	"time"

	"connectrpc.com/connect/v2"
	agentv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1"
	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type dockerQueryServer struct {
	db    *store.DB
	cfg   *config.ControllerConfig
	links *nodeLinks
}

func validateNodeForDockerQuery(ctx context.Context, db *store.DB, cfg *config.ControllerConfig, nodeID string) error {
	if nodeID == "" {
		return connect.NewError(connect.CodeInvalidArgument, "node_id is required")
	}
	return validateTaskTargetNode(ctx, db, cfg, nodeID, task.TypeDockerStart)
}

func nodeResultError(failure *agentv1.NodeError) error {
	if failure == nil {
		return nil
	}
	code := failure.GetCode()
	if _, ok := agentv1.NodeError_Code_name[int32(code)]; !ok || code == 0 {
		code = agentv1.NodeError_CODE_INTERNAL
	}
	return connect.NewError(connect.Code(code), failure.GetMessage())
}

func dockerQueryTimeout(request *agentv1.NodeRequest) (timeout, replyGrace time.Duration) {
	if request.GetListVolumes().GetIncludeSizes() {
		return 300 * time.Second, 5 * time.Second
	}
	if exec := request.GetRunExec(); exec != nil {
		// Exec reports timeout and exit status itself, including the final inspect.
		seconds := exec.GetTimeoutSeconds()
		if seconds == 0 {
			seconds = 30
		}
		return max(30*time.Second, time.Duration(seconds)*time.Second+5*time.Second), 0
	}
	return 30 * time.Second, 0
}

func callDocker[T any](ctx context.Context, server *dockerQueryServer, nodeID string, request *agentv1.NodeRequest, response func(*agentv1.NodeResult) *T) (*T, error) {
	if err := validateNodeForDockerQuery(ctx, server.db, server.cfg, nodeID); err != nil {
		return nil, err
	}
	if server.links == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "node link is not configured")
	}
	timeout, grace := dockerQueryTimeout(request)
	deadline := time.Now().Add(timeout)
	if caller, ok := ctx.Deadline(); ok && caller.Before(deadline) {
		deadline = caller
	}
	request.Deadline = timestamppb.New(deadline)
	ctx, cancel := context.WithDeadline(ctx, deadline.Add(grace))
	defer cancel()
	call, err := server.links.node(nodeID).start(request)
	if err != nil {
		return nil, err
	}
	defer call.close()
	select {
	case <-ctx.Done():
		if errors.Is(ctx.Err(), context.Canceled) {
			return nil, rpcError(connect.CodeCanceled, ctx.Err())
		}
		return nil, rpcError(connect.CodeDeadlineExceeded, ctx.Err())
	case <-call.done:
		return nil, connect.NewError(connect.CodeUnavailable, "node link disconnected")
	case result := <-call.incoming:
		if err := nodeResultError(result.GetError()); err != nil {
			return nil, err
		}
		value := response(result)
		if value == nil {
			return nil, connect.NewError(connect.CodeInternal, "unexpected node response")
		}
		return value, nil
	}
}

func (server *dockerQueryServer) ListNodeContainers(ctx context.Context, req *controllerv1.ListNodeContainersRequest) (*controllerv1.ListNodeContainersResponse, error) {
	return callDocker(ctx, server, req.GetNodeId(), &agentv1.NodeRequest{Method: &agentv1.NodeRequest_ListContainers{ListContainers: req}}, (*agentv1.NodeResult).GetListContainers)
}

func (server *dockerQueryServer) InspectNodeContainer(ctx context.Context, req *controllerv1.InspectNodeContainerRequest) (*controllerv1.InspectNodeContainerResponse, error) {
	if req.GetNodeId() == "" || req.GetContainerId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "node_id and container_id are required")
	}
	return callDocker(ctx, server, req.GetNodeId(), &agentv1.NodeRequest{Method: &agentv1.NodeRequest_InspectContainer{InspectContainer: req}}, (*agentv1.NodeResult).GetInspectContainer)
}

func (server *dockerQueryServer) ListNodeNetworks(ctx context.Context, req *controllerv1.ListNodeNetworksRequest) (*controllerv1.ListNodeNetworksResponse, error) {
	return callDocker(ctx, server, req.GetNodeId(), &agentv1.NodeRequest{Method: &agentv1.NodeRequest_ListNetworks{ListNetworks: req}}, (*agentv1.NodeResult).GetListNetworks)
}

func (server *dockerQueryServer) InspectNodeNetwork(ctx context.Context, req *controllerv1.InspectNodeNetworkRequest) (*controllerv1.InspectNodeNetworkResponse, error) {
	if req.GetNodeId() == "" || req.GetNetworkId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "node_id and network_id are required")
	}
	return callDocker(ctx, server, req.GetNodeId(), &agentv1.NodeRequest{Method: &agentv1.NodeRequest_InspectNetwork{InspectNetwork: req}}, (*agentv1.NodeResult).GetInspectNetwork)
}

func (server *dockerQueryServer) ListNodeVolumes(ctx context.Context, req *controllerv1.ListNodeVolumesRequest) (*controllerv1.ListNodeVolumesResponse, error) {
	return callDocker(ctx, server, req.GetNodeId(), &agentv1.NodeRequest{Method: &agentv1.NodeRequest_ListVolumes{ListVolumes: req}}, (*agentv1.NodeResult).GetListVolumes)
}

func (server *dockerQueryServer) InspectNodeVolume(ctx context.Context, req *controllerv1.InspectNodeVolumeRequest) (*controllerv1.InspectNodeVolumeResponse, error) {
	if req.GetNodeId() == "" || req.GetVolumeName() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "node_id and volume_name are required")
	}
	return callDocker(ctx, server, req.GetNodeId(), &agentv1.NodeRequest{Method: &agentv1.NodeRequest_InspectVolume{InspectVolume: req}}, (*agentv1.NodeResult).GetInspectVolume)
}

func (server *dockerQueryServer) ListNodeImages(ctx context.Context, req *controllerv1.ListNodeImagesRequest) (*controllerv1.ListNodeImagesResponse, error) {
	return callDocker(ctx, server, req.GetNodeId(), &agentv1.NodeRequest{Method: &agentv1.NodeRequest_ListImages{ListImages: req}}, (*agentv1.NodeResult).GetListImages)
}

func (server *dockerQueryServer) InspectNodeImage(ctx context.Context, req *controllerv1.InspectNodeImageRequest) (*controllerv1.InspectNodeImageResponse, error) {
	if req.GetNodeId() == "" || req.GetImageId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "node_id and image_id are required")
	}
	return callDocker(ctx, server, req.GetNodeId(), &agentv1.NodeRequest{Method: &agentv1.NodeRequest_InspectImage{InspectImage: req}}, (*agentv1.NodeResult).GetInspectImage)
}

func (server *dockerCommandServer) RunContainerExec(ctx context.Context, req *controllerv1.RunContainerExecRequest) (*controllerv1.RunContainerExecResponse, error) {
	if req.GetNodeId() == "" || req.GetContainerId() == "" || len(req.GetCommand()) == 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, "node_id, container_id, and command are required")
	}
	return callDocker(ctx, &dockerQueryServer{db: server.db, cfg: server.cfg, links: server.links}, req.GetNodeId(), &agentv1.NodeRequest{Method: &agentv1.NodeRequest_RunExec{RunExec: req}}, (*agentv1.NodeResult).GetRunExec)
}
