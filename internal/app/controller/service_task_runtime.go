package controller

import (
	"context"

	"connectrpc.com/connect/v2"
	agentv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
)

func (server *bundleServer) GetServiceTaskRuntime(ctx context.Context, req *agentv1.GetServiceTaskRuntimeRequest) (*agentv1.GetServiceTaskRuntimeResponse, error) {
	record, params, err := server.serviceTask(ctx, req.GetAttemptId(), req.GetExecutionId())
	if err != nil {
		return nil, err
	}
	migration := record.Type == task.TypeMigrate && params.Migration != nil
	if record.Type != task.TypeBackup && record.Type != task.TypeRestore && !migration {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "runtime parameters require a backup or restore task")
	}
	if record.RepoRevision == "" {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "runtime parameters require a pinned repo revision")
	}
	response, err := serviceRuntimePayload(ctx, server.cfg, record, params)
	if err != nil {
		return nil, err
	}
	if b := response.GetBackup(); b != nil {
		guard, err := server.db.MigrationGuard(ctx, record.ServiceName, record.NodeID)
		if err != nil {
			return nil, rpcError(connect.CodeInternal, err)
		}
		b.RestartBlocked = guard != ""
	}
	return response, nil
}
