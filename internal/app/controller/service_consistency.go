package controller

import (
	"context"

	"connectrpc.com/connect/v2"
	agentv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1"
	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
)

func (server *agentReportServer) ReportServiceConsistencyCheck(ctx context.Context, req *agentv1.ReportServiceConsistencyCheckRequest) (*agentv1.ReportServiceConsistencyCheckResponse, error) {
	nodeID, err := validateTaskExecutionRequest(ctx, req.GetTaskId(), req.GetExecutionId())
	if err != nil {
		return nil, err
	}
	files, compose := req.GetFiles(), req.GetCompose()
	if !store.IsValidConsistencyStatus(files.GetStatus()) || !store.IsValidConsistencyStatus(compose.GetStatus()) {
		return nil, connect.NewError(connect.CodeInvalidArgument, "files and compose require valid consistency statuses")
	}
	serviceName := ""
	if req.GetServiceDir() != "" {
		bundles := &bundleServer{db: server.db, cfg: server.cfg}
		record, params, err := bundles.serviceTask(ctx, req.GetTaskId(), req.GetExecutionId())
		if err != nil {
			return nil, err
		}
		dir, err := authorizedBundleServiceDir(server.cfg, record, params, req.GetServiceDir())
		if err != nil {
			return nil, err
		}
		service, err := repo.FindServiceAtRevision(server.cfg.RepoDir, record.RepoRevision, dir, configuredNodeIDs(server.cfg))
		if err != nil {
			return nil, rpcError(connect.CodeFailedPrecondition, err)
		}
		primaryDir, _ := cleanBundleServiceDir(params.ServiceDir)
		if dir == primaryDir && service.Name != record.ServiceName {
			return nil, connect.NewError(connect.CodePermissionDenied, "service directory does not match task service")
		}
		serviceName = service.Name
	}
	err = server.db.RecordServiceConsistencyCheck(ctx, req.GetTaskId(), req.GetExecutionId(), nodeID, serviceName,
		store.ServiceConsistencyOutcome{Status: files.GetStatus(), Reasons: files.GetReasons()},
		store.ServiceConsistencyOutcome{Status: compose.GetStatus(), Reasons: compose.GetReasons()})
	if err != nil {
		return nil, rpcError(connect.CodeFailedPrecondition, err)
	}
	return &agentv1.ReportServiceConsistencyCheckResponse{}, nil
}

func serviceConsistencyMessage(snapshot *store.ServiceConsistencyCheck) *agentv1.ServiceConsistencyCheck {
	if snapshot == nil {
		return &agentv1.ServiceConsistencyCheck{Files: &agentv1.ServiceConsistencyOutcome{Status: store.ConsistencyUnknown}, Compose: &agentv1.ServiceConsistencyOutcome{Status: store.ConsistencyUnknown}}
	}
	return &agentv1.ServiceConsistencyCheck{
		Files:     &agentv1.ServiceConsistencyOutcome{Status: snapshot.Files.Status, Reasons: snapshot.Files.Reasons},
		Compose:   &agentv1.ServiceConsistencyOutcome{Status: snapshot.Compose.Status, Reasons: snapshot.Compose.Reasons},
		CheckedAt: snapshot.CheckedAt, RepoRevision: snapshot.RepoRevision, TaskId: snapshot.TaskID,
	}
}
