package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect/v2"

	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
)

type serviceQueryServer struct {
	db               *store.DB
	cfg              *config.ControllerConfig
	availableNodeIDs map[string]struct{}
	taskQueue        *taskQueueNotifier
	taskResults      *taskResultNotifier
	dockerQueries    *dockerQueryBroker
	repoMu           *sync.Mutex
}

func (server *serviceQueryServer) ListServices(ctx context.Context, req *controllerv1.ListServicesRequest) (*controllerv1.ListServicesResponse, error) {
	if req == nil {
		req = &controllerv1.ListServicesRequest{}
	}

	services, totalCount, err := server.db.ListDeclaredServices(ctx, req.GetRuntimeStatus(), req.GetPage(), req.GetPageSize())
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}

	response := &controllerv1.ListServicesResponse{
		Services:   make([]*controllerv1.ServiceSummary, 0, len(services)),
		TotalCount: totalCount,
	}
	for _, service := range services {
		response.Services = append(response.Services, &controllerv1.ServiceSummary{
			Name:            service.Name,
			IsDeclared:      service.IsDeclared,
			RuntimeStatus:   service.RuntimeStatus,
			UpdatedAt:       service.UpdatedAt,
			InstanceCount:   service.InstanceCount,
			RunningCount:    service.RunningCount,
			TargetNodeCount: service.TargetNodeCount,
		})
	}

	return response, nil
}

func (server *serviceQueryServer) ListServiceWorkspaces(ctx context.Context, _ *controllerv1.ListServiceWorkspacesRequest) (*controllerv1.ListServiceWorkspacesResponse, error) {
	workspaces, err := server.listServiceWorkspaceSummaries(ctx)
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
	return &controllerv1.ListServiceWorkspacesResponse{Workspaces: workspaces}, nil
}

func (server *serviceQueryServer) GetService(ctx context.Context, req *controllerv1.GetServiceRequest) (*controllerv1.GetServiceResponse, error) {
	if req == nil || req.GetServiceName() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "service_name is required")
	}
	service, err := repo.FindService(server.cfg.RepoDir, server.availableNodeIDs, req.GetServiceName())
	if err != nil {
		return nil, rpcError(connect.CodeNotFound, err)
	}
	snapshot, err := server.db.GetServiceSnapshot(ctx, service.Name)
	if err != nil {
		if errors.Is(err, store.ErrServiceNotFound) {
			return nil, rpcError(connect.CodeNotFound, err)
		}
		return nil, rpcError(connect.CodeInternal, err)
	}
	instances, err := server.db.ListServiceInstances(ctx, service.Name)
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
	snapshotByNodeID, err := buildNodeSnapshotMap(ctx, server.db)
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
	revision, desired := desiredServiceVersion(ctx, server.cfg, service)
	actions, byNode := serviceVersionActions(ctx, server.db, server.cfg, server.availableNodeIDs, snapshotByNodeID, service, instances, desired)
	response := &controllerv1.GetServiceResponse{
		Name:          service.Name,
		RuntimeStatus: snapshot.RuntimeStatus,
		UpdatedAt:     snapshot.UpdatedAt,
		Nodes:         append([]string(nil), service.TargetNodes...),
		Enabled:       service.Enabled,
		Directory:     filepath.ToSlash(mustRelativeServiceDir(server.cfg.RepoDir, service.Directory)),
		Instances:     make([]*controllerv1.ServiceInstanceDetail, 0, len(instances)),
		Actions:       actions,
	}
	for _, instance := range instances {
		detail := serviceInstanceDetailMessage(instance, nil)
		if req.GetIncludeContainers() {
			detail, err = buildServiceInstanceDetail(ctx, server.db, server.cfg, server.dockerQueries, service, instance)
			if err != nil {
				return nil, err
			}
		}
		setInstanceVersion(detail, instance, revision, desired, byNode[instance.NodeID])
		response.Instances = append(response.Instances, detail)
	}
	return response, nil
}

func (server *serviceQueryServer) GetServiceWorkspace(ctx context.Context, req *controllerv1.GetServiceWorkspaceRequest) (*controllerv1.GetServiceWorkspaceResponse, error) {
	if req == nil || strings.TrimSpace(req.GetFolder()) == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "folder is required")
	}
	workspaces, err := server.listServiceWorkspaceSummaries(ctx)
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
	folder := filepath.ToSlash(strings.TrimSpace(req.GetFolder()))
	for _, workspace := range workspaces {
		if workspace.GetFolder() == folder {
			return &controllerv1.GetServiceWorkspaceResponse{Workspace: workspace}, nil
		}
	}
	return nil, connect.Errorf(connect.CodeNotFound, "service folder %q not found", folder)
}

func (server *serviceQueryServer) listServiceWorkspaceSummaries(ctx context.Context) ([]*controllerv1.ServiceWorkspaceSummary, error) {
	if server.cfg == nil || strings.TrimSpace(server.cfg.RepoDir) == "" {
		return nil, errors.New("controller repo_dir is not configured")
	}
	entries, err := repo.ListFiles(server.cfg.RepoDir, "", false)
	if err != nil {
		return nil, err
	}
	declaredServices, _, err := server.db.ListDeclaredServices(ctx, "", 1, 10000)
	if err != nil {
		return nil, err
	}
	snapshotByNodeID, err := buildNodeSnapshotMap(ctx, server.db)
	if err != nil {
		return nil, err
	}
	declaredByName := make(map[string]store.ServiceSummary, len(declaredServices))
	for _, service := range declaredServices {
		declaredByName[service.Name] = service
	}
	workspaces := make([]*controllerv1.ServiceWorkspaceSummary, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir {
			continue
		}
		workspace, err := server.buildServiceWorkspaceSummary(ctx, entry.Path, entry.Name, declaredByName, snapshotByNodeID)
		if err != nil {
			return nil, err
		}
		workspaces = append(workspaces, workspace)
	}
	return workspaces, nil
}

func (server *serviceQueryServer) buildServiceWorkspaceSummary(ctx context.Context, folder, defaultName string, declaredByName map[string]store.ServiceSummary, snapshotByNodeID map[string]store.NodeSnapshot) (*controllerv1.ServiceWorkspaceSummary, error) {
	workspace := &controllerv1.ServiceWorkspaceSummary{
		Folder:        folder,
		DisplayName:   defaultName,
		RuntimeStatus: "uninitialized",
		Nodes:         []string{},
		Actions:       buildDisabledServiceActionCapabilities(reasonMissingServiceMeta),
	}
	metaPath := filepath.Join(server.cfg.RepoDir, filepath.FromSlash(folder), repo.MetaFileName)
	metaInfo, err := os.Stat(metaPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return workspace, nil
		}
		return nil, fmt.Errorf("stat service meta %q: %w", metaPath, err)
	}
	if metaInfo.IsDir() {
		return nil, fmt.Errorf("service meta %q must be a file", metaPath)
	}
	workspace.HasMeta = true
	workspace.Actions = buildDisabledServiceActionCapabilities(reasonServiceNotDeclared)
	meta, err := repo.LoadServiceMeta(metaPath)
	if err != nil {
		workspace.RuntimeStatus = "needs_validation"
		return workspace, nil //nolint:nilerr
	}
	serviceName := strings.TrimSpace(meta.Name)
	if serviceName != "" {
		workspace.DisplayName = serviceName
		workspace.ServiceName = serviceName
	}
	workspace.Nodes = normalizeWorkspaceNodeIDs(meta.Nodes)
	workspace.Enabled = meta.Enabled == nil || *meta.Enabled
	service, err := repo.LoadServiceFromMetaPath(metaPath, server.availableNodeIDs)
	if err != nil {
		workspace.RuntimeStatus = "needs_validation"
		return workspace, nil //nolint:nilerr
	}

	declared, ok := declaredByName[workspace.ServiceName]
	if !ok {
		workspace.RuntimeStatus = "needs_validation"
		workspace.Actions = buildDisabledServiceActionCapabilities(reasonServiceNotDeclared)
		return workspace, nil
	}
	instances, err := server.db.ListServiceInstances(ctx, service.Name)
	if err != nil {
		return nil, err
	}
	_, desired := desiredServiceVersion(ctx, server.cfg, service)
	workspace.Actions, _ = serviceVersionActions(ctx, server.db, server.cfg, server.availableNodeIDs, snapshotByNodeID, service, instances, desired)
	workspace.IsDeclared = true
	workspace.RuntimeStatus = declared.RuntimeStatus
	workspace.UpdatedAt = declared.UpdatedAt
	return workspace, nil
}

func normalizeWorkspaceNodeIDs(nodeIDs []string) []string {
	normalized := make([]string, 0, len(nodeIDs))
	for _, nodeID := range nodeIDs {
		nodeID = strings.TrimSpace(nodeID)
		if nodeID == "" {
			continue
		}
		normalized = append(normalized, nodeID)
	}
	return normalized
}

func (server *serviceQueryServer) GetServiceImageUpdateChecks(ctx context.Context, req *controllerv1.GetServiceImageUpdateChecksRequest) (*controllerv1.GetServiceImageUpdateChecksResponse, error) {
	if req == nil || req.GetServiceName() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "service_name is required")
	}
	nodeID := req.GetNodeId()
	if nodeID == "" {
		service, err := repo.FindService(server.cfg.RepoDir, server.availableNodeIDs, req.GetServiceName())
		if err != nil {
			return nil, rpcError(connect.CodeNotFound, err)
		}
		if len(service.TargetNodes) == 0 {
			return nil, connect.Errorf(connect.CodeFailedPrecondition, "service %q does not have any target nodes", service.Name)
		}
		nodeID = service.TargetNodes[0]
	}
	checks, err := server.db.LatestServiceImageUpdateChecks(ctx, req.GetServiceName(), nodeID)
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
	response := &controllerv1.GetServiceImageUpdateChecksResponse{Checks: make([]*controllerv1.ServiceImageUpdateCheckSummary, 0, len(checks))}
	for _, check := range checks {
		var candidateTags []string
		if check.CandidateTagsJSON != "" {
			_ = json.Unmarshal([]byte(check.CandidateTagsJSON), &candidateTags)
		}
		checkedAt := ""
		if !check.CheckedAt.IsZero() {
			checkedAt = check.CheckedAt.UTC().Format(time.RFC3339)
		}
		response.Checks = append(response.Checks, &controllerv1.ServiceImageUpdateCheckSummary{
			ServiceName:     check.ServiceName,
			NodeId:          check.NodeID,
			ImageName:       check.ImageName,
			ImageRef:        check.ImageRef,
			PolicyType:      check.PolicyType,
			CurrentValue:    check.CurrentValue,
			CurrentTag:      check.CurrentTag,
			CurrentDigest:   check.CurrentDigest,
			CandidateTag:    check.CandidateTag,
			CandidateDigest: check.CandidateDigest,
			CandidateTags:   candidateTags,
			UpdateAvailable: check.UpdateAvailable,
			CheckStatus:     check.CheckStatus,
			ErrorSummary:    check.ErrorSummary,
			CheckedAt:       checkedAt,
		})
	}
	return response, nil
}
