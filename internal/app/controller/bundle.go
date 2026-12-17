package controller

import (
	"bytes"
	"context"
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

func (server *bundleServer) serviceTask(ctx context.Context, taskID, executionID string) (task.Attempt, task.Plan, error) {
	var params task.Plan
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
	params = record.Plan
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
	version, err := taskServiceRevision(ctx, server.cfg, record, params, req.GetServiceDir(), req.GetRestorePrevious())
	if err != nil {
		return nil, err
	}
	response := &agentv1.GetServiceManifestResponse{RepoRevision: version.Commit, RelativeRoot: version.Directory}
	for _, file := range version.Manifest {
		response.Files = append(response.Files, &agentv1.ServiceManifestFile{Path: file.Path, Sha256: file.SHA256, Mode: file.Mode})
	}
	return response, nil
}

func (server *bundleServer) GetServiceBundle(ctx context.Context, req *agentv1.GetServiceBundleRequest, stream agentv1connect.BundleServiceGetServiceBundleServerStream) error {
	record, params, err := server.serviceTask(ctx, req.GetAttemptId(), req.GetExecutionId())
	if err != nil {
		return err
	}
	restore := record.Type == task.TypeRestore && params.Restore != nil && params.Restore.Mode == backup.ModeBackupConfig
	migration := record.Type == task.TypeMigrate && params.Migration != nil && record.NodeID == params.TargetNodeID && (req.ServiceDir == "" || req.ServiceDir == params.ServiceDir)
	if restore {
		if req.ServiceDir != "" && req.ServiceDir != params.ServiceDir {
			return connect.NewError(connect.CodePermissionDenied, "only the restore target may be downloaded")
		}
		if req.RestorePrevious && params.Restore.PreviousRevision == "" {
			return connect.NewError(connect.CodeFailedPrecondition, "restore target has no previous configuration")
		}
	} else if req.RestorePrevious || (record.Type != task.TypeDeploy && record.Type != task.TypeUpdate && !migration) {
		return connect.NewError(connect.CodeFailedPrecondition, "task cannot install service bundles")
	}
	version, err := taskServiceRevision(ctx, server.cfg, record, params, req.ServiceDir, req.RestorePrevious)
	if err != nil {
		return err
	}
	pipeReader, pipeWriter := io.Pipe()
	go func() {
		pipeWriter.CloseWithError(version.StreamBundle(ctx, serviceDecryptor(server.cfg), pipeWriter))
	}()
	defer func() { _ = pipeReader.Close() }()

	buffer := make([]byte, 32*1024)
	firstChunk := true
	for {
		count, err := pipeReader.Read(buffer)
		if count > 0 {
			response := &agentv1.GetServiceBundleResponse{Data: bytes.Clone(buffer[:count])}
			if firstChunk {
				response.ServiceName = version.Name
				response.RepoRevision = version.Commit
				response.RelativeRoot = version.Directory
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
			if errors.Is(err, repo.ErrVersionMismatch) {
				return rpcError(connect.CodeFailedPrecondition, err)
			}
			return rpcError(connect.CodeInternal, fmt.Errorf("read bundle stream: %w", err))
		}
	}
}

func authorizedBundleServiceDir(record task.Attempt, params task.Plan, requested string) (string, error) {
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
