package controller

import (
	"context"

	"connectrpc.com/connect/v2"

	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
)

type dockerQueryServer struct {
	db            *store.DB
	cfg           *config.ControllerConfig
	dockerQueries *dockerQueryBroker
}

func (server *dockerQueryServer) ListNodeContainers(ctx context.Context, req *controllerv1.ListNodeContainersRequest) (*controllerv1.ListNodeContainersResponse, error) {
	if req == nil || req.GetNodeId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "node_id is required")
	}

	result, err := server.executeDockerListQuery(ctx, req.GetNodeId(), dockerResourceContainers, req.GetPage(), req.GetPageSize(), req.GetSearch(), req.GetSortBy(), req.GetSortDesc(), false)
	if err != nil {
		return nil, err
	}
	return &controllerv1.ListNodeContainersResponse{
		Containers: result.Containers,
		TotalCount: result.TotalCount,
	}, nil
}

func (server *dockerQueryServer) InspectNodeContainer(ctx context.Context, req *controllerv1.InspectNodeContainerRequest) (*controllerv1.InspectNodeContainerResponse, error) {
	if req == nil || req.GetNodeId() == "" || req.GetContainerId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "node_id and container_id are required")
	}

	result, err := server.executeDockerInspectQuery(ctx, req.GetNodeId(), dockerResourceContainer, req.GetContainerId())
	if err != nil {
		return nil, err
	}

	return &controllerv1.InspectNodeContainerResponse{
		RawJson: result.RawJSON,
	}, nil
}

func (server *dockerQueryServer) ListNodeNetworks(ctx context.Context, req *controllerv1.ListNodeNetworksRequest) (*controllerv1.ListNodeNetworksResponse, error) {
	if req == nil || req.GetNodeId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "node_id is required")
	}

	result, err := server.executeDockerListQuery(ctx, req.GetNodeId(), dockerResourceNetworks, req.GetPage(), req.GetPageSize(), req.GetSearch(), req.GetSortBy(), req.GetSortDesc(), false)
	if err != nil {
		return nil, err
	}
	return &controllerv1.ListNodeNetworksResponse{
		Networks:   result.Networks,
		TotalCount: result.TotalCount,
	}, nil
}

func (server *dockerQueryServer) InspectNodeNetwork(ctx context.Context, req *controllerv1.InspectNodeNetworkRequest) (*controllerv1.InspectNodeNetworkResponse, error) {
	if req == nil || req.GetNodeId() == "" || req.GetNetworkId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "node_id and network_id are required")
	}

	result, err := server.executeDockerInspectQuery(ctx, req.GetNodeId(), dockerResourceNetwork, req.GetNetworkId())
	if err != nil {
		return nil, err
	}

	return &controllerv1.InspectNodeNetworkResponse{
		RawJson: result.RawJSON,
	}, nil
}

func (server *dockerQueryServer) ListNodeVolumes(ctx context.Context, req *controllerv1.ListNodeVolumesRequest) (*controllerv1.ListNodeVolumesResponse, error) {
	if req == nil || req.GetNodeId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "node_id is required")
	}

	result, err := server.executeDockerListQuery(ctx, req.GetNodeId(), dockerResourceVolumes, req.GetPage(), req.GetPageSize(), req.GetSearch(), req.GetSortBy(), req.GetSortDesc(), req.GetIncludeSizes())
	if err != nil {
		return nil, err
	}
	return &controllerv1.ListNodeVolumesResponse{
		Volumes:    result.Volumes,
		TotalCount: result.TotalCount,
	}, nil
}

func (server *dockerQueryServer) InspectNodeVolume(ctx context.Context, req *controllerv1.InspectNodeVolumeRequest) (*controllerv1.InspectNodeVolumeResponse, error) {
	if req == nil || req.GetNodeId() == "" || req.GetVolumeName() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "node_id and volume_name are required")
	}

	result, err := server.executeDockerInspectQuery(ctx, req.GetNodeId(), dockerResourceVolume, req.GetVolumeName())
	if err != nil {
		return nil, err
	}

	return &controllerv1.InspectNodeVolumeResponse{
		RawJson: result.RawJSON,
	}, nil
}

func (server *dockerQueryServer) ListNodeImages(ctx context.Context, req *controllerv1.ListNodeImagesRequest) (*controllerv1.ListNodeImagesResponse, error) {
	if req == nil || req.GetNodeId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "node_id is required")
	}

	result, err := server.executeDockerListQuery(ctx, req.GetNodeId(), dockerResourceImages, req.GetPage(), req.GetPageSize(), req.GetSearch(), req.GetSortBy(), req.GetSortDesc(), false)
	if err != nil {
		return nil, err
	}
	return &controllerv1.ListNodeImagesResponse{
		Images:     result.Images,
		TotalCount: result.TotalCount,
	}, nil
}

func (server *dockerQueryServer) InspectNodeImage(ctx context.Context, req *controllerv1.InspectNodeImageRequest) (*controllerv1.InspectNodeImageResponse, error) {
	if req == nil || req.GetNodeId() == "" || req.GetImageId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "node_id and image_id are required")
	}

	result, err := server.executeDockerInspectQuery(ctx, req.GetNodeId(), dockerResourceImage, req.GetImageId())
	if err != nil {
		return nil, err
	}

	return &controllerv1.InspectNodeImageResponse{
		RawJson: result.RawJSON,
	}, nil
}

type dockerListResult struct {
	Containers []*controllerv1.ContainerInfo `json:"containers,omitempty"`
	Networks   []*controllerv1.NetworkInfo   `json:"networks,omitempty"`
	Volumes    []*controllerv1.VolumeInfo    `json:"volumes,omitempty"`
	Images     []*controllerv1.ImageInfo     `json:"images,omitempty"`
	Exec       *dockerExecResult             `json:"exec,omitempty"`
	RawJSON    string                        `json:"raw_json,omitempty"`
	Content    string                        `json:"content,omitempty"`
	TotalCount uint32                        `json:"total_count,omitempty"`
}

type dockerExecResult struct {
	ExitCode        int32  `json:"exit_code"`
	Stdout          string `json:"stdout"`
	Stderr          string `json:"stderr"`
	TimedOut        bool   `json:"timed_out"`
	StdoutTruncated bool   `json:"stdout_truncated"`
	StderrTruncated bool   `json:"stderr_truncated"`
	StartedAt       string `json:"started_at"`
	FinishedAt      string `json:"finished_at"`
	Duration        string `json:"duration"`
}
