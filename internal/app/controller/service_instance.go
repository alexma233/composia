package controller

import (
	"context"
	"errors"

	"connectrpc.com/connect/v2"

	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
)

type serviceInstanceServer struct {
	db               *store.DB
	cfg              *config.ControllerConfig
	availableNodeIDs map[string]struct{}
	links            *nodeLinks
}

func serviceInstanceSummaryMessage(record store.ServiceInstanceSnapshot) *controllerv1.ServiceInstanceSummary {
	return &controllerv1.ServiceInstanceSummary{
		ServiceName:   record.ServiceName,
		NodeId:        record.NodeID,
		RuntimeStatus: record.RuntimeStatus,
		UpdatedAt:     record.UpdatedAt,
		IsDeclared:    record.IsDeclared,
		Consistency:   serviceConsistencyMessage(record.Consistency),
	}
}

func serviceContainerSummaryMessage(container *controllerv1.ContainerInfo) *controllerv1.ServiceContainerSummary {
	if container == nil {
		return nil
	}
	labels := container.GetLabels()
	return &controllerv1.ServiceContainerSummary{
		ContainerId:    container.GetId(),
		Name:           container.GetName(),
		Image:          container.GetImage(),
		State:          container.GetState(),
		Status:         container.GetStatus(),
		Created:        container.GetCreated(),
		ComposeProject: labels["com.docker.compose.project"],
		ComposeService: labels["com.docker.compose.service"],
	}
}

func serviceInstanceDetailMessage(record store.ServiceInstanceSnapshot, containers []*controllerv1.ServiceContainerSummary) *controllerv1.ServiceInstanceDetail {
	return &controllerv1.ServiceInstanceDetail{
		ServiceName:   record.ServiceName,
		NodeId:        record.NodeID,
		RuntimeStatus: record.RuntimeStatus,
		UpdatedAt:     record.UpdatedAt,
		IsDeclared:    record.IsDeclared,
		Containers:    containers,
		Consistency:   serviceConsistencyMessage(record.Consistency),
	}
}

func buildServiceInstanceDetail(ctx context.Context, db *store.DB, cfg *config.ControllerConfig, links *nodeLinks, service repo.Service, instance store.ServiceInstanceSnapshot) (*controllerv1.ServiceInstanceDetail, error) {
	if instance.AppliedRevision != "" && !instance.ApplicationUnknown {
		local, err := appliedDefinition(ctx, cfg, instance)
		if err != nil {
			// Keep the instance visible without attributing containers from a different project.
			return serviceInstanceDetailMessage(instance, nil), nil //nolint:nilerr
		}
		service = local
	}
	dockerQuery := &dockerQueryServer{db: db, cfg: cfg, links: links}
	containers, err := listServiceInstanceContainers(ctx, dockerQuery, service, instance.NodeID)
	if err != nil {
		var connectErr *connect.Error
		if errors.As(err, &connectErr) {
			if connectErr.Code() == connect.CodeFailedPrecondition || connectErr.Code() == connect.CodeNotFound {
				return serviceInstanceDetailMessage(instance, nil), nil
			}
			return nil, err
		}
		return nil, err
	}
	return serviceInstanceDetailMessage(instance, containers), nil
}

func listServiceInstanceContainers(ctx context.Context, dockerQuery *dockerQueryServer, service repo.Service, nodeID string) ([]*controllerv1.ServiceContainerSummary, error) {
	if dockerQuery == nil {
		return nil, nil
	}
	result, err := dockerQuery.ListNodeContainers(ctx, &controllerv1.ListNodeContainersRequest{NodeId: nodeID})
	if err != nil {
		return nil, err
	}
	projectName := repo.ComposeProjectName(service.Meta.ProjectName, service.Name)
	items := make([]*controllerv1.ServiceContainerSummary, 0, len(result.Containers))
	for _, container := range result.Containers {
		labels := container.GetLabels()
		if labels["com.docker.compose.project"] != projectName {
			continue
		}
		items = append(items, serviceContainerSummaryMessage(container))
	}
	return items, nil
}

func (server *serviceInstanceServer) ListServiceInstances(ctx context.Context, req *controllerv1.ListServiceInstancesRequest) (*controllerv1.ListServiceInstancesResponse, error) {
	if req == nil || req.GetServiceName() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "service_name is required")
	}
	service, err := repo.FindService(server.cfg.RepoDir, server.availableNodeIDs, req.GetServiceName())
	if err != nil {
		return nil, rpcError(connect.CodeNotFound, err)
	}
	instances, err := server.db.ListServiceInstances(ctx, req.GetServiceName())
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
	nodes, err := buildNodeSnapshotMap(ctx, server.db)
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
	revision, desired := desiredServiceVersion(ctx, server.cfg, service)
	_, byNode := serviceVersionActions(ctx, server.db, server.cfg, server.availableNodeIDs, nodes, service, instances, desired)
	return instanceSummaries(instances, revision, desired, byNode), nil
}

func instanceSummaries(instances []store.ServiceInstanceSnapshot, revision string, desired desiredVersion, byNode map[string]*controllerv1.ServiceActionCapabilities) *controllerv1.ListServiceInstancesResponse {
	response := &controllerv1.ListServiceInstancesResponse{Instances: make([]*controllerv1.ServiceInstanceSummary, 0, len(instances))}
	for _, instance := range instances {
		summary := serviceInstanceSummaryMessage(instance)
		summary.Version = serviceVersion(instance, desired)
		summary.Actions = byNode[instance.NodeID]
		if summary.Version.Status == versionPending && instance.IsDeclared {
			summary.PendingDeployRevision = revision
		}
		response.Instances = append(response.Instances, summary)
	}
	return response
}

func (server *serviceInstanceServer) GetServiceInstance(ctx context.Context, req *controllerv1.GetServiceInstanceRequest) (*controllerv1.GetServiceInstanceResponse, error) {
	if req == nil || req.GetServiceName() == "" || req.GetNodeId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "service_name and node_id are required")
	}
	service, err := repo.FindService(server.cfg.RepoDir, server.availableNodeIDs, req.GetServiceName())
	if err != nil {
		return nil, rpcError(connect.CodeNotFound, err)
	}
	instance, err := server.db.GetServiceInstanceSnapshot(ctx, req.GetServiceName(), req.GetNodeId())
	if err != nil {
		if errors.Is(err, store.ErrServiceNotFound) {
			return nil, rpcError(connect.CodeNotFound, err)
		}
		return nil, rpcError(connect.CodeInternal, err)
	}
	nodes, err := buildNodeSnapshotMap(ctx, server.db)
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
	revision, desired := desiredServiceVersion(ctx, server.cfg, service)
	detail := serviceInstanceDetailMessage(instance, nil)
	if req.GetIncludeContainers() {
		detail, err = buildServiceInstanceDetail(ctx, server.db, server.cfg, server.links, service, instance)
		if err != nil {
			return nil, err
		}
	}
	actions := instanceVersionActions(ctx, server.db, server.cfg, nodes, service, instance, serviceVersion(instance, desired))
	setInstanceVersion(detail, instance, revision, desired, actions)
	return &controllerv1.GetServiceInstanceResponse{Instance: detail}, nil
}
