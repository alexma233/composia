package controller

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"connectrpc.com/connect/v2"

	agentv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1/agentv1connect"
	"forgejo.alexma.top/alexma233/composia/internal/core/backup"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
)

type bundleServer struct {
	db  *store.DB
	cfg *config.ControllerConfig
}

func (server *bundleServer) serviceTask(ctx context.Context, taskID, executionID string) (task.Attempt, serviceTaskParams, error) {
	var params serviceTaskParams
	if taskID == "" {
		return task.Attempt{}, params, connect.NewError(connect.CodeInvalidArgument, "attempt_id is required")
	}
	if err := ensureTaskNodeMatch(ctx, server.db, taskID); err != nil {
		return task.Attempt{}, params, err
	}
	nodeID, _ := rpcutil.BearerSubject(ctx)
	record, err := server.db.ValidateTaskExecution(ctx, taskID, executionID, nodeID)
	if err != nil {
		return task.Attempt{}, params, rpcError(connect.CodeFailedPrecondition, err)
	}
	if err := json.Unmarshal([]byte(record.ParamsJSON), &params); err != nil {
		return task.Attempt{}, params, rpcError(connect.CodeInternal, fmt.Errorf("decode service task params: %w", err))
	}
	if err := validateServiceTaskVersion(ctx, server.db, record, params); err != nil {
		return task.Attempt{}, params, rpcError(connect.CodeFailedPrecondition, err)
	}
	return record, params, nil
}

func (server *bundleServer) GetServiceManifest(ctx context.Context, req *agentv1.GetServiceManifestRequest) (*agentv1.GetServiceManifestResponse, error) {
	record, params, err := server.serviceTask(ctx, req.GetAttemptId(), req.GetExecutionId())
	if err != nil {
		return nil, err
	}
	if record.RepoRevision == "" {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "service manifests require a service-scoped task with a repo revision")
	}
	primaryDir, _ := cleanBundleServiceDir(params.ServiceDir)
	params.ServiceDir, err = authorizedBundleServiceDir(record, params, req.GetServiceDir())
	if err != nil {
		return nil, err
	}
	if req.RestorePrevious {
		if (record.Type == task.TypeMigrate || record.Type == task.TypeDeploy) && params.Migration != nil && record.NodeID == params.TargetNodeID && params.ServiceDir == primaryDir && params.Migration.PreviousRevision != "" {
			record.RepoRevision, params.Fingerprint = params.Migration.PreviousRevision, params.Migration.PreviousFingerprint
		} else if params.ServiceDir != primaryDir || record.Type != task.TypeRestore || params.Restore == nil || params.Restore.PreviousRevision == "" {
			return nil, connect.NewError(connect.CodePermissionDenied, "no previous configuration for this task")
		} else {
			record.RepoRevision, params.Fingerprint = params.Restore.PreviousRevision, params.Restore.PreviousFingerprint
		}
		params.Migration = nil
	} else if (record.Type == task.TypeBackup || record.Type == task.TypeRestore || record.Type == task.TypeMigrate) && params.ServiceDir != primaryDir {
		record.RepoRevision, params.Fingerprint = params.RusticRevision, params.RusticFingerprint
		params.Migration = nil
	}
	service, err := repo.FindHistoricalServiceAtRevision(server.cfg.RepoDir, record.RepoRevision, params.ServiceDir)
	if err != nil {
		return nil, rpcError(connect.CodeFailedPrecondition, err)
	}
	if params.ServiceDir == primaryDir && service.Name != record.ServiceName {
		return nil, connect.NewError(connect.CodePermissionDenied, "service directory does not match task service")
	}
	extras, err := persistentServiceExtraFiles(server.cfg, record.RepoRevision, params.ServiceDir)
	if err != nil {
		return nil, rpcError(connect.CodeFailedPrecondition, err)
	}
	meta, err := migrationMeta(server.cfg, record.RepoRevision, params)
	if err != nil {
		return nil, rpcError(connect.CodeFailedPrecondition, err)
	}
	files, err := repo.ServiceManifestWithMeta(ctx, server.cfg.RepoDir, record.RepoRevision, params.ServiceDir, extras, meta)
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
	if record.Type == task.TypeCaddySync && params.Migration == nil {
		current, err := repo.CurrentRevision(server.cfg.RepoDir)
		if err != nil {
			return nil, rpcError(connect.CodeInternal, err)
		}
		if current != record.RepoRevision {
			desired, err := serviceFingerprint(ctx, server.cfg, current, params.ServiceDir)
			if err != nil || desired != repo.ServiceFingerprint(files) {
				return nil, connect.NewError(connect.CodeFailedPrecondition, "controller service files changed since this check was queued")
			}
		}
	} else if params.Fingerprint != "" && repo.ServiceFingerprint(files) != params.Fingerprint {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "rendered configuration no longer matches the pinned version")
	}
	response := &agentv1.GetServiceManifestResponse{RepoRevision: record.RepoRevision, RelativeRoot: params.ServiceDir}
	for _, file := range files {
		response.Files = append(response.Files, &agentv1.ServiceManifestFile{Path: file.Path, Sha256: file.SHA256, Mode: file.Mode})
	}
	return response, nil
}

func (server *bundleServer) GetServiceBundle(ctx context.Context, req *agentv1.GetServiceBundleRequest, stream agentv1connect.BundleServiceGetServiceBundleServerStream) error {
	record, params, err := server.serviceTask(ctx, req.GetAttemptId(), req.GetExecutionId())
	if err != nil {
		return err
	}
	if record.Type == task.TypeRestore && params.Restore != nil && params.Restore.Mode == backup.ModeBackupConfig {
		if req.ServiceDir != "" && req.ServiceDir != params.ServiceDir {
			return connect.NewError(connect.CodePermissionDenied, "only the restore target may be downloaded")
		}
		if req.RestorePrevious {
			if params.Restore.PreviousRevision == "" {
				return connect.NewError(connect.CodeFailedPrecondition, "restore target has no previous configuration")
			}
			record.RepoRevision, params.Fingerprint = params.Restore.PreviousRevision, params.Restore.PreviousFingerprint
			params.Migration = nil
		}
	} else if req.RestorePrevious || (record.Type != task.TypeDeploy && record.Type != task.TypeUpdate && !(record.Type == task.TypeMigrate && params.Migration != nil && record.NodeID == params.TargetNodeID && (req.ServiceDir == "" || req.ServiceDir == params.ServiceDir))) {
		return connect.NewError(connect.CodeFailedPrecondition, "task cannot install service bundles")
	}
	params.ServiceDir, err = authorizedBundleServiceDir(record, params, req.GetServiceDir())
	if err != nil {
		return err
	}
	extraFiles, err := persistentServiceExtraFiles(server.cfg, record.RepoRevision, params.ServiceDir)
	if err != nil {
		if errors.Is(err, errSecretsNotConfigured) {
			return rpcError(connect.CodeFailedPrecondition, err)
		}
		return rpcError(connect.CodeInternal, err)
	}

	meta, err := migrationMeta(server.cfg, record.RepoRevision, params)
	if err != nil {
		return rpcError(connect.CodeFailedPrecondition, err)
	}
	if params.Fingerprint != "" {
		files, err := repo.ServiceManifestWithMeta(ctx, server.cfg.RepoDir, record.RepoRevision, params.ServiceDir, extraFiles, meta)
		if err != nil {
			return rpcError(connect.CodeFailedPrecondition, err)
		}
		if repo.ServiceFingerprint(files) != params.Fingerprint {
			return connect.NewError(connect.CodeFailedPrecondition, "bundle no longer matches the pinned version")
		}
	}
	pipeReader, pipeWriter := io.Pipe()
	go func() {
		pipeWriter.CloseWithError(repo.StreamServiceBundleWithMeta(ctx, server.cfg.RepoDir, record.RepoRevision, params.ServiceDir, extraFiles, meta, pipeWriter))
	}()
	defer func() { _ = pipeReader.Close() }()

	buffer := make([]byte, 32*1024)
	firstChunk := true
	for {
		count, err := pipeReader.Read(buffer)
		if count > 0 {
			response := &agentv1.GetServiceBundleResponse{Data: bytes.Clone(buffer[:count])}
			if firstChunk {
				response.ServiceName = record.ServiceName
				response.RepoRevision = record.RepoRevision
				response.RelativeRoot = params.ServiceDir
				firstChunk = false
			}
			if sendErr := stream.Send(response); sendErr != nil {
				return sendErr
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return rpcError(connect.CodeInternal, fmt.Errorf("read bundle stream: %w", err))
		}
	}
}

func authorizedBundleServiceDir(record task.Attempt, params serviceTaskParams, requested string) (string, error) {
	serviceDir, err := cleanBundleServiceDir(params.ServiceDir)
	if err != nil && requested == "" {
		return "", connect.NewError(connect.CodeFailedPrecondition, "task is missing a valid service_dir")
	}
	if requested == "" {
		return serviceDir, nil
	}
	requested, err = cleanBundleServiceDir(requested)
	if err != nil {
		return "", rpcError(connect.CodePermissionDenied, err)
	}
	if requested == serviceDir {
		return requested, nil
	}

	switch record.Type {
	case task.TypeCaddySync:
		for _, allowed := range params.ServiceDirs {
			cleaned, cleanErr := cleanBundleServiceDir(allowed)
			if cleanErr == nil && requested == cleaned {
				return requested, nil
			}
		}
	case task.TypeBackup, task.TypeRestore, task.TypeMigrate:
		if requested == params.RusticDir {
			return requested, nil
		}
	default:
	}

	return "", connect.Errorf(connect.CodePermissionDenied, "service_dir %q is not authorized for task %q", requested, record.TaskID)
}

func cleanBundleServiceDir(value string) (string, error) {
	cleaned := filepath.ToSlash(filepath.Clean(strings.TrimSpace(value)))
	if cleaned == "" || cleaned == "." || filepath.IsAbs(cleaned) || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", fmt.Errorf("service_dir %q must be a repo-relative directory", value)
	}
	return cleaned, nil
}
