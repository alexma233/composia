package controller

import (
	"context"

	"connectrpc.com/connect/v2"
	agentv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1"
	"forgejo.alexma.top/alexma233/composia/internal/core/backup"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
)

func (server *agentReportServer) ReportServiceConsistencyCheck(ctx context.Context, req *agentv1.ReportServiceConsistencyCheckRequest) (*agentv1.ReportServiceConsistencyCheckResponse, error) {
	nodeID, err := validateTaskExecutionRequest(ctx, req.GetAttemptId(), req.GetExecutionId())
	if err != nil {
		return nil, err
	}
	files, compose := req.GetFiles(), req.GetCompose()
	if !store.IsValidConsistencyStatus(files.GetStatus()) || !store.IsValidConsistencyStatus(compose.GetStatus()) {
		return nil, connect.NewError(connect.CodeInvalidArgument, "files and compose require valid consistency statuses")
	}
	serviceName, revision := "", ""
	if req.GetServiceDir() != "" {
		bundles := &bundleServer{db: server.db, cfg: server.cfg}
		record, params, err := bundles.serviceTask(ctx, req.GetAttemptId(), req.GetExecutionId())
		if err != nil {
			return nil, err
		}
		previous := false
		if plan := params.Restore; plan != nil {
			dir, err := authorizedBundleServiceDir(record, params, req.GetServiceDir())
			if err != nil {
				return nil, err
			}
			if dir == params.RusticDir {
				// Verification can outlive an identical redeploy of the Rustic provider.
				provider, err := server.db.AppliedRusticInstance(ctx, nodeID)
				if err != nil {
					return nil, rpcError(connect.CodeFailedPrecondition, err)
				}
				if provider.AppliedFingerprint != params.RusticFingerprint || provider.AppliedServiceDir != dir {
					return nil, rpcError(connect.CodeFailedPrecondition, store.ErrAppliedVersionChanged)
				}
				params.RusticRevision = provider.AppliedRevision
			} else {
				previous = (plan.Action == backup.ActionApply || plan.Action == backup.ActionMigration) && plan.Progress.Phase == "" && plan.PreviousRevision != ""
			}
		}
		version, err := taskServiceRevision(ctx, server.cfg, record, params, req.GetServiceDir(), previous)
		if err != nil {
			return nil, err
		}
		serviceName, revision = version.Name, version.Commit
	}
	err = server.db.RecordServiceConsistencyCheck(ctx, req.GetAttemptId(), req.GetExecutionId(), nodeID, serviceName, revision,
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
		CheckedAt: snapshot.CheckedAt, RepoRevision: snapshot.RepoRevision, AttemptId: snapshot.TaskID,
	}
}
