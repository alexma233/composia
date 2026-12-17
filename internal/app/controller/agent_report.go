package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/distribution/reference"

	agentv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1"
	appnotify "forgejo.alexma.top/alexma233/composia/internal/app/notify"
	"forgejo.alexma.top/alexma233/composia/internal/core/backup"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	corenotify "forgejo.alexma.top/alexma233/composia/internal/core/notify"
	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type agentReportServer struct {
	db               *store.DB
	cfg              *config.ControllerConfig
	availableNodeIDs map[string]struct{}
	taskQueue        *taskQueueNotifier
	notifier         *appnotify.Notifier
}

func (server *agentReportServer) Heartbeat(ctx context.Context, req *agentv1.HeartbeatRequest) (*agentv1.HeartbeatResponse, error) {
	if req.GetNodeId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "node_id is required")
	}
	if req.GetRuntime() == nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "runtime is required")
	}

	authenticatedNodeID, ok := rpcutil.BearerSubject(ctx)
	if !ok || authenticatedNodeID != req.GetNodeId() {
		return nil, connect.NewError(connect.CodeUnauthenticated, "node_id does not match bearer token")
	}
	previousSnapshot, hadPreviousSnapshot := snapshotIfExists(ctx, server.db, req.GetNodeId())

	heartbeatAt := time.Now().UTC()

	err := server.db.RecordHeartbeat(ctx, store.NodeHeartbeat{
		NodeID:              req.GetNodeId(),
		HeartbeatAt:         heartbeatAt,
		AgentVersion:        req.GetAgentVersion(),
		DockerServerVersion: req.GetRuntime().GetDockerServerVersion(),
		DiskTotalBytes:      req.GetRuntime().GetDiskTotalBytes(),
		DiskFreeBytes:       req.GetRuntime().GetDiskFreeBytes(),
	})
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
	if hadPreviousSnapshot && !previousSnapshot.IsOnline && previousSnapshot.LastHeartbeat != "" {
		dispatchNodeNotification(server.notifier, corenotify.EventNodeOnline, store.NodeSnapshot{NodeID: req.GetNodeId(), IsOnline: true, LastHeartbeat: heartbeatAt.Format(time.RFC3339)})
	}

	return &agentv1.HeartbeatResponse{ReceivedAt: timestamppb.Now()}, nil
}

func (server *agentReportServer) ReportDockerStats(ctx context.Context, req *agentv1.ReportDockerStatsRequest) (*agentv1.ReportDockerStatsResponse, error) {
	if req.GetNodeId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "node_id is required")
	}
	if req.GetStats() == nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "stats is required")
	}

	authenticatedNodeID, ok := rpcutil.BearerSubject(ctx)
	if !ok || authenticatedNodeID != req.GetNodeId() {
		return nil, connect.NewError(connect.CodeUnauthenticated, "node_id does not match bearer token")
	}

	stats := req.GetStats()
	err := server.db.RecordDockerStats(ctx, store.DockerStats{
		NodeID:              req.GetNodeId(),
		ContainersTotal:     stats.GetContainersTotal(),
		ContainersRunning:   stats.GetContainersRunning(),
		ContainersStopped:   stats.GetContainersStopped(),
		ContainersPaused:    stats.GetContainersPaused(),
		Images:              stats.GetImages(),
		Networks:            stats.GetNetworks(),
		Volumes:             stats.GetVolumes(),
		VolumesSizeBytes:    stats.GetVolumesSizeBytes(),
		DisksUsageBytes:     stats.GetDisksUsageBytes(),
		DockerServerVersion: stats.GetDockerServerVersion(),
		ReportedAt:          time.Now().UTC(),
	})
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}

	return &agentv1.ReportDockerStatsResponse{}, nil
}

func (server *agentReportServer) ReportExecution(ctx context.Context, req *agentv1.ReportExecutionRequest) (*agentv1.ReportExecutionResponse, error) {
	if req.GetAttemptId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "attempt_id is required")
	}
	status, ok := taskStatusFromProto(req.GetStatus())
	if !ok || !status.Terminal() {
		return nil, connect.NewError(connect.CodeInvalidArgument, "status must be a terminal task status")
	}
	if err := ensureTaskNodeMatch(ctx, server.db, req.GetAttemptId()); err != nil {
		return nil, err
	}
	finishedAt := time.Now().UTC()
	if err := server.db.CompleteTaskExecution(ctx, req.GetAttemptId(), req.GetExecutionId(), status, finishedAt, req.GetErrorSummary()); err != nil {
		if errors.Is(err, store.ErrTaskExecutionMismatch) || errors.Is(err, store.ErrTaskExecutionConflict) {
			return nil, rpcError(connect.CodeFailedPrecondition, err)
		}
		return nil, rpcError(connect.CodeInternal, err)
	}
	logControllerReceivedTaskState(ctx, server.db, req.GetAttemptId(), status, req.GetErrorSummary())
	server.taskQueue.Notify()
	return &agentv1.ReportExecutionResponse{}, nil
}

func (server *agentReportServer) ensureCurrentTaskExecution(ctx context.Context, taskID, executionID string) error {
	nodeID, ok := rpcutil.BearerSubject(ctx)
	if !ok || nodeID == "" {
		return connect.NewError(connect.CodeUnauthenticated, "missing bearer subject")
	}
	if _, err := server.db.ValidateTaskExecution(ctx, taskID, executionID, nodeID); err != nil {
		return executionError(err)
	}
	return nil
}

func (server *agentReportServer) ReportStep(ctx context.Context, req *agentv1.ReportStepRequest) (*agentv1.ReportStepResponse, error) {
	if req.GetAttemptId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "attempt_id is required")
	}
	stepName, ok := taskStepNameFromProto(req.GetStepName())
	if !ok {
		return nil, connect.NewError(connect.CodeInvalidArgument, "step_name is required")
	}
	status, ok := taskStatusFromProto(req.GetStatus())
	if !ok {
		return nil, connect.NewError(connect.CodeInvalidArgument, "status is required")
	}
	if err := ensureTaskNodeMatch(ctx, server.db, req.GetAttemptId()); err != nil {
		return nil, err
	}
	node, ok := rpcutil.BearerSubject(ctx)
	if !ok || node == "" {
		return nil, connect.NewError(connect.CodeUnauthenticated, "missing bearer subject")
	}
	record, err := server.db.ValidateTaskExecution(ctx, req.AttemptId, req.ExecutionId, node)
	if err != nil {
		return nil, rpcError(connect.CodeFailedPrecondition, err)
	}
	if status == task.StatusRunning && req.DockerProject != nil {
		if stepName != task.StepDockerStart && stepName != task.StepDockerRestart {
			return nil, connect.NewError(connect.CodeInvalidArgument, "expected a Docker startup step")
		}
		if err := server.db.AuthorizeContainerStartup(ctx, req.AttemptId, req.ExecutionId, node, req.GetDockerProject()); err != nil {
			return nil, rpcError(connect.CodeFailedPrecondition, err)
		}
		return &agentv1.ReportStepResponse{}, nil
	}
	mutating := stepName == task.StepComposeUp || stepName == task.StepComposeDown || stepName == task.StepCaddySync || req.BeforeInstall || req.GetRestoreProgress().GetPhase() == backup.PhaseCutover
	if status == task.StatusRunning && record.ParentTaskID != "" && mutating && req.MigrationEvidence == nil {
		if err := server.authorizeMigrationStep(ctx, record, stepName); err != nil {
			return nil, rpcError(connect.CodeFailedPrecondition, err)
		}
	}
	if e := req.GetMigrationEvidence(); e != nil {
		if req.GetBeforeInstall() || req.GetRestoreProgress() != nil || status != task.StatusRunning {
			return nil, connect.NewError(connect.CodeInvalidArgument, "invalid migration checkpoint")
		}
		if err := server.db.RecordMigrationEvidence(ctx, req.AttemptId, req.ExecutionId, node, backup.MigrationEvidence{WasRunning: e.WasRunning, VolumeBytes: e.VolumeBytes, RepositoryID: e.RepositoryId, Digest: e.Digest}); err != nil {
			return nil, rpcError(connect.CodeFailedPrecondition, err)
		}
		return &agentv1.ReportStepResponse{}, nil
	}
	if progress := req.GetRestoreProgress(); progress != nil {
		if req.GetBeforeInstall() || stepName != task.StepRestore || status != task.StatusRunning {
			return nil, connect.NewError(connect.CodeInvalidArgument, "restore checkpoints require a running restore step")
		}
		checkpoint := backup.RestoreProgress{Sequence: progress.Sequence, Phase: progress.Phase, WasRunning: progress.WasRunning, ExistingVolumes: progress.ExistingVolumes, Targets: progress.Targets, RollbackRefs: progress.RollbackRefs}
		if err := server.db.RecordRestoreProgress(ctx, req.AttemptId, req.ExecutionId, node, checkpoint); err != nil {
			return nil, rpcError(connect.CodeFailedPrecondition, err)
		}
		return &agentv1.ReportStepResponse{}, nil
	}
	if req.GetBeforeInstall() {
		if stepName != task.StepRender || status != task.StatusRunning {
			return nil, connect.NewError(connect.CodeInvalidArgument, "installation requires a running render step")
		}
		if err := server.db.BeginServiceInstall(ctx, req.GetAttemptId(), req.GetExecutionId(), node); err != nil {
			return nil, rpcError(connect.CodeFailedPrecondition, err)
		}
		return &agentv1.ReportStepResponse{}, nil
	}

	step := task.Step{
		ExecutionID: req.GetExecutionId(),
		TaskID:      req.GetAttemptId(),
		StepName:    stepName,
		Status:      status,
		StartedAt:   protoTime(req.GetStartedAt()),
		FinishedAt:  protoTime(req.GetFinishedAt()),
	}
	if record.Type == task.TypeRestore && record.ParentTaskID == "" && (stepName == task.StepRender || stepName == task.StepRestore) {
		params := record.Plan
		// Confirmation and rollback share the task ID, not the original execution's terminal steps.
		// Their progress belongs to the restore journal and the awaiting_confirmation step.
		if plan := params.Restore; plan != nil && (plan.Action == backup.ActionConfirm || plan.Action == backup.ActionRollback) {
			logControllerReceivedTaskStepState(ctx, server.db, step)
			return &agentv1.ReportStepResponse{}, nil
		}
	}
	if err := server.db.UpsertTaskStep(ctx, step); err != nil {
		if errors.Is(err, store.ErrTaskExecutionMismatch) {
			return nil, rpcError(connect.CodeFailedPrecondition, err)
		}
		return nil, rpcError(connect.CodeInternal, err)
	}
	logControllerReceivedTaskStepState(ctx, server.db, step)
	return &agentv1.ReportStepResponse{}, nil
}

func (server *agentReportServer) ReportBackupResult(ctx context.Context, req *agentv1.ReportBackupResultRequest) (*agentv1.ReportBackupResultResponse, error) {
	if req.GetAttemptId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "attempt_id is required")
	}
	if req.GetDataName() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "data_name is required")
	}
	if req.GetStatus() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "status is required")
	}
	if err := ensureTaskNodeMatch(ctx, server.db, req.GetAttemptId()); err != nil {
		return nil, err
	}
	if err := server.ensureCurrentTaskExecution(ctx, req.GetAttemptId(), req.GetExecutionId()); err != nil {
		return nil, err
	}
	taskDetail, err := server.db.GetTask(ctx, req.GetAttemptId())
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
	if taskDetail.Record.Type != task.TypeBackup {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "task is not a backup task")
	}
	params := taskDetail.Record.Plan
	if !slices.Contains(params.DataNames, req.GetDataName()) {
		return nil, connect.NewError(connect.CodeInvalidArgument, "data_name is not selected by the backup task")
	}
	if req.GetServiceName() != "" && req.GetServiceName() != taskDetail.Record.ServiceName {
		return nil, connect.NewError(connect.CodeInvalidArgument, "service_name does not match task")
	}
	if req.GetStatus() != string(task.StatusSucceeded) && req.GetStatus() != string(task.StatusFailed) {
		return nil, connect.NewError(connect.CodeInvalidArgument, "backup status must be succeeded or failed")
	}
	if req.GetStatus() == string(task.StatusSucceeded) && req.GetArtifactRef() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "artifact_ref is required for a successful backup")
	}
	startedAt, finishedAt, err := backupResultTimes(req.GetStartedAt(), req.GetFinishedAt())
	if err != nil {
		return nil, rpcError(connect.CodeInvalidArgument, err)
	}
	if taskDetail.Record.RepoRevision == "" || taskDetail.Record.RepoRevision != params.AppliedRevision || params.Fingerprint == "" || params.Fingerprint != params.AppliedFingerprint || params.ServiceDir == "" {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "backup task has no pinned applied configuration")
	}
	backupDetail := store.BackupDetail{
		SourceRevision: params.AppliedRevision, SourceFingerprint: params.AppliedFingerprint, SourceDir: params.ServiceDir,
		BackupID:     req.GetAttemptId() + ":" + req.GetDataName(),
		TaskID:       req.GetAttemptId(),
		ServiceName:  taskDetail.Record.ServiceName,
		NodeID:       taskDetail.Record.NodeID,
		DataName:     req.GetDataName(),
		Status:       req.GetStatus(),
		StartedAt:    startedAt,
		FinishedAt:   finishedAt,
		ArtifactRef:  req.GetArtifactRef(),
		ErrorSummary: req.GetErrorSummary(),
	}
	_, err = server.db.InsertBackupResult(ctx, backupDetail)
	if errors.Is(err, store.ErrBackupResultConflict) {
		return nil, rpcError(connect.CodeAlreadyExists, err)
	}
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
	return &agentv1.ReportBackupResultResponse{}, nil
}

func backupResultTimes(startedAt, finishedAt *timestamppb.Timestamp) (string, string, error) {
	if startedAt == nil || finishedAt == nil {
		return "", "", errors.New("started_at and finished_at are required")
	}
	if err := startedAt.CheckValid(); err != nil {
		return "", "", fmt.Errorf("started_at is invalid: %w", err)
	}
	if err := finishedAt.CheckValid(); err != nil {
		return "", "", fmt.Errorf("finished_at is invalid: %w", err)
	}
	started := startedAt.AsTime().UTC()
	finished := finishedAt.AsTime().UTC()
	if finished.Before(started) {
		return "", "", errors.New("finished_at must not be before started_at")
	}
	return started.Format(time.RFC3339Nano), finished.Format(time.RFC3339Nano), nil
}

func (server *agentReportServer) ReportServiceInstanceStatus(ctx context.Context, req *agentv1.ReportServiceInstanceStatusRequest) (*agentv1.ReportServiceInstanceStatusResponse, error) {
	if req.GetServiceName() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "service_name is required")
	}
	if req.GetNodeId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "node_id is required")
	}
	if !store.IsValidServiceRuntimeStatus(req.GetRuntimeStatus()) {
		return nil, connect.Errorf(connect.CodeInvalidArgument, "invalid runtime_status %q", req.GetRuntimeStatus())
	}

	authenticatedNodeID, ok := rpcutil.BearerSubject(ctx)
	if !ok || authenticatedNodeID != req.GetNodeId() {
		return nil, connect.NewError(connect.CodeUnauthenticated, "node_id does not match bearer token")
	}
	if req.GetAttemptId() == "" || req.GetExecutionId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "attempt_id and execution_id are required")
	}
	if err := server.db.ReportExecutionRuntime(ctx, req.AttemptId, req.ExecutionId, req.ServiceName, authenticatedNodeID, req.RuntimeStatus, time.Now().UTC()); err != nil {
		if errors.Is(err, store.ErrTaskExecutionMismatch) || errors.Is(err, store.ErrTaskNotFound) {
			return nil, executionError(err)
		}
		if errors.Is(err, store.ErrServiceNotFound) {
			return nil, rpcError(connect.CodeNotFound, err)
		}
		return nil, rpcError(connect.CodeInternal, err)
	}
	return &agentv1.ReportServiceInstanceStatusResponse{}, nil
}

func (server *agentReportServer) ReportServiceImageStates(ctx context.Context, req *agentv1.ReportServiceImageStatesRequest) (*agentv1.ReportServiceImageStatesResponse, error) {
	if req.GetServiceName() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "service_name is required")
	}
	if req.GetNodeId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "node_id is required")
	}
	authenticatedNodeID, ok := rpcutil.BearerSubject(ctx)
	if !ok || authenticatedNodeID != req.GetNodeId() {
		return nil, connect.NewError(connect.CodeUnauthenticated, "node_id does not match bearer token")
	}
	if req.GetAttemptId() == "" || req.GetExecutionId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "attempt_id and execution_id are required")
	}
	{
		if err := server.ensureCurrentTaskExecution(ctx, req.GetAttemptId(), req.GetExecutionId()); err != nil {
			return nil, err
		}
		detail, err := server.db.GetTask(ctx, req.GetAttemptId())
		if err != nil {
			return nil, rpcError(connect.CodeInternal, err)
		}
		if detail.Record.ServiceName != req.GetServiceName() {
			return nil, connect.NewError(connect.CodeInvalidArgument, "service_name does not match task")
		}
	}
	reportedAt := time.Now().UTC()
	states := make([]store.ServiceImageState, 0, len(req.GetImages()))
	for _, image := range req.GetImages() {
		if image.GetComposeService() == "" {
			return nil, connect.NewError(connect.CodeInvalidArgument, "compose_service is required")
		}
		if image.GetImageRef() == "" {
			return nil, connect.NewError(connect.CodeInvalidArgument, "image_ref is required")
		}
		status := image.GetCheckStatus()
		if status == "" {
			status = store.ImageCheckStatusUnknown
		}
		if !store.IsValidImageCheckStatus(status) {
			return nil, connect.Errorf(connect.CodeInvalidArgument, "invalid check_status %q", status)
		}
		states = append(states, store.ServiceImageState{
			ServiceName:          req.GetServiceName(),
			NodeID:               req.GetNodeId(),
			ComposeService:       image.GetComposeService(),
			ImageRef:             image.GetImageRef(),
			LocalDigest:          image.GetLocalDigest(),
			RemoteDigest:         image.GetRemoteDigest(),
			LocalDigestObserved:  image.GetLocalDigestObserved(),
			RemoteDigestObserved: image.GetRemoteDigestObserved(),
			CheckStatus:          status,
			ErrorSummary:         image.GetErrorSummary(),
			CheckedAt:            reportedAt,
			UpdatedAt:            reportedAt,
		})
	}
	if err := server.db.UpsertServiceImageStates(ctx, states); err != nil {
		if errors.Is(err, store.ErrServiceNotFound) {
			return nil, rpcError(connect.CodeNotFound, err)
		}
		return nil, rpcError(connect.CodeInternal, err)
	}
	return &agentv1.ReportServiceImageStatesResponse{}, nil
}

func (server *agentReportServer) ReportServiceImageUpdateChecks(ctx context.Context, req *agentv1.ReportServiceImageUpdateChecksRequest) (*agentv1.ReportServiceImageUpdateChecksResponse, error) {
	if req.GetServiceName() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "service_name is required")
	}
	if req.GetNodeId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "node_id is required")
	}
	authenticatedNodeID, ok := rpcutil.BearerSubject(ctx)
	if !ok || authenticatedNodeID != req.GetNodeId() {
		return nil, connect.NewError(connect.CodeUnauthenticated, "node_id does not match bearer token")
	}
	if req.GetAttemptId() == "" || req.GetExecutionId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "attempt_id and execution_id are required")
	}
	if err := server.ensureCurrentTaskExecution(ctx, req.GetAttemptId(), req.GetExecutionId()); err != nil {
		return nil, err
	}
	detail, err := server.db.GetTask(ctx, req.GetAttemptId())
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
	if detail.Record.ServiceName != req.GetServiceName() {
		return nil, connect.NewError(connect.CodeInvalidArgument, "service_name does not match task")
	}
	if detail.Record.Type != task.TypeImageCheck {
		return nil, connect.NewError(connect.CodeInvalidArgument, "task is not an image check")
	}
	params := detail.Record.Plan
	service, err := repo.FindHistoricalServiceAtRevision(server.cfg.RepoDir, detail.Record.RepoRevision, params.ServiceDir)
	if err != nil {
		return nil, rpcError(connect.CodeFailedPrecondition, err)
	}
	if service.Name != req.GetServiceName() {
		return nil, connect.NewError(connect.CodeInvalidArgument, "service_name does not match task revision")
	}
	if len(params.DiscoveryNodes) > 0 {
		service.TargetNodes = params.DiscoveryNodes
	}
	if len(service.TargetNodes) == 0 || service.TargetNodes[0] != req.GetNodeId() {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "image update discovery must run on the first target node")
	}
	reportedAt := time.Now().UTC()
	previousChecks, err := server.db.LatestServiceImageUpdateChecks(ctx, req.GetServiceName(), req.GetNodeId())
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
	previousByImage := make(map[string]store.ServiceImageUpdateCheck, len(previousChecks))
	for _, check := range previousChecks {
		previousByImage[check.ImageName] = check
	}
	checks := make([]store.ServiceImageUpdateCheck, 0, len(req.GetChecks()))
	for _, check := range req.GetChecks() {
		if check.GetImageName() == "" {
			return nil, connect.NewError(connect.CodeInvalidArgument, "image_name is required")
		}
		if check.GetImageRef() == "" {
			return nil, connect.NewError(connect.CodeInvalidArgument, "image_ref is required")
		}
		status := check.GetCheckStatus()
		if status == "" {
			status = store.ImageCheckStatusUnknown
		}
		if !store.IsValidImageCheckStatus(status) {
			return nil, connect.Errorf(connect.CodeInvalidArgument, "invalid check_status %q", status)
		}
		candidateTagsJSON := ""
		if len(check.GetCandidateTags()) > 0 {
			encoded, err := json.Marshal(check.GetCandidateTags())
			if err != nil {
				return nil, rpcError(connect.CodeInternal, err)
			}
			candidateTagsJSON = string(encoded)
		}
		storedCheck := store.ServiceImageUpdateCheck{
			ServiceName:       req.GetServiceName(),
			NodeID:            req.GetNodeId(),
			ImageName:         check.GetImageName(),
			ImageRef:          check.GetImageRef(),
			PolicyType:        check.GetPolicyType(),
			CurrentValue:      check.GetCurrentValue(),
			CurrentTag:        check.GetCurrentTag(),
			CurrentDigest:     check.GetCurrentDigest(),
			CandidateTag:      check.GetCandidateTag(),
			CandidateDigest:   check.GetCandidateDigest(),
			CandidateTagsJSON: candidateTagsJSON,
			UpdateAvailable:   check.GetUpdateAvailable(),
			CheckStatus:       status,
			ErrorSummary:      check.GetErrorSummary(),
			CheckedAt:         reportedAt,
			UpdatedAt:         reportedAt,
		}
		if storedCheck.PolicyType == imageUpdatePolicyDigest && storedCheck.CheckStatus == store.ImageCheckStatusOK {
			storedCheck.CurrentDigest = ""
			previous := previousByImage[storedCheck.ImageName]
			storedCheck.UpdateAvailable = previous.UpdateAvailable && previous.CandidateTag == storedCheck.CandidateTag && previous.CandidateDigest == storedCheck.CandidateDigest
			storedCheck.CheckStatus = store.ImageCheckStatusUnknown
		}
		checks = append(checks, storedCheck)
	}
	if err := server.db.UpsertServiceImageUpdateChecks(ctx, checks); err != nil {
		if errors.Is(err, store.ErrServiceNotFound) {
			return nil, rpcError(connect.CodeNotFound, err)
		}
		return nil, rpcError(connect.CodeInternal, err)
	}
	// Tag candidates are final at report time; only digest checks change during reconciliation.
	for _, check := range detectNewImageUpdateChecks(previousChecks, checks) {
		dispatchImageUpdateAvailableNotification(server.notifier, detail.Record.Source, detail.Record.TaskID, check)
	}
	imageNames := make([]string, 0, len(service.Meta.Update.Images))
	for imageName := range service.Meta.Update.Images {
		imageNames = append(imageNames, imageName)
	}
	slices.Sort(imageNames)
	if err := server.db.DeleteOtherServiceImageUpdateChecks(ctx, req.GetServiceName(), req.GetNodeId(), imageNames); err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
	return &agentv1.ReportServiceImageUpdateChecksResponse{}, nil
}

func serviceDigestUpdateState(check store.ServiceImageUpdateCheck, states []store.ServiceImageState, nodeIDs []string, checkedAfter, checkedBefore time.Time) (string, bool, string) {
	if check.CandidateDigest == "" {
		return "", false, "remote digest is unavailable"
	}
	localDigests := make(map[string]struct{}, len(nodeIDs))
	available := false
	for _, nodeID := range nodeIDs {
		var matched *store.ServiceImageState
		for index := range states {
			state := &states[index]
			if state.NodeID == nodeID && !state.CheckedAt.Before(checkedAfter) && !state.CheckedAt.After(checkedBefore) && imageReferencesMatch(state.ImageRef, check.ImageRef, check.CurrentTag) {
				matched = state
				break
			}
		}
		if matched == nil || matched.CheckStatus != store.ImageCheckStatusOK || matched.LocalDigest == "" {
			return "", false, fmt.Sprintf("local digest is unavailable on node %q", nodeID)
		}
		localDigests[matched.LocalDigest] = struct{}{}
		available = available || matched.LocalDigest != check.CandidateDigest
	}
	currentDigest := ""
	if len(localDigests) == 1 {
		for digest := range localDigests {
			currentDigest = digest
		}
	}
	return currentDigest, available, ""
}

func imageReferencesMatch(observed, configured, currentTag string) bool {
	observedName, observedTag, ok := normalizedImageNameTag(observed)
	if !ok {
		return false
	}
	configuredName, _, ok := normalizedImageNameTag(configured)
	return ok && observedName == configuredName && observedTag == currentTag
}

func normalizedImageNameTag(value string) (string, string, bool) {
	named, err := reference.ParseNormalizedNamed(value)
	if err != nil {
		return "", "", false
	}
	tagged := reference.TagNameOnly(named)
	tag, ok := tagged.(reference.NamedTagged)
	if !ok {
		return "", "", false
	}
	return reference.FamiliarName(reference.TrimNamed(tagged)), tag.Tag(), true
}
