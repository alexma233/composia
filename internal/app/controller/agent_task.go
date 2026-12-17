package controller

import (
	"context"
	"errors"
	"fmt"
	"strings"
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
	maxWait       time.Duration
	retryInterval time.Duration
}

func (server *agentTaskServer) PullNextExecution(ctx context.Context, req *agentv1.PullNextExecutionRequest) (*agentv1.PullNextExecutionResponse, error) {
	if req.GetNodeId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "node_id is required")
	}
	if req.GetExecutionProtocol() != task.ExecutionProtocol {
		return nil, connect.Errorf(connect.CodeFailedPrecondition, "upgrade the agent to support task execution protocol %d", task.ExecutionProtocol)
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
			params := record.Plan
			var offer *agentv1.ExecutionOffer
			if err = validateServiceTaskVersion(ctx, server.db, record, params); err == nil {
				offer, err = executionOffer(record)
			}
			if err != nil {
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
			return &agentv1.PullNextExecutionResponse{Offer: offer}, nil
		}
		if !errors.Is(err, store.ErrNoPendingTask) {
			return nil, rpcError(connect.CodeInternal, err)
		}

		remaining := time.Until(deadline)
		if remaining <= 0 {
			return &agentv1.PullNextExecutionResponse{}, nil
		}
		waitFor := min(remaining, server.longPollRetryInterval())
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

var protoPruneTarget = rpcutil.EnumEncoder[string, agentv1.PruneTarget](agentv1.PruneTarget_name)

// Grants never carry the Controller's preparation plan or the service runtime.
func executionOffer(record task.Attempt) (*agentv1.ExecutionOffer, error) {
	p := record.Plan
	offer := &agentv1.ExecutionOffer{
		OperationId: record.OperationID, Round: record.Round, ParentAttemptId: record.ParentTaskID, ParentStep: protoTaskStepName(record.ParentStep),
		AttemptId: record.TaskID, ExecutionId: record.ExecutionID, LeaseExpiresAt: timestamppb.New(*record.LeaseExpiresAt),
		Type: protoAgentTaskType(record.Type), ServiceName: record.ServiceName, NodeId: record.NodeID, RepoRevision: record.RepoRevision,
	}
	if p.Migration != nil {
		if err := setMigrationCommand(offer, record, p); err != nil {
			return nil, err
		}
		return offer, nil
	}
	switch record.Type {
	case task.TypeDeploy, task.TypeUpdate:
		offer.Command = &agentv1.ExecutionOffer_Install{Install: &agentv1.InstallCommand{ServiceDir: p.ServiceDir, ComposeRecreateMode: p.ComposeRecreateMode, CaddyReloadDir: p.CaddyReloadDir}}
	case task.TypeStop:
		offer.Command = &agentv1.ExecutionOffer_Stop{Stop: &agentv1.StopCommand{ServiceDir: p.ServiceDir, Project: p.StopProject, CaddyReloadDir: p.CaddyReloadDir}}
	case task.TypeRestart:
		offer.Command = &agentv1.ExecutionOffer_Restart{Restart: &agentv1.ServiceDirectory{ServiceDir: p.ServiceDir}}
	case task.TypeBackup:
		offer.Command = &agentv1.ExecutionOffer_Backup{Backup: &agentv1.BackupCommand{ServiceDir: p.ServiceDir, RusticRevision: p.RusticRevision, DataNames: p.DataNames}}
	case task.TypeRestore:
		offer.Command = &agentv1.ExecutionOffer_Restore{Restore: &agentv1.RestoreCommand{ServiceDir: p.ServiceDir, RusticRevision: p.RusticRevision}}
	case task.TypeImageCheck:
		offer.Command = &agentv1.ExecutionOffer_ImageCheck{ImageCheck: imageCheckCommand(record.NodeID, p)}
	case task.TypeCaddySync:
		dirs := p.ServiceDirs
		if len(dirs) == 0 && p.ServiceDir != "" {
			dirs = []string{p.ServiceDir}
		}
		offer.Command = &agentv1.ExecutionOffer_CaddySync{CaddySync: &agentv1.CaddySyncCommand{ServiceDirs: dirs, FullRebuild: p.FullRebuild}}
	case task.TypeCaddyReload:
		offer.Command = &agentv1.ExecutionOffer_CaddyReload{CaddyReload: &agentv1.ServiceDirectory{ServiceDir: p.ServiceDir}}
	case task.TypeRusticInit, task.TypeRusticPrune, task.TypeRusticForget:
		cmd := &agentv1.RusticCommand{ServiceDir: p.ServiceDir}
		if record.Type == task.TypeRusticForget {
			cmd.ServiceName, cmd.DataName, cmd.RepoWide = p.ServiceName, p.DataName, p.RepoWide
		}
		offer.Command = &agentv1.ExecutionOffer_Rustic{Rustic: cmd}
	case task.TypePrune:
		target := protoPruneTarget(p.PruneTarget)
		if target == 0 {
			return nil, fmt.Errorf("unknown prune target: %q", p.PruneTarget)
		}
		offer.Command = &agentv1.ExecutionOffer_Prune{Prune: &agentv1.PruneCommand{Target: target}}
	case task.TypeDockerStart, task.TypeDockerStop, task.TypeDockerRestart, task.TypeDockerRemoveContainer, task.TypeDockerRemoveNetwork, task.TypeDockerRemoveVolume, task.TypeDockerRemoveImage:
		mutation := p.DockerMutation
		if mutation.ID == "" {
			return nil, errors.New("docker task id is required")
		}
		cmd := &agentv1.DockerMutationCommand{Id: mutation.ID}
		if record.Type == task.TypeDockerRemoveContainer || record.Type == task.TypeDockerRemoveImage {
			cmd.Force = mutation.Force
			cmd.RemoveVolumes = record.Type == task.TypeDockerRemoveContainer && mutation.RemoveVolumes
		}
		offer.Command = &agentv1.ExecutionOffer_Docker{Docker: cmd}
	default:
		return nil, fmt.Errorf("task type %s has no agent command", record.Type)
	}
	return offer, nil
}

func imageCheckCommand(node string, p task.Plan) *agentv1.ImageCheckCommand {
	cmd := &agentv1.ImageCheckCommand{ServiceDir: p.ServiceDir}
	if len(p.DiscoveryNodes) != 0 {
		discover := strings.TrimSpace(p.DiscoveryNodes[0]) == node
		cmd.Discover = &discover
		if !discover {
			return cmd
		}
	}
	cmd.ImageNames, cmd.SemverAllow = p.ImageNames, p.SemverAllow
	cmd.Candidates = make(map[string]*agentv1.ImageCandidates)
	for image, tags := range p.ForgeCandidates {
		cmd.Candidates[image] = &agentv1.ImageCandidates{Merged: tags}
	}
	for image, bySource := range p.ForgeCandidateSources {
		candidates := &agentv1.ImageCandidates{Merged: p.ForgeCandidates[image], BySource: make(map[string]*agentv1.ImageTags)}
		for source, tags := range bySource {
			candidates.BySource[source] = &agentv1.ImageTags{Tags: tags}
		}
		cmd.Candidates[image] = candidates
	}
	return cmd
}

func setMigrationCommand(offer *agentv1.ExecutionOffer, record task.Attempt, p task.Plan) error {
	m := p.Migration
	if record.ParentTaskID == "" || record.ParentStep != task.StepName(m.Step) || offer.ParentStep == 0 {
		return errors.New("migration requires a delegated step")
	}
	// The agent derives its role from the delegated action, not the full topology.
	source := record.NodeID == p.SourceNodeID
	if !source && record.NodeID != p.TargetNodeID {
		return errors.New("migration task is assigned to an unrelated node")
	}
	if record.Type != task.TypeCaddySync {
		onSource := record.ParentStep == task.StepInit || record.ParentStep == task.StepComposeDown || record.ParentStep == task.StepBackup || record.Type == task.TypeRestart
		if source != onSource {
			return errors.New("migration task is assigned to the wrong node")
		}
	}
	checks := &agentv1.MigrationChecks{CaddyReloadDir: p.CaddyReloadDir}
	switch record.Type {
	case task.TypeRestore:
		offer.Command = &agentv1.ExecutionOffer_Restore{Restore: &agentv1.RestoreCommand{ServiceDir: p.ServiceDir, RusticRevision: p.RusticRevision, MigrationRepositoryId: m.Source.RepositoryID}}
		return nil
	case task.TypeBackup:
		offer.Command = &agentv1.ExecutionOffer_Backup{Backup: &agentv1.BackupCommand{ServiceDir: p.ServiceDir, RusticRevision: p.RusticRevision, DataNames: p.DataNames, Migration: checks}}
	case task.TypeMigrate, task.TypeStop, task.TypeRestart, task.TypeDeploy, task.TypeCaddySync:
		offer.Command = &agentv1.ExecutionOffer_Migration{Migration: &agentv1.MigrationCommand{ServiceDir: p.ServiceDir, RusticRevision: p.RusticRevision, Checks: checks}}
		if record.Type == task.TypeCaddySync {
			return nil
		}
	default:
		return fmt.Errorf("invalid migration task type %s", record.Type)
	}
	for _, item := range m.Items {
		checks.Items = append(checks.Items, &agentv1.MigrationItem{Name: item.Name, Strategy: item.Strategy, Include: item.Include})
	}
	if source {
		switch record.Type {
		case task.TypeStop:
			checks.Source = &agentv1.MigrationEvidence{WasRunning: m.Source.WasRunning, RepositoryId: m.Source.RepositoryID, VolumeBytes: m.Source.VolumeBytes, Digest: m.Source.Digest}
		case task.TypeBackup:
			checks.Source = &agentv1.MigrationEvidence{RepositoryId: m.Source.RepositoryID, Digest: m.Source.Digest}
		case task.TypeRestart:
			checks.Source = &agentv1.MigrationEvidence{Digest: m.Source.Digest}
		default:
			// Source preflight produces the initial evidence.
		}
	} else {
		checks.PreviousRevision, checks.TargetDigest = m.PreviousRevision, m.TargetDigest
		checks.VerifyReady, checks.Resume = m.VerifyReady, m.Resume
		if record.Type == task.TypeMigrate && !m.VerifyReady && !m.Resume {
			checks.Source = &agentv1.MigrationEvidence{RepositoryId: m.Source.RepositoryID, VolumeBytes: m.Source.VolumeBytes}
		}
	}
	return nil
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
