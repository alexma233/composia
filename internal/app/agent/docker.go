package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"sort"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	agentv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1/agentv1connect"
	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/mount"
	dockerclient "github.com/moby/moby/client"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type limitedBuffer struct {
	buffer    bytes.Buffer
	limit     uint64
	truncated bool
}

func (buffer *limitedBuffer) Write(data []byte) (int, error) {
	if buffer.limit == 0 || uint64(buffer.buffer.Len()) >= buffer.limit { //nolint:gosec
		if len(data) > 0 {
			buffer.truncated = true
		}
		return len(data), nil
	}
	remaining := buffer.limit - uint64(buffer.buffer.Len()) //nolint:gosec
	if uint64(len(data)) > remaining {
		buffer.truncated = true
		_, _ = buffer.buffer.Write(data[:remaining])
		return len(data), nil
	}
	_, _ = buffer.buffer.Write(data)
	return len(data), nil
}

func (buffer *limitedBuffer) String() string {
	return strings.ToValidUTF8(buffer.buffer.String(), "")
}

type dockerServer struct {
	client *DockerClient
}

type logChunkWriter struct {
	write func(string) error
}

func (writer logChunkWriter) Write(data []byte) (int, error) {
	if len(data) == 0 {
		return 0, nil
	}
	if err := writer.write(string(data)); err != nil {
		return 0, err
	}
	return len(data), nil
}

func newDockerServer() (*dockerServer, error) {
	cli, err := NewDockerClient()
	if err != nil {
		return nil, err
	}
	return &dockerServer{client: cli}, nil
}

func (server *dockerServer) runContainerExec(ctx context.Context, req *controllerv1.RunContainerExecRequest) (*controllerv1.RunContainerExecResponse, error) {
	containerID, command, stdin := req.GetContainerId(), req.GetCommand(), req.GetStdin()
	timeoutSeconds, maxOutputBytes := req.GetTimeoutSeconds(), req.GetMaxOutputBytes()
	if strings.TrimSpace(containerID) == "" || len(command) == 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, "container_id and command are required")
	}
	if maxOutputBytes == 0 {
		maxOutputBytes = 1024 * 1024
	}
	if timeoutSeconds == 0 {
		timeoutSeconds = 30
	}

	startedAt := time.Now().UTC()
	execCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSeconds)*time.Second)
	defer cancel()

	createResult, err := server.client.cli.ExecCreate(execCtx, containerID, dockerclient.ExecCreateOptions{
		AttachStdin:  len(stdin) > 0,
		AttachStdout: true,
		AttachStderr: true,
		Cmd:          append([]string(nil), command...),
	})
	if err != nil {
		return nil, fmt.Errorf("create docker exec: %w", err)
	}
	attachResult, err := server.client.cli.ExecAttach(execCtx, createResult.ID, dockerclient.ExecAttachOptions{})
	if err != nil {
		return nil, fmt.Errorf("attach docker exec: %w", err)
	}
	defer attachResult.Close()
	// The hijacked socket no longer follows the HTTP request context.
	stopClose := context.AfterFunc(execCtx, attachResult.Close)
	defer stopClose()

	if len(stdin) > 0 {
		go func() {
			_, _ = attachResult.Conn.Write(stdin)
			_ = attachResult.CloseWrite()
		}()
	}

	stdout := &limitedBuffer{limit: maxOutputBytes}
	stderr := &limitedBuffer{limit: maxOutputBytes}
	_, copyErr := stdcopy.StdCopy(stdout, stderr, attachResult.Reader)
	timedOut := execCtx.Err() != nil
	if copyErr != nil && !timedOut && !errors.Is(copyErr, io.EOF) {
		return nil, fmt.Errorf("read docker exec output: %w", copyErr)
	}

	inspectCtx, inspectCancel := context.WithTimeout(ctx, 5*time.Second)
	defer inspectCancel()
	inspect, inspectErr := server.client.cli.ExecInspect(inspectCtx, createResult.ID, dockerclient.ExecInspectOptions{})
	if inspectErr != nil && !timedOut {
		return nil, fmt.Errorf("inspect docker exec: %w", inspectErr)
	}
	finishedAt := time.Now().UTC()
	exitCode := int32(inspect.ExitCode) //nolint:gosec
	if timedOut {
		exitCode = -1
	}
	return &controllerv1.RunContainerExecResponse{
		ExitCode:        exitCode,
		Stdout:          stdout.String(),
		Stderr:          stderr.String(),
		TimedOut:        timedOut,
		StdoutTruncated: stdout.truncated,
		StderrTruncated: stderr.truncated,
		StartedAt:       timestamppb.New(startedAt),
		FinishedAt:      timestamppb.New(finishedAt),
		Duration:        finishedAt.Sub(startedAt).String(),
	}, nil
}

func normalizeDockerListPage(page uint32) uint32 {
	if page == 0 {
		return 1
	}
	return page
}

func paginateDockerList[T any](items []T, page, pageSize uint32) ([]T, uint32) {
	totalCount := uint32(len(items)) //nolint:gosec
	if totalCount == 0 {
		return items, 0
	}
	if pageSize == 0 || pageSize >= totalCount {
		return items, totalCount
	}
	page = normalizeDockerListPage(page)
	start := (page - 1) * pageSize
	if start >= totalCount {
		return []T{}, totalCount
	}
	end := start + pageSize
	if end > totalCount {
		end = totalCount
	}
	return items[start:end], totalCount
}

func dockerSearchMatches(search string, values ...string) bool {
	search = strings.TrimSpace(strings.ToLower(search))
	if search == "" {
		return true
	}
	for _, value := range values {
		if strings.Contains(strings.ToLower(value), search) {
			return true
		}
	}
	return false
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func joinStrings(values []string) string {
	if len(values) == 0 {
		return ""
	}
	return strings.Join(values, " ")
}

func boolCompare(left, right bool) int {
	if left == right {
		return 0
	}
	if left {
		return 1
	}
	return -1
}

func int64Compare(left, right int64) int {
	if left < right {
		return -1
	}
	if left > right {
		return 1
	}
	return 0
}

func uint32Compare(left, right uint32) int {
	if left < right {
		return -1
	}
	if left > right {
		return 1
	}
	return 0
}

func stringCompare(left, right string) int {
	return strings.Compare(strings.ToLower(left), strings.ToLower(right))
}

func dockerSortResult(compare int, desc bool) bool {
	if compare == 0 {
		return false
	}
	if desc {
		return compare > 0
	}
	return compare < 0
}

func (s *dockerServer) ListContainers(ctx context.Context, req *controllerv1.ListNodeContainersRequest) (*controllerv1.ListNodeContainersResponse, error) {
	if req == nil {
		req = &controllerv1.ListNodeContainersRequest{}
	}
	containers, err := s.client.ContainerList(ctx)
	if err != nil {
		return nil, err
	}

	var result []*controllerv1.ContainerInfo
	for _, c := range containers {
		name := ""
		if len(c.Names) > 0 {
			name = c.Names[0]
			// Remove leading slash
			if name != "" && name[0] == '/' {
				name = name[1:]
			}
		}

		var ports []string
		seenPorts := make(map[string]struct{})
		for _, p := range c.Ports {
			var portStr string
			if p.PublicPort != 0 {
				portStr = fmt.Sprintf("%d->%d/%s", p.PublicPort, p.PrivatePort, p.Type)
			} else {
				portStr = fmt.Sprintf("%d/%s", p.PrivatePort, p.Type)
			}
			if _, ok := seenPorts[portStr]; ok {
				continue
			}
			seenPorts[portStr] = struct{}{}
			ports = append(ports, portStr)
		}

		var networks []string
		for n := range c.NetworkSettings.Networks {
			networks = append(networks, n)
		}
		sort.Strings(networks)

		info := &controllerv1.ContainerInfo{
			Id:       c.ID,
			Name:     name,
			Image:    c.Image,
			State:    string(c.State),
			Status:   c.Status,
			Created:  time.Unix(c.Created, 0).Format(time.RFC3339),
			Labels:   c.Labels,
			Ports:    ports,
			Networks: networks,
			ImageId:  c.ImageID,
		}
		if !dockerSearchMatches(req.GetSearch(), info.GetId(), info.GetName(), info.GetImage(), info.GetState(), info.GetStatus(), joinStrings(info.GetNetworks())) {
			continue
		}
		result = append(result, info)
	}

	sort.SliceStable(result, func(i, j int) bool {
		left := result[i]
		right := result[j]
		var compare int
		switch req.GetSortBy() {
		case "state":
			compare = stringCompare(left.GetState(), right.GetState())
		case dockerResourceImage:
			compare = stringCompare(left.GetImage(), right.GetImage())
		case "created":
			compare = stringCompare(left.GetCreated(), right.GetCreated())
		default:
			compare = stringCompare(firstNonEmpty(left.GetName(), left.GetId()), firstNonEmpty(right.GetName(), right.GetId()))
		}
		if compare == 0 {
			compare = stringCompare(left.GetId(), right.GetId())
		}
		return dockerSortResult(compare, req.GetSortDesc())
	})

	pageItems, totalCount := paginateDockerList(result, req.GetPage(), req.GetPageSize())

	return &controllerv1.ListNodeContainersResponse{
		Containers: pageItems,
		TotalCount: totalCount,
	}, nil
}

func (s *dockerServer) InspectContainer(ctx context.Context, req *controllerv1.InspectNodeContainerRequest) (*controllerv1.InspectNodeContainerResponse, error) {
	if req.GetContainerId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "container_id is required")
	}

	c, err := s.client.ContainerInspect(ctx, req.GetContainerId())
	if err != nil {
		return nil, err
	}

	// Convert to JSON
	jsonData, err := json.Marshal(c)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal container: %w", err)
	}

	return &controllerv1.InspectNodeContainerResponse{
		RawJson: string(jsonData),
	}, nil
}

func (s *dockerServer) RunContainerAction(ctx context.Context, req *agentv1.RunContainerActionRequest) (*agentv1.RunContainerActionResponse, error) {
	if req.GetContainerId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "container_id is required")
	}

	switch req.GetAction() {
	case agentv1.ContainerAction_CONTAINER_ACTION_START:
		if err := s.client.ContainerStart(ctx, req.GetContainerId()); err != nil {
			return nil, err
		}
	case agentv1.ContainerAction_CONTAINER_ACTION_STOP:
		if err := s.client.ContainerStop(ctx, req.GetContainerId()); err != nil {
			return nil, err
		}
	case agentv1.ContainerAction_CONTAINER_ACTION_RESTART:
		if err := s.client.ContainerRestart(ctx, req.GetContainerId()); err != nil {
			return nil, err
		}
	default:
		return nil, connect.NewError(connect.CodeInvalidArgument, "action is required")
	}

	return &agentv1.RunContainerActionResponse{}, nil
}

func (s *dockerServer) RemoveContainer(ctx context.Context, req *agentv1.RemoveContainerRequest) (*agentv1.RemoveContainerResponse, error) {
	if req.GetContainerId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "container_id is required")
	}

	if err := s.client.ContainerRemove(ctx, req.GetContainerId(), req.GetForce(), req.GetRemoveVolumes()); err != nil {
		return nil, err
	}

	return &agentv1.RemoveContainerResponse{}, nil
}

func (s *dockerServer) streamContainerLogs(ctx context.Context, containerID, tail string, timestamps bool, write func(string) error) error {
	inspect, err := s.client.ContainerInspect(ctx, containerID)
	if err != nil {
		return err
	}
	reader, err := s.client.ContainerLogs(ctx, containerID, tail, timestamps, true)
	if err != nil {
		return err
	}
	defer func() { _ = reader.Close() }()

	writer := logChunkWriter{write: write}
	if inspect.Config != nil && inspect.Config.Tty {
		if _, err := io.Copy(writer, reader); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("read container logs: %w", err)
		}
		return nil
	}
	if _, err := stdcopy.StdCopy(writer, writer, reader); err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return fmt.Errorf("decode container logs: %w", err)
	}
	return nil
}

func (s *dockerServer) ListNetworks(ctx context.Context, req *controllerv1.ListNodeNetworksRequest) (*controllerv1.ListNodeNetworksResponse, error) {
	if req == nil {
		req = &controllerv1.ListNodeNetworksRequest{}
	}
	networks, err := s.client.NetworkList(ctx)
	if err != nil {
		return nil, err
	}

	var result []*controllerv1.NetworkInfo
	for _, n := range networks {
		subnet := ""
		gateway := ""
		if len(n.IPAM.Config) > 0 {
			subnet = n.IPAM.Config[0].Subnet.String()
			gateway = n.IPAM.Config[0].Gateway.String()
		}

		info := &controllerv1.NetworkInfo{
			Id:              n.ID,
			Name:            n.Name,
			Driver:          n.Driver,
			Scope:           n.Scope,
			Internal:        n.Internal,
			Attachable:      n.Attachable,
			Created:         n.Created.Format(time.RFC3339),
			Labels:          n.Labels,
			Subnet:          subnet,
			Gateway:         gateway,
			ContainersCount: uint32(len(n.Containers)), //nolint:gosec
			Ipv6Enabled:     n.EnableIPv6,
		}
		if !dockerSearchMatches(req.GetSearch(), info.GetId(), info.GetName(), info.GetDriver(), info.GetScope(), info.GetSubnet(), info.GetGateway()) {
			continue
		}
		result = append(result, info)
	}

	sort.SliceStable(result, func(i, j int) bool {
		left := result[i]
		right := result[j]
		var compare int
		switch req.GetSortBy() {
		case "driver":
			compare = stringCompare(left.GetDriver(), right.GetDriver())
		case "scope":
			compare = stringCompare(left.GetScope(), right.GetScope())
		case "created":
			compare = stringCompare(left.GetCreated(), right.GetCreated())
		case "containers_count":
			compare = uint32Compare(left.GetContainersCount(), right.GetContainersCount())
		default:
			compare = stringCompare(firstNonEmpty(left.GetName(), left.GetId()), firstNonEmpty(right.GetName(), right.GetId()))
		}
		if compare == 0 {
			compare = stringCompare(left.GetId(), right.GetId())
		}
		return dockerSortResult(compare, req.GetSortDesc())
	})

	pageItems, totalCount := paginateDockerList(result, req.GetPage(), req.GetPageSize())

	return &controllerv1.ListNodeNetworksResponse{
		Networks:   pageItems,
		TotalCount: totalCount,
	}, nil
}

func (s *dockerServer) InspectNetwork(ctx context.Context, req *controllerv1.InspectNodeNetworkRequest) (*controllerv1.InspectNodeNetworkResponse, error) {
	if req.GetNetworkId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "network_id is required")
	}

	n, err := s.client.NetworkInspect(ctx, req.GetNetworkId())
	if err != nil {
		return nil, err
	}

	// Convert to JSON
	jsonData, err := json.Marshal(n)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal network: %w", err)
	}

	return &controllerv1.InspectNodeNetworkResponse{
		RawJson: string(jsonData),
	}, nil
}

func (s *dockerServer) RemoveNetwork(ctx context.Context, req *agentv1.RemoveNetworkRequest) (*agentv1.RemoveNetworkResponse, error) {
	if req.GetNetworkId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "network_id is required")
	}

	if err := s.client.NetworkRemove(ctx, req.GetNetworkId()); err != nil {
		return nil, err
	}

	return &agentv1.RemoveNetworkResponse{}, nil
}

func (s *dockerServer) ListVolumes(ctx context.Context, req *controllerv1.ListNodeVolumesRequest) (*controllerv1.ListNodeVolumesResponse, error) {
	if req == nil {
		req = &controllerv1.ListNodeVolumesRequest{}
	}
	volumes, err := s.client.VolumeList(ctx)
	if err != nil {
		return nil, err
	}

	volumeMap := make(map[string]int64)
	if req.GetIncludeSizes() {
		diskUsage, err := s.client.DiskUsage(ctx)
		if err != nil {
			log.Printf("failed to get Docker disk usage: %v", err)
		}
		if err == nil {
			for _, v := range diskUsage.Volumes.Items {
				if v.UsageData != nil && v.UsageData.Size >= 0 {
					volumeMap[v.Name] = v.UsageData.Size
				}
			}
		}
	}

	// Get containers using these volumes
	containersUsingVolumes := make(map[string]uint32)
	containerList, err := s.client.ContainerList(ctx)
	usageKnown := err == nil && containerList != nil
	if usageKnown {
		for _, c := range containerList {
			for _, m := range c.Mounts {
				if m.Type == mount.TypeVolume {
					containersUsingVolumes[m.Name]++
				}
			}
		}
	}

	var result []*controllerv1.VolumeInfo
	for _, v := range volumes {
		size, sizeKnown := volumeMap[v.Name]
		count := containersUsingVolumes[v.Name]

		info := &controllerv1.VolumeInfo{
			Name:            v.Name,
			Driver:          v.Driver,
			Mountpoint:      v.Mountpoint,
			Scope:           v.Scope,
			Created:         v.CreatedAt,
			Labels:          v.Labels,
			SizeBytes:       size,
			ContainersCount: count,
			InUse:           count > 0,
			SizeKnown:       sizeKnown,
			UsageKnown:      usageKnown,
		}
		if !dockerSearchMatches(req.GetSearch(), info.GetName(), info.GetDriver(), info.GetMountpoint(), info.GetScope()) {
			continue
		}
		result = append(result, info)
	}

	sort.SliceStable(result, func(i, j int) bool {
		left := result[i]
		right := result[j]
		var compare int
		switch req.GetSortBy() {
		case "driver":
			compare = stringCompare(left.GetDriver(), right.GetDriver())
		case "scope":
			compare = stringCompare(left.GetScope(), right.GetScope())
		case "created":
			compare = stringCompare(left.GetCreated(), right.GetCreated())
		case "size_bytes":
			compare = int64Compare(left.GetSizeBytes(), right.GetSizeBytes())
		case "containers_count":
			compare = uint32Compare(left.GetContainersCount(), right.GetContainersCount())
		case "in_use":
			compare = boolCompare(left.GetInUse(), right.GetInUse())
		default:
			compare = stringCompare(left.GetName(), right.GetName())
		}
		if compare == 0 {
			compare = stringCompare(left.GetName(), right.GetName())
		}
		return dockerSortResult(compare, req.GetSortDesc())
	})

	pageItems, totalCount := paginateDockerList(result, req.GetPage(), req.GetPageSize())

	return &controllerv1.ListNodeVolumesResponse{
		Volumes:    pageItems,
		TotalCount: totalCount,
	}, nil
}

func (s *dockerServer) InspectVolume(ctx context.Context, req *controllerv1.InspectNodeVolumeRequest) (*controllerv1.InspectNodeVolumeResponse, error) {
	if req.GetVolumeName() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "volume_name is required")
	}

	vol, err := s.client.VolumeInspect(ctx, req.GetVolumeName())
	if err != nil {
		return nil, err
	}

	diskUsage, err := s.client.DiskUsage(ctx)
	if err == nil {
		for _, usageVolume := range diskUsage.Volumes.Items {
			if usageVolume.Name == vol.Name {
				vol.UsageData = usageVolume.UsageData
				break
			}
		}
	}

	// Convert to JSON
	jsonData, err := json.Marshal(vol)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal volume: %w", err)
	}

	return &controllerv1.InspectNodeVolumeResponse{
		RawJson: string(jsonData),
	}, nil
}

func (s *dockerServer) RemoveVolume(ctx context.Context, req *agentv1.RemoveVolumeRequest) (*agentv1.RemoveVolumeResponse, error) {
	if req.GetVolumeName() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "volume_name is required")
	}

	if err := s.client.VolumeRemove(ctx, req.GetVolumeName()); err != nil {
		return nil, err
	}

	return &agentv1.RemoveVolumeResponse{}, nil
}

func (s *dockerServer) ListImages(ctx context.Context, req *controllerv1.ListNodeImagesRequest) (*controllerv1.ListNodeImagesResponse, error) {
	if req == nil {
		req = &controllerv1.ListNodeImagesRequest{}
	}
	images, err := s.client.ImageList(ctx)
	if err != nil {
		return nil, err
	}

	var result []*controllerv1.ImageInfo
	for _, img := range images {
		isDangling := len(img.RepoTags) == 0

		containersCount := uint32(0)
		if img.Containers >= 0 {
			containersCount = uint32(img.Containers) //nolint:gosec
		}

		arch := ""
		os := ""
		author := ""
		virtualSize := img.Size
		if img.Labels != nil {
			arch = img.Labels["org.opencontainers.image.architecture"]
			os = img.Labels["org.opencontainers.image.os"]
		}

		info := &controllerv1.ImageInfo{
			Id:              img.ID,
			RepoTags:        img.RepoTags,
			Size:            img.Size,
			VirtualSize:     virtualSize,
			Created:         time.Unix(img.Created, 0).Format(time.RFC3339),
			RepoDigests:     img.RepoDigests,
			Architecture:    arch,
			Os:              os,
			Author:          author,
			ContainersCount: containersCount,
			IsDangling:      isDangling,
		}
		if !dockerSearchMatches(req.GetSearch(), info.GetId(), joinStrings(info.GetRepoTags()), joinStrings(info.GetRepoDigests()), info.GetArchitecture(), info.GetOs(), info.GetAuthor()) {
			continue
		}
		result = append(result, info)
	}

	sort.SliceStable(result, func(i, j int) bool {
		left := result[i]
		right := result[j]
		var compare int
		switch req.GetSortBy() {
		case "size":
			compare = int64Compare(left.GetSize(), right.GetSize())
		case "virtual_size":
			compare = int64Compare(left.GetVirtualSize(), right.GetVirtualSize())
		case "created":
			compare = stringCompare(left.GetCreated(), right.GetCreated())
		case "containers_count":
			compare = uint32Compare(left.GetContainersCount(), right.GetContainersCount())
		case "dangling":
			compare = boolCompare(left.GetIsDangling(), right.GetIsDangling())
		default:
			compare = stringCompare(firstNonEmpty(joinStrings(left.GetRepoTags()), left.GetId()), firstNonEmpty(joinStrings(right.GetRepoTags()), right.GetId()))
		}
		if compare == 0 {
			compare = stringCompare(left.GetId(), right.GetId())
		}
		return dockerSortResult(compare, req.GetSortDesc())
	})

	pageItems, totalCount := paginateDockerList(result, req.GetPage(), req.GetPageSize())

	return &controllerv1.ListNodeImagesResponse{
		Images:     pageItems,
		TotalCount: totalCount,
	}, nil
}

func (s *dockerServer) InspectImage(ctx context.Context, req *controllerv1.InspectNodeImageRequest) (*controllerv1.InspectNodeImageResponse, error) {
	if req.GetImageId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "image_id is required")
	}

	inspect, err := s.client.ImageInspect(ctx, req.GetImageId())
	if err != nil {
		return nil, err
	}

	// Convert to JSON string directly from the inspect result
	jsonData, err := json.Marshal(inspect)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal image inspect: %w", err)
	}

	return &controllerv1.InspectNodeImageResponse{
		RawJson: string(jsonData),
	}, nil
}

func (s *dockerServer) RemoveImage(ctx context.Context, req *agentv1.RemoveImageRequest) (*agentv1.RemoveImageResponse, error) {
	if req.GetImageId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "image_id is required")
	}

	if err := s.client.ImageRemove(ctx, req.GetImageId(), req.GetForce()); err != nil {
		return nil, err
	}

	return &agentv1.RemoveImageResponse{}, nil
}

func runNodeMethod[T interface{ GetNodeId() string }, R any](ctx context.Context, nodeID string, req T, method func(context.Context, T) (*R, error)) (*R, error) {
	if req.GetNodeId() != nodeID {
		return nil, connect.NewError(connect.CodePermissionDenied, "request belongs to another node")
	}
	return method(ctx, req)
}

func (server *dockerServer) executeDockerQuery(ctx context.Context, nodeID string, request *agentv1.NodeRequest) (*agentv1.NodeResult, error) {
	switch req := request.GetMethod().(type) {
	case *agentv1.NodeRequest_ListContainers:
		value, err := runNodeMethod(ctx, nodeID, req.ListContainers, server.ListContainers)
		return &agentv1.NodeResult{Value: &agentv1.NodeResult_ListContainers{ListContainers: value}}, err
	case *agentv1.NodeRequest_InspectContainer:
		value, err := runNodeMethod(ctx, nodeID, req.InspectContainer, server.InspectContainer)
		return &agentv1.NodeResult{Value: &agentv1.NodeResult_InspectContainer{InspectContainer: value}}, err
	case *agentv1.NodeRequest_ListNetworks:
		value, err := runNodeMethod(ctx, nodeID, req.ListNetworks, server.ListNetworks)
		return &agentv1.NodeResult{Value: &agentv1.NodeResult_ListNetworks{ListNetworks: value}}, err
	case *agentv1.NodeRequest_InspectNetwork:
		value, err := runNodeMethod(ctx, nodeID, req.InspectNetwork, server.InspectNetwork)
		return &agentv1.NodeResult{Value: &agentv1.NodeResult_InspectNetwork{InspectNetwork: value}}, err
	case *agentv1.NodeRequest_ListVolumes:
		value, err := runNodeMethod(ctx, nodeID, req.ListVolumes, server.ListVolumes)
		return &agentv1.NodeResult{Value: &agentv1.NodeResult_ListVolumes{ListVolumes: value}}, err
	case *agentv1.NodeRequest_InspectVolume:
		value, err := runNodeMethod(ctx, nodeID, req.InspectVolume, server.InspectVolume)
		return &agentv1.NodeResult{Value: &agentv1.NodeResult_InspectVolume{InspectVolume: value}}, err
	case *agentv1.NodeRequest_ListImages:
		value, err := runNodeMethod(ctx, nodeID, req.ListImages, server.ListImages)
		return &agentv1.NodeResult{Value: &agentv1.NodeResult_ListImages{ListImages: value}}, err
	case *agentv1.NodeRequest_InspectImage:
		value, err := runNodeMethod(ctx, nodeID, req.InspectImage, server.InspectImage)
		return &agentv1.NodeResult{Value: &agentv1.NodeResult_InspectImage{InspectImage: value}}, err
	case *agentv1.NodeRequest_RunExec:
		value, err := runNodeMethod(ctx, nodeID, req.RunExec, server.runContainerExec)
		return &agentv1.NodeResult{Value: &agentv1.NodeResult_RunExec{RunExec: value}}, err
	default:
		return nil, connect.NewError(connect.CodeInvalidArgument, "unsupported node request")
	}
}

type dockerTaskParams struct {
	Action, Resource, ID string
	Force, RemoveVolumes bool
}

func (run *agentExecution) docker(ctx context.Context, cmd *agentv1.DockerMutationCommand) error {
	params, err := parseDockerTaskParams(cmd, run.job.Type)
	if err != nil {
		return err
	}
	if err := uploadTaskLog(ctx, run.logs, fmt.Sprintf("starting docker task: action=%s resource=%s id=%s\n", params.Action, params.Resource, params.ID)); err != nil {
		return err
	}
	if err := run.Step(dockerTaskStepName(params.Action), func() error {
		return runDockerMutation(ctx, run.reports, run.TaskID, params)
	}); err != nil {
		return err
	}
	return uploadTaskLog(ctx, run.logs, "docker task finished successfully\n")
}

func parseDockerTaskParams(cmd *agentv1.DockerMutationCommand, taskType agentv1.AgentTaskType) (dockerTaskParams, error) {
	action, resource, ok := dockerTaskActionResource(taskType)
	if !ok {
		return dockerTaskParams{}, fmt.Errorf("unsupported docker task type: %s", taskType.String())
	}
	if cmd.GetId() == "" {
		return dockerTaskParams{}, errors.New("docker task id is required")
	}
	return dockerTaskParams{Action: action, Resource: resource, ID: cmd.Id, Force: cmd.Force, RemoveVolumes: cmd.RemoveVolumes}, nil
}

const (
	dockerActionsRemove  = "remove"
	dockerActionsStart   = "start"
	dockerActionsStop    = "stop"
	dockerActionsRestart = "restart"
)

func dockerTaskActionResource(taskType agentv1.AgentTaskType) (string, string, bool) {
	switch taskType {
	case agentv1.AgentTaskType_AGENT_TASK_TYPE_DOCKER_START:
		return dockerActionsStart, dockerResourceContainer, true
	case agentv1.AgentTaskType_AGENT_TASK_TYPE_DOCKER_STOP:
		return dockerActionsStop, dockerResourceContainer, true
	case agentv1.AgentTaskType_AGENT_TASK_TYPE_DOCKER_RESTART:
		return dockerActionsRestart, dockerResourceContainer, true
	case agentv1.AgentTaskType_AGENT_TASK_TYPE_DOCKER_REMOVE_CONTAINER:
		return dockerActionsRemove, dockerResourceContainer, true
	case agentv1.AgentTaskType_AGENT_TASK_TYPE_DOCKER_REMOVE_NETWORK:
		return dockerActionsRemove, dockerResourceNetwork, true
	case agentv1.AgentTaskType_AGENT_TASK_TYPE_DOCKER_REMOVE_VOLUME:
		return dockerActionsRemove, dockerResourceVolume, true
	case agentv1.AgentTaskType_AGENT_TASK_TYPE_DOCKER_REMOVE_IMAGE:
		return dockerActionsRemove, dockerResourceImage, true
	default:
		return "", "", false
	}
}

func dockerTaskStepName(action string) task.StepName {
	switch action {
	case dockerActionsStart:
		return task.StepDockerStart
	case dockerActionsStop:
		return task.StepDockerStop
	case dockerActionsRestart:
		return task.StepDockerRestart
	default:
		return task.StepDockerRemove
	}
}

func runDockerMutation(ctx context.Context, reports agentv1connect.AgentReportServiceClient, id string, params dockerTaskParams) error {
	server, err := newDockerServer()
	if err != nil {
		return err
	}
	defer func() {
		_ = server.client.Close()
	}()

	if params.Action == dockerActionsStart || params.Action == dockerActionsRestart {
		container, err := server.client.ContainerInspect(ctx, params.ID)
		if err != nil {
			return err
		}
		if container.Config == nil || container.ID == "" {
			return errors.New("cannot verify container identity for startup")
		}
		project := container.Config.Labels["com.docker.compose.project"]
		if err := reportTaskStepStateWithTimeout(ctx, reports, &agentv1.ReportStepRequest{AttemptId: id, StepName: protoAgentTaskStepName(dockerTaskStepName(params.Action)), Status: protoAgentTaskStatus(task.StatusRunning), DockerProject: &project}, taskReportTimeout); err != nil {
			return err
		}
		params.ID = container.ID
	}
	switch params.Action {
	case dockerActionsStart:
		_, err = server.RunContainerAction(ctx, &agentv1.RunContainerActionRequest{ContainerId: params.ID, Action: agentv1.ContainerAction_CONTAINER_ACTION_START})
	case dockerActionsStop:
		_, err = server.RunContainerAction(ctx, &agentv1.RunContainerActionRequest{ContainerId: params.ID, Action: agentv1.ContainerAction_CONTAINER_ACTION_STOP})
	case dockerActionsRestart:
		_, err = server.RunContainerAction(ctx, &agentv1.RunContainerActionRequest{ContainerId: params.ID, Action: agentv1.ContainerAction_CONTAINER_ACTION_RESTART})
	case dockerActionsRemove:
		switch params.Resource {
		case dockerResourceContainer:
			_, err = server.RemoveContainer(ctx, &agentv1.RemoveContainerRequest{ContainerId: params.ID, Force: params.Force, RemoveVolumes: params.RemoveVolumes})
		case dockerResourceNetwork:
			_, err = server.RemoveNetwork(ctx, &agentv1.RemoveNetworkRequest{NetworkId: params.ID})
		case dockerResourceVolume:
			_, err = server.RemoveVolume(ctx, &agentv1.RemoveVolumeRequest{VolumeName: params.ID})
		case dockerResourceImage:
			_, err = server.RemoveImage(ctx, &agentv1.RemoveImageRequest{ImageId: params.ID, Force: params.Force})
		default:
			return fmt.Errorf("unknown docker resource for remove: %s", params.Resource)
		}
	default:
		return fmt.Errorf("unknown docker action: %s", params.Action)
	}
	return err
}
