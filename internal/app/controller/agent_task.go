package controller

import (
	"context"
	"errors"
	"time"

	"connectrpc.com/connect/v2"

	agentv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1"
	"forgejo.alexma.top/alexma233/composia/internal/core/backup"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type agentTaskServer struct {
	db            *store.DB
	taskQueue     *taskQueueNotifier
	dockerQueries *dockerQueryBroker
	maxWait       time.Duration
	retryInterval time.Duration
}

func (server *agentTaskServer) PullNextExecution(ctx context.Context, req *agentv1.PullNextExecutionRequest) (*agentv1.PullNextExecutionResponse, error) {
	if req.GetNodeId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "node_id is required")
	}
	if req.GetExecutionProtocol() != task.ExecutionProtocol {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "upgrade the agent to support task execution protocol 5")
	}
	authenticatedNodeID, ok := rpcutil.BearerSubject(ctx)
	if !ok || authenticatedNodeID != req.GetNodeId() {
		return nil, connect.NewError(connect.CodeUnauthenticated, "node_id does not match bearer token")
	}

	waitCh := server.taskQueue.Subscribe()
	defer server.taskQueue.Unsubscribe(waitCh)
	deadline := time.Now().Add(server.longPollMaxWait())

	for {
		now := time.Now().UTC()
		record, err := server.db.ClaimNextPendingTaskForNode(ctx, req.GetNodeId(), now, now.Add(taskExecutionLease))
		if err == nil {
			params, err := taskParams(record.ParamsJSON)
			if err != nil {
				return nil, rpcError(connect.CodeInternal, err)
			}
			if err := validateServiceTaskVersion(ctx, server.db, record, params); err != nil {
				var failErr error
				if plan := params.Restore; record.Type == task.TypeRestore && plan != nil && (plan.Action == backup.ActionConfirm || plan.Action == backup.ActionRollback) {
					failErr = server.db.DeferRestore(ctx, record, err.Error())
				} else {
					failErr = server.db.CompleteTask(ctx, record.TaskID, task.StatusFailed, now, err.Error())
				}
				if failErr != nil {
					return nil, rpcError(connect.CodeInternal, failErr)
				}
				server.taskQueue.Notify()
				continue
			}
			logControllerAssignedTask(record)
			response := &agentv1.PullNextExecutionResponse{
				Offer: &agentv1.ExecutionOffer{
					OperationId: record.OperationID, Round: record.Round, ParentAttemptId: record.ParentTaskID, ParentStep: protoAgentStep(record.ParentStep),
					AttemptId:      record.TaskID,
					Type:           protoAgentTaskType(record.Type),
					ServiceName:    record.ServiceName,
					NodeId:         record.NodeID,
					RepoRevision:   record.RepoRevision,
					ServiceDir:     params.ServiceDir,
					DataNames:      params.DataNames,
					ParamsJson:     record.ParamsJSON,
					ExecutionId:    record.ExecutionID,
					LeaseExpiresAt: timestamppb.New(*record.LeaseExpiresAt),
				},
			}
			return response, nil
		}
		if !errors.Is(err, store.ErrNoPendingTask) {
			return nil, rpcError(connect.CodeInternal, err)
		}

		remaining := time.Until(deadline)
		if remaining <= 0 {
			return &agentv1.PullNextExecutionResponse{}, nil
		}
		waitFor := minDuration(remaining, server.longPollRetryInterval())
		timer := time.NewTimer(waitFor)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-waitCh:
			timer.Stop()
		case <-timer.C:
		}
	}
}

func (server *agentTaskServer) AcknowledgeExecution(ctx context.Context, req *agentv1.AcknowledgeExecutionRequest) (*agentv1.AcknowledgeExecutionResponse, error) {
	_, err := validateTaskExecutionRequest(ctx, req.GetAttemptId(), req.GetExecutionId())
	if err != nil {
		return nil, err
	}
	if err := ensureTaskNodeMatch(ctx, server.db, req.GetAttemptId()); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	expiresAt := now.Add(taskExecutionLease)
	if err := server.db.AcknowledgeTaskExecution(ctx, req.GetAttemptId(), req.GetExecutionId(), now, expiresAt); err != nil {
		return nil, executionError(err)
	}
	return &agentv1.AcknowledgeExecutionResponse{LeaseExpiresAt: timestamppb.New(expiresAt)}, nil
}

func (server *agentTaskServer) RenewExecutionLease(ctx context.Context, req *agentv1.RenewExecutionLeaseRequest) (*agentv1.RenewExecutionLeaseResponse, error) {
	_, err := validateTaskExecutionRequest(ctx, req.GetAttemptId(), req.GetExecutionId())
	if err != nil {
		return nil, err
	}
	if err := ensureTaskNodeMatch(ctx, server.db, req.GetAttemptId()); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	expiresAt := now.Add(taskExecutionLease)
	if err := server.db.RenewTaskExecution(ctx, req.GetAttemptId(), req.GetExecutionId(), now, expiresAt); err != nil {
		return nil, executionError(err)
	}
	return &agentv1.RenewExecutionLeaseResponse{LeaseExpiresAt: timestamppb.New(expiresAt)}, nil
}

func executionError(err error) error {
	if errors.Is(err, store.ErrTaskExecutionMismatch) {
		return rpcError(connect.CodeFailedPrecondition, err)
	}
	if errors.Is(err, store.ErrTaskNotFound) {
		return rpcError(connect.CodeNotFound, err)
	}
	return rpcError(connect.CodeInternal, err)
}

func validateTaskExecutionRequest(ctx context.Context, taskID, executionID string) (string, error) {
	if taskID == "" || executionID == "" {
		return "", connect.NewError(connect.CodeInvalidArgument, "attempt_id and execution_id are required")
	}
	nodeID, ok := rpcutil.BearerSubject(ctx)
	if !ok || nodeID == "" {
		return "", connect.NewError(connect.CodeUnauthenticated, "missing bearer subject")
	}
	return nodeID, nil
}

func (server *agentTaskServer) longPollMaxWait() time.Duration {
	if server.maxWait > 0 {
		return server.maxWait
	}
	return pullNextTaskMaxWait
}

func (server *agentTaskServer) longPollRetryInterval() time.Duration {
	if server.retryInterval > 0 {
		return server.retryInterval
	}
	return pullNextTaskRetryWait
}
