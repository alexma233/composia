package cli

import (
	"errors"
	"fmt"
	"strings"

	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"google.golang.org/protobuf/proto"
)

const (
	dockerContainer = "container"
	dockerNetwork   = "network"
	dockerVolume    = "volume"
	dockerImage     = "image"
)

func dockerResourceCommand(resource string) func(*app, []string) error {
	return func(application *app, args []string) error {
		if len(args) < 2 {
			return fmt.Errorf("usage: %s", commandUsageText(resource))
		}
		nodeID := strings.TrimSpace(args[0])
		if nodeID == "" {
			return errors.New("node is required")
		}
		action, args := args[1], args[2:]
		switch action {
		case "list": //nolint:goconst
			return application.listDockerResources(resource, nodeID, args)
		case "get": //nolint:goconst
			return application.inspectDockerResource(resource, nodeID, args)
		case "remove":
			return application.removeDockerResource(resource, nodeID, args)
		}
		if resource == dockerContainer {
			switch action {
			case "logs":
				return application.runContainerLogs(nodeID, args)
			case "start", "stop", actionRestart:
				return application.runContainerAction(nodeID, action, args)
			case "exec":
				return application.runContainerExec(nodeID, args)
			}
		}
		return fmt.Errorf("unknown %s command %q", resource, action)
	}
}

func (application *app) listDockerResources(resource, nodeID string, args []string) error {
	name := resource + " list"
	fs := newCommandFlagSet(name)
	search := fs.String("search", "", "search text")
	sortBy := fs.String("sort-by", "", "sort field")
	sortDesc := fs.Bool("desc", false, "sort descending")
	pageValues, _ := parsePageFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := requireArgs(fs.Args(), 0, commandUsageText(name)); err != nil {
		return err
	}
	pageSize, page, err := pageValues()
	if err != nil {
		return err
	}
	var response interface {
		proto.Message
		GetTotalCount() uint32
	}
	client := application.client.docker
	switch resource {
	case dockerContainer:
		response, err = client.ListNodeContainers(application.ctx, &controllerv1.ListNodeContainersRequest{
			NodeId:   nodeID,
			PageSize: pageSize,
			Page:     page,
			Search:   *search,
			SortBy:   *sortBy,
			SortDesc: *sortDesc,
		})
	case dockerNetwork:
		response, err = client.ListNodeNetworks(application.ctx, &controllerv1.ListNodeNetworksRequest{NodeId: nodeID, PageSize: pageSize, Page: page, Search: *search, SortBy: *sortBy, SortDesc: *sortDesc})
	case dockerVolume:
		response, err = client.ListNodeVolumes(application.ctx, &controllerv1.ListNodeVolumesRequest{NodeId: nodeID, PageSize: pageSize, Page: page, Search: *search, SortBy: *sortBy, SortDesc: *sortDesc})
	case dockerImage:
		response, err = client.ListNodeImages(application.ctx, &controllerv1.ListNodeImagesRequest{NodeId: nodeID, PageSize: pageSize, Page: page, Search: *search, SortBy: *sortBy, SortDesc: *sortDesc})
	default:
		return fmt.Errorf("unknown Docker resource %q", resource)
	}
	if err != nil {
		return err
	}
	if application.isJSONOutput() {
		return application.printMessage(response)
	}

	var headers []string
	var rows [][]string
	switch response := response.(type) {
	case *controllerv1.ListNodeContainersResponse:
		headers = []string{"CONTAINER", "NAME", "IMAGE", "STATE", "STATUS", "PORTS", "NETWORKS"}
		rows = make([][]string, 0, len(response.GetContainers()))
		for _, container := range response.GetContainers() {
			rows = append(rows, []string{
				container.GetId(),
				container.GetName(),
				container.GetImage(),
				container.GetState(),
				container.GetStatus(),
				strings.Join(container.GetPorts(), ","),
				strings.Join(container.GetNetworks(), ","),
			})
		}
	case *controllerv1.ListNodeNetworksResponse:
		headers = []string{"NETWORK", "NAME", "DRIVER", "SCOPE", "INTERNAL", "ATTACHABLE", "CONTAINERS", "SUBNET", "GATEWAY"}
		rows = make([][]string, 0, len(response.GetNetworks()))
		for _, network := range response.GetNetworks() {
			rows = append(rows, []string{network.GetId(), network.GetName(), network.GetDriver(), network.GetScope(), boolText(network.GetInternal()), boolText(network.GetAttachable()), uintText(network.GetContainersCount()), network.GetSubnet(), network.GetGateway()})
		}
	case *controllerv1.ListNodeVolumesResponse:
		headers = []string{"VOLUME", "DRIVER", "SCOPE", "SIZE_BYTES", "CONTAINERS", "IN_USE", "MOUNTPOINT"}
		rows = make([][]string, 0, len(response.GetVolumes()))
		for _, volume := range response.GetVolumes() {
			rows = append(rows, []string{volume.GetName(), volume.GetDriver(), volume.GetScope(), int64Text(volume.GetSizeBytes()), uintText(volume.GetContainersCount()), boolText(volume.GetInUse()), volume.GetMountpoint()})
		}
	case *controllerv1.ListNodeImagesResponse:
		headers = []string{"IMAGE", "TAGS", "SIZE_BYTES", "CREATED", "ARCH", "OS", "CONTAINERS", "DANGLING"}
		rows = make([][]string, 0, len(response.GetImages()))
		for _, image := range response.GetImages() {
			rows = append(rows, []string{image.GetId(), strings.Join(image.GetRepoTags(), ","), int64Text(image.GetSize()), image.GetCreated(), image.GetArchitecture(), image.GetOs(), uintText(image.GetContainersCount()), boolText(image.GetIsDangling())})
		}
	default:
		return fmt.Errorf("unsupported Docker list response %T", response)
	}
	if err := application.writeTable(headers, rows); err != nil {
		return err
	}
	return application.writeCount("total_count", response.GetTotalCount())
}

func (application *app) inspectDockerResource(resource, nodeID string, args []string) error {
	name := resource + " get"
	fs := newCommandFlagSet(name)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := requireArgs(fs.Args(), 1, commandUsageText(name)); err != nil {
		return err
	}
	var response interface {
		proto.Message
		GetRawJson() string
	}
	var err error
	id := fs.Arg(0)
	client := application.client.docker
	switch resource {
	case dockerContainer:
		response, err = client.InspectNodeContainer(application.ctx, &controllerv1.InspectNodeContainerRequest{NodeId: nodeID, ContainerId: id})
	case dockerNetwork:
		response, err = client.InspectNodeNetwork(application.ctx, &controllerv1.InspectNodeNetworkRequest{NodeId: nodeID, NetworkId: id})
	case dockerVolume:
		response, err = client.InspectNodeVolume(application.ctx, &controllerv1.InspectNodeVolumeRequest{NodeId: nodeID, VolumeName: id})
	case dockerImage:
		response, err = client.InspectNodeImage(application.ctx, &controllerv1.InspectNodeImageRequest{NodeId: nodeID, ImageId: id})
	default:
		return fmt.Errorf("unknown Docker resource %q", resource)
	}
	if err != nil {
		return err
	}
	if application.isJSONOutput() {
		return application.printMessage(response)
	}
	_, err = fmt.Fprintln(application.out, response.GetRawJson())
	return err
}

func (application *app) removeDockerResource(resource, nodeID string, args []string) error {
	name := resource + " remove"
	fs := newCommandFlagSet(name)
	var force, volumes bool
	if resource == dockerContainer || resource == dockerImage {
		fs.BoolVar(&force, "force", false, "force remove")
	}
	if resource == dockerContainer {
		fs.BoolVar(&volumes, "volumes", false, "remove anonymous volumes")
	}
	yes := addYesFlag(fs)
	waitOptions := addWaitFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := requireArgs(fs.Args(), 1, commandUsageText(name)); err != nil {
		return err
	}
	id := fs.Arg(0)
	if err := application.confirmDestructive(fmt.Sprintf("This will remove %s %q on node %q.", resource, id, nodeID), yes); err != nil {
		return err
	}
	var response *controllerv1.OperationActionResponse
	var err error
	client := application.client.dockerCommands
	switch resource {
	case dockerContainer:
		response, err = client.RemoveContainer(application.ctx, &controllerv1.RemoveContainerRequest{NodeId: nodeID, ContainerId: id, Force: force, RemoveVolumes: volumes})
	case dockerNetwork:
		response, err = client.RemoveNetwork(application.ctx, &controllerv1.RemoveNetworkRequest{NodeId: nodeID, NetworkId: id})
	case dockerVolume:
		response, err = client.RemoveVolume(application.ctx, &controllerv1.RemoveVolumeRequest{NodeId: nodeID, VolumeName: id})
	case dockerImage:
		response, err = client.RemoveImage(application.ctx, &controllerv1.RemoveImageRequest{NodeId: nodeID, ImageId: id, Force: force})
	default:
		return fmt.Errorf("unknown Docker resource %q", resource)
	}
	if err != nil {
		return err
	}
	return application.printTaskActionWithWait(response, waitOptions)
}
