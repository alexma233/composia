package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/distribution/reference"

	agentv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1"
	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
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

var errImageCheckBatchIncomplete = errors.New("image check batch is incomplete")

type agentReportServer struct {
	db                     *store.DB
	cfg                    *config.ControllerConfig
	availableNodeIDs       map[string]struct{}
	logState               *taskLogAckState
	taskQueue              *taskQueueNotifier
	taskResults            *taskResultNotifier
	dockerQueries          *dockerQueryBroker
	execManager            *execTunnelManager
	logManager             *containerLogTunnelManager
	repoMu                 *sync.Mutex
	notifier               *appnotify.Notifier
	executor               *controllerTaskExecutor
	startUpdatePreparation func(func(context.Context))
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

func (server *agentReportServer) ReportTaskState(ctx context.Context, req *agentv1.ReportTaskStateRequest) (*agentv1.ReportTaskStateResponse, error) {
	if req.GetTaskId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "task_id is required")
	}
	status, ok := taskStatusFromAgentProto(req.GetStatus())
	if !ok || (status != task.StatusSucceeded && status != task.StatusFailed && status != task.StatusCancelled) {
		return nil, connect.NewError(connect.CodeInvalidArgument, "status must be a terminal task status")
	}
	if err := ensureTaskNodeMatch(ctx, server.db, req.GetTaskId()); err != nil {
		return nil, err
	}
	finishedAt := time.Now().UTC()
	completeExecution := server.db.CompleteTaskExecution
	if req.GetExecutionId() != "" {
		detail, err := server.db.GetTask(ctx, req.GetTaskId())
		if err != nil {
			return nil, rpcError(connect.CodeInternal, err)
		}
		if publishesService(detail.Record.Type) {
			params, err := taskParams(detail.Record.ParamsJSON)
			if err != nil {
				return nil, rpcError(connect.CodeInternal, err)
			}
			if params.PublishService {
				completeExecution = server.db.CompleteServiceExecution
			}
		}
	}
	if err := completeExecution(ctx, req.GetTaskId(), req.GetExecutionId(), status, finishedAt, req.GetErrorSummary()); err != nil {
		if errors.Is(err, store.ErrTaskExecutionMismatch) || errors.Is(err, store.ErrTaskExecutionConflict) {
			return nil, rpcError(connect.CodeFailedPrecondition, err)
		}
		return nil, rpcError(connect.CodeInternal, err)
	}
	logControllerReceivedTaskState(ctx, server.db, req.GetTaskId(), status, req.GetErrorSummary())
	server.resetTaskLogAck(req.GetTaskId())
	server.taskResults.Notify(req.GetTaskId())
	notifyTaskQueue(server.taskQueue)
	return &agentv1.ReportTaskStateResponse{}, nil
}

func (server *agentReportServer) ensureCurrentTaskExecution(ctx context.Context, taskID, executionID string) error {
	nodeID, ok := rpcutil.BearerSubject(ctx)
	if !ok || nodeID == "" {
		return connect.NewError(connect.CodeUnauthenticated, "missing bearer subject")
	}
	if _, err := server.db.ValidateTaskExecution(ctx, taskID, executionID, nodeID); err != nil {
		return rpcError(connect.CodeFailedPrecondition, err)
	}
	return nil
}

func (server *agentReportServer) queuePostTaskFollowups(ctx context.Context, record task.Record) error {
	if record.ParentTaskID != "" || record.Status != task.StatusSucceeded {
		return nil
	}
	if publishesService(record.Type) {
		params, err := taskParams(record.ParamsJSON)
		if err != nil || params.PublishService {
			return err
		}
	}
	switch record.Type {
	case task.TypeDeploy:
		if err := server.queueDNSUpdateForTask(ctx, record); err != nil {
			return err
		}
		if err := server.queueCaddyReloadForTask(ctx, record); err != nil {
			return err
		}
		if err := server.queueCloudflareTunnelSyncForTask(ctx, record); err != nil {
			return err
		}
		return nil
	case task.TypeUpdate, task.TypeStop:
		if err := server.queueCaddyReloadForTask(ctx, record); err != nil {
			return err
		}
		if err := server.queueCloudflareTunnelSyncForTask(ctx, record); err != nil {
			return err
		}
		return nil
	case task.TypeImageCheck:
		return server.queueAutoApplyUpdateForImageCheck(ctx, record)
	default:
		return nil
	}
}

func (server *agentReportServer) queueDNSUpdateForTask(ctx context.Context, record task.Record) error {
	if server.cfg == nil {
		return nil
	}
	params, err := taskParams(record.ParamsJSON)
	if err != nil {
		return err
	}
	if params.ServiceDir == "" || record.RepoRevision == "" || record.NodeID == "" {
		return nil
	}
	service, err := repo.FindServiceAtRevision(server.cfg.RepoDir, record.RepoRevision, params.ServiceDir, server.availableNodeIDs)
	if err != nil {
		return fmt.Errorf("load service for post-task dns update: %w", err)
	}
	if service.Meta.Network == nil || service.Meta.Network.DNS == nil || len(service.Meta.Network.DNS.Entries()) == 0 {
		return nil
	}
	_, err = createServiceDNSUpdateTask(ctx, server.db, server.cfg, service, record.NodeID, record.RepoRevision, record.Source, "post:"+service.Name+":"+record.RepoRevision+":dns-update")
	return err
}

func (server *agentReportServer) queueCloudflareTunnelSyncForTask(ctx context.Context, record task.Record) error {
	if server.cfg == nil || server.cfg.CloudflareTunnel == nil {
		return nil
	}
	params, err := taskParams(record.ParamsJSON)
	if err != nil {
		return err
	}
	if params.ServiceDir == "" || record.RepoRevision == "" {
		return nil
	}
	service, err := repo.FindServiceAtRevision(server.cfg.RepoDir, record.RepoRevision, params.ServiceDir, server.availableNodeIDs)
	if err != nil {
		return fmt.Errorf("load service for post-task cloudflare tunnel sync: %w", err)
	}
	if !repo.CloudflareTunnelManaged(service) {
		return nil
	}
	excludedServiceDir := ""
	if record.Type == task.TypeStop {
		excludedServiceDir = params.ServiceDir
	}
	_, err = createServiceCloudflareTunnelSyncTask(ctx, server.db, server.cfg, server.availableNodeIDs, service.Name, excludedServiceDir, record.Source, "post:"+record.TaskID+":cloudflare-tunnel-sync")
	return err
}

func (server *agentReportServer) queueAutoApplyUpdateForImageCheck(ctx context.Context, record task.Record) error {
	params, err := taskParams(record.ParamsJSON)
	if err != nil {
		return err
	}
	if server.cfg == nil || params.ServiceDir == "" || record.RepoRevision == "" || record.NodeID == "" {
		return nil
	}
	service, err := repo.FindHistoricalServiceAtRevision(server.cfg.RepoDir, record.RepoRevision, params.ServiceDir)
	if err != nil {
		return fmt.Errorf("load service for image update auto apply: %w", err)
	}
	if len(service.TargetNodes) == 0 || params.ImageCheckBatchID == "" {
		return nil
	}
	if !service.Enabled || !canCheckServiceImages(service) {
		return nil
	}
	if len(params.DiscoveryNodes) > 0 {
		service.TargetNodes = params.DiscoveryNodes
	}
	batch, err := server.db.ImageCheckBatch(ctx, service.Name, params.ImageCheckBatchID, service.TargetNodes)
	if err != nil {
		return err
	}
	if batch.Failed {
		return nil
	}
	if !batch.Complete {
		return errImageCheckBatchIncomplete
	}
	if batch.RepoRevision != record.RepoRevision && params.Fingerprint == "" {
		return nil
	}
	// Preparing an update can advance HEAD before the outbox retries this check.
	dedupeKey := imageAutoApplyDedupeKey(record, params)
	updates, err := existingServiceTasks(ctx, server.db, dedupeKey, service.TargetNodes)
	if err != nil {
		return err
	}
	if len(updates) > 0 {
		return server.enqueueAppliedUpdate(ctx, batch.CoordinatorTaskID, updates)
	}
	// A retry can extend the time window past a different check on a previously successful node.
	if batch.Superseded {
		return nil
	}
	currentRevision, err := repo.CurrentRevision(server.cfg.RepoDir)
	if err != nil {
		return err
	}
	checksBeforeReconcile, err := server.db.LatestServiceImageUpdateChecks(ctx, service.Name, service.TargetNodes[0])
	if err != nil {
		return err
	}
	checkedImageNames := params.ImageNames
	if len(checkedImageNames) == 0 {
		checkedImageNames = make([]string, 0, len(service.Meta.Update.Images))
		for imageName := range service.Meta.Update.Images {
			checkedImageNames = append(checkedImageNames, imageName)
		}
	}
	ready, err := server.reconcileServiceDigestChecks(ctx, service, checkedImageNames, batch.StartedAt, batch.FinishedAt)
	if err != nil || !ready {
		return err
	}
	checks, err := server.db.LatestServiceImageUpdateChecks(ctx, service.Name, service.TargetNodes[0])
	if err != nil {
		return err
	}
	for _, check := range detectNewImageUpdateChecks(checksBeforeReconcile, checks) {
		dispatchImageUpdateAvailableNotification(server.notifier, record.Source, record.TaskID, check)
	}
	checksByImage := make(map[string]store.ServiceImageUpdateCheck, len(checks))
	for _, check := range checks {
		checksByImage[check.ImageName] = check
	}
	selections := make([]*controllerv1.ImageUpdateSelection, 0)
	for imageName, image := range service.Meta.Update.Images {
		if len(params.ImageNames) > 0 && !slices.Contains(params.ImageNames, imageName) {
			continue
		}
		if !effectiveImageAutoApply(server.cfg, service.Meta.Update, image) {
			continue
		}
		check, ok := checksByImage[imageName]
		if !ok || !check.UpdateAvailable {
			continue
		}
		selection := &controllerv1.ImageUpdateSelection{ImageName: imageName}
		if !repo.IsDigestImageDiscovery(image.Discovery, service.Meta.Update.DiscoverySources) {
			selection.UseDetected = true
		}
		selections = append(selections, selection)
	}
	if len(selections) == 0 {
		return nil
	}
	current, err := repo.FindServiceAtRevision(server.cfg.RepoDir, currentRevision, params.ServiceDir, server.availableNodeIDs)
	if err != nil || current.Name != service.Name || !sameNodeSet(current.TargetNodes, service.TargetNodes) {
		return nil
	}
	desired, err := serviceFingerprint(ctx, server.cfg, currentRevision, params.ServiceDir)
	if err != nil {
		return err
	}
	if desired != params.Fingerprint {
		return nil
	}
	for _, node := range current.TargetNodes {
		if waiting, err := server.db.WaitingRestore(ctx, current.Name, node); err != nil || waiting {
			return err
		}
		if _, err := requireCurrentVersion(ctx, server.db, current.Name, node, desiredVersion{params.ServiceDir, desired}); err != nil {
			return nil
		}
	}
	serviceServer := &serviceCommandServer{db: server.db, cfg: server.cfg, availableNodeIDs: server.availableNodeIDs, taskQueue: server.taskQueue, taskResults: server.taskResults, repoMu: server.repoMu, startUpdatePreparation: server.startUpdatePreparation}
	updates, _, err = serviceServer.runServiceUpdateWithImageSelections(ctx, current, nil, selections, false, nil, currentRevision, "update images for "+service.Name, currentRevision, record.Source, composeRecreateModeParam(task.TypeUpdate, controllerv1.ComposeRecreateMode_COMPOSE_RECREATE_MODE_AUTO), params.ImageCheckBatchID)
	if err != nil {
		return err
	}
	return server.enqueueAppliedUpdate(ctx, batch.CoordinatorTaskID, updates)
}

func (server *agentReportServer) enqueueAppliedUpdate(ctx context.Context, coordinator string, updates []task.Record) error {
	if len(updates) == 0 {
		return nil
	}
	for _, update := range updates {
		if update.Status == task.StatusFailed || update.Status == task.StatusCancelled {
			return nil
		}
		if update.ExecutionState == task.ExecutionPreparing {
			return errImageCheckBatchIncomplete
		}
	}
	return server.db.EnqueueTaskOutboxEvent(ctx, coordinator, "image_update_applied", time.Now().UTC())
}

func (server *agentReportServer) persistedImageUpdateApplied(ctx context.Context, record task.Record) (task.Record, []string, error) {
	params, err := taskParams(record.ParamsJSON)
	if err != nil {
		return task.Record{}, nil, err
	}
	update, err := server.db.GetTaskByDedupeKey(ctx, dedupeTaskKey(imageAutoApplyDedupeKey(record, params), record.NodeID))
	if err != nil {
		return task.Record{}, nil, err
	}
	updateParams, err := taskParams(update.ParamsJSON)
	if err != nil {
		return task.Record{}, nil, err
	}
	return update, updateParams.ImageNames, nil
}

func imageAutoApplyDedupeKey(record task.Record, params serviceTaskParams) string {
	if params.ImageCheckBatchID == "" {
		return "post:" + record.TaskID + ":image-auto-apply"
	}
	return imageCheckUpdateKey(params.ImageCheckBatchID)
}

func imageCheckUpdateKey(batchID string) string {
	if batchID == "" {
		return ""
	}
	return "image-check:" + batchID + ":auto-apply"
}

func (server *agentReportServer) queueCaddyReloadForTask(ctx context.Context, record task.Record) error {
	if server.cfg == nil {
		return nil
	}
	params, err := taskParams(record.ParamsJSON)
	if err != nil {
		return err
	}
	if params.ServiceDir == "" || record.RepoRevision == "" || record.NodeID == "" {
		return nil
	}
	service, err := repo.FindServiceAtRevision(server.cfg.RepoDir, record.RepoRevision, params.ServiceDir, server.availableNodeIDs)
	if err != nil {
		return fmt.Errorf("load service for post-task caddy reload: %w", err)
	}
	if !repo.CaddyManaged(service) {
		return nil
	}
	if _, err := createNodeCaddyReloadTask(ctx, server.db, server.cfg, server.availableNodeIDs, record.NodeID, record.Source, "post:"+record.TaskID+":caddy-reload:"+record.NodeID); err != nil {
		return err
	}
	return nil
}

func (server *agentReportServer) ReportTaskStepState(ctx context.Context, req *agentv1.ReportTaskStepStateRequest) (*agentv1.ReportTaskStepStateResponse, error) {
	if req.GetTaskId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "task_id is required")
	}
	stepName, ok := taskStepNameFromAgentProto(req.GetStepName())
	if !ok {
		return nil, connect.NewError(connect.CodeInvalidArgument, "step_name is required")
	}
	status, ok := taskStatusFromAgentProto(req.GetStatus())
	if !ok {
		return nil, connect.NewError(connect.CodeInvalidArgument, "status is required")
	}
	if err := ensureTaskNodeMatch(ctx, server.db, req.GetTaskId()); err != nil {
		return nil, err
	}
	node, ok := rpcutil.BearerSubject(ctx)
	if !ok || node == "" {
		return nil, connect.NewError(connect.CodeUnauthenticated, "missing bearer subject")
	}
	record, err := server.db.ValidateTaskExecution(ctx, req.TaskId, req.ExecutionId, node)
	if err != nil {
		return nil, rpcError(connect.CodeFailedPrecondition, err)
	}
	if status == task.StatusRunning && req.DockerProject != nil {
		if stepName != task.StepDockerStart && stepName != task.StepDockerRestart {
			return nil, connect.NewError(connect.CodeInvalidArgument, "expected a Docker startup step")
		}
		if err := server.db.AuthorizeContainerStartup(ctx, req.TaskId, req.ExecutionId, node, req.GetDockerProject()); err != nil {
			return nil, rpcError(connect.CodeFailedPrecondition, err)
		}
		return &agentv1.ReportTaskStepStateResponse{}, nil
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
		if err := server.db.RecordMigrationEvidence(ctx, req.TaskId, req.ExecutionId, node, backup.MigrationEvidence{WasRunning: e.WasRunning, VolumeBytes: e.VolumeBytes, RepositoryID: e.RepositoryId, Digest: e.Digest}); err != nil {
			return nil, rpcError(connect.CodeFailedPrecondition, err)
		}
		return &agentv1.ReportTaskStepStateResponse{}, nil
	}
	if progress := req.GetRestoreProgress(); progress != nil {
		if req.GetBeforeInstall() || stepName != task.StepRestore || status != task.StatusRunning {
			return nil, connect.NewError(connect.CodeInvalidArgument, "restore checkpoints require a running restore step")
		}
		checkpoint := backup.RestoreProgress{Sequence: progress.Sequence, Phase: progress.Phase, WasRunning: progress.WasRunning, ExistingVolumes: progress.ExistingVolumes, Targets: progress.Targets, RollbackRefs: progress.RollbackRefs}
		if err := server.db.RecordRestoreProgress(ctx, req.TaskId, req.ExecutionId, node, checkpoint); err != nil {
			return nil, rpcError(connect.CodeFailedPrecondition, err)
		}
		return &agentv1.ReportTaskStepStateResponse{}, nil
	}
	if req.GetBeforeInstall() {
		if stepName != task.StepRender || status != task.StatusRunning {
			return nil, connect.NewError(connect.CodeInvalidArgument, "installation requires a running render step")
		}
		if err := server.db.BeginServiceInstall(ctx, req.GetTaskId(), req.GetExecutionId(), node); err != nil {
			return nil, rpcError(connect.CodeFailedPrecondition, err)
		}
		return &agentv1.ReportTaskStepStateResponse{}, nil
	}

	step := task.StepRecord{
		TaskID:     req.GetTaskId(),
		StepName:   stepName,
		Status:     status,
		StartedAt:  protoTime(req.GetStartedAt()),
		FinishedAt: protoTime(req.GetFinishedAt()),
	}
	if err := server.db.UpsertTaskStep(ctx, step); err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
	logControllerReceivedTaskStepState(ctx, server.db, step)
	return &agentv1.ReportTaskStepStateResponse{}, nil
}

func (server *agentReportServer) ReportBackupResult(ctx context.Context, req *agentv1.ReportBackupResultRequest) (*agentv1.ReportBackupResultResponse, error) {
	if req.GetTaskId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "task_id is required")
	}
	if req.GetDataName() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "data_name is required")
	}
	if req.GetStatus() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "status is required")
	}
	if err := ensureTaskNodeMatch(ctx, server.db, req.GetTaskId()); err != nil {
		return nil, err
	}
	if err := server.ensureCurrentTaskExecution(ctx, req.GetTaskId(), req.GetExecutionId()); err != nil {
		return nil, err
	}
	taskDetail, err := server.db.GetTask(ctx, req.GetTaskId())
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
	if taskDetail.Record.Type != task.TypeBackup {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "task is not a backup task")
	}
	params, err := taskParams(taskDetail.Record.ParamsJSON)
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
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
		BackupID:     req.GetTaskId() + ":" + req.GetDataName(),
		TaskID:       req.GetTaskId(),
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
	if req.GetTaskId() == "" || req.GetExecutionId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "task_id and execution_id are required")
	}
	{
		if err := server.ensureCurrentTaskExecution(ctx, req.GetTaskId(), req.GetExecutionId()); err != nil {
			return nil, err
		}
		detail, err := server.db.GetTask(ctx, req.GetTaskId())
		if err != nil {
			return nil, rpcError(connect.CodeInternal, err)
		}
		if detail.Record.ServiceName != req.GetServiceName() {
			return nil, connect.NewError(connect.CodeInvalidArgument, "service_name does not match task")
		}
	}

	reportedAt := time.Now().UTC()
	if err := server.db.UpdateServiceInstanceRuntimeStatus(ctx, req.GetServiceName(), req.GetNodeId(), req.GetRuntimeStatus(), reportedAt); err != nil {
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
	if req.GetTaskId() == "" || req.GetExecutionId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "task_id and execution_id are required")
	}
	{
		if err := server.ensureCurrentTaskExecution(ctx, req.GetTaskId(), req.GetExecutionId()); err != nil {
			return nil, err
		}
		detail, err := server.db.GetTask(ctx, req.GetTaskId())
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
	if req.GetTaskId() == "" || req.GetExecutionId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "task_id and execution_id are required")
	}
	if err := server.ensureCurrentTaskExecution(ctx, req.GetTaskId(), req.GetExecutionId()); err != nil {
		return nil, err
	}
	detail, err := server.db.GetTask(ctx, req.GetTaskId())
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
	if detail.Record.ServiceName != req.GetServiceName() {
		return nil, connect.NewError(connect.CodeInvalidArgument, "service_name does not match task")
	}
	if detail.Record.Type != task.TypeImageCheck {
		return nil, connect.NewError(connect.CodeInvalidArgument, "task is not an image check")
	}
	params, err := taskParams(detail.Record.ParamsJSON)
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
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

func (server *agentReportServer) reconcileServiceDigestChecks(ctx context.Context, service repo.Service, imageNames []string, checkedAfter, checkedBefore time.Time) (bool, error) {
	checks, err := server.db.LatestServiceImageUpdateChecks(ctx, service.Name, service.TargetNodes[0])
	if err != nil {
		return false, err
	}
	states, err := server.db.ListServiceImageStates(ctx, service.Name)
	if err != nil {
		return false, err
	}
	checksByImage := make(map[string]*store.ServiceImageUpdateCheck, len(checks))
	for index := range checks {
		checksByImage[checks[index].ImageName] = &checks[index]
	}
	changed := false
	for _, imageName := range imageNames {
		check := checksByImage[imageName]
		if check == nil || check.CheckedAt.Before(checkedAfter) || check.CheckedAt.After(checkedBefore) {
			return false, nil
		}
		if check.PolicyType != imageUpdatePolicyDigest || check.CheckStatus == store.ImageCheckStatusError {
			continue
		}
		currentDigest, available, errorSummary := serviceDigestUpdateState(*check, states, service.TargetNodes, checkedAfter, checkedBefore)
		check.CurrentDigest = currentDigest
		check.UpdateAvailable = available
		check.ErrorSummary = errorSummary
		check.CheckStatus = store.ImageCheckStatusOK
		if errorSummary != "" {
			check.CheckStatus = store.ImageCheckStatusError
		}
		changed = true
	}
	if !changed {
		return true, nil
	}
	return true, server.db.UpsertServiceImageUpdateChecks(ctx, checks)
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
