package controller

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"

	"connectrpc.com/connect/v2"

	agentv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1/agentv1connect"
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

func (server *bundleServer) serviceTask(ctx context.Context, taskID, executionID string) (task.Record, serviceTaskParams, error) {
	var params serviceTaskParams
	if taskID == "" {
		return task.Record{}, params, connect.NewError(connect.CodeInvalidArgument, "task_id is required")
	}
	if err := ensureTaskNodeMatch(ctx, server.db, taskID); err != nil {
		return task.Record{}, params, err
	}
	nodeID, _ := rpcutil.BearerSubject(ctx)
	record, err := server.db.ValidateTaskExecution(ctx, taskID, executionID, nodeID)
	if err != nil {
		return task.Record{}, params, rpcError(connect.CodeFailedPrecondition, err)
	}
	if err := json.Unmarshal([]byte(record.ParamsJSON), &params); err != nil {
		return task.Record{}, params, rpcError(connect.CodeInternal, fmt.Errorf("decode service task params: %w", err))
	}
	return record, params, nil
}

func (server *bundleServer) GetServiceManifest(ctx context.Context, req *agentv1.GetServiceManifestRequest) (*agentv1.GetServiceManifestResponse, error) {
	record, params, err := server.serviceTask(ctx, req.GetTaskId(), req.GetExecutionId())
	if err != nil {
		return nil, err
	}
	if record.RepoRevision == "" {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "service manifests require a service-scoped task with a repo revision")
	}
	primaryDir, _ := cleanBundleServiceDir(params.ServiceDir)
	params.ServiceDir, err = authorizedBundleServiceDir(server.cfg, record, params, req.GetServiceDir())
	if err != nil {
		return nil, err
	}
	service, err := repo.FindServiceAtRevision(server.cfg.RepoDir, record.RepoRevision, params.ServiceDir, configuredNodeIDs(server.cfg))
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
	files, err := repo.ServiceManifest(ctx, server.cfg.RepoDir, record.RepoRevision, params.ServiceDir, extras)
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
	currentRevision, err := repo.CurrentRevision(server.cfg.RepoDir)
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
	if currentRevision != record.RepoRevision {
		currentExtras, err := persistentServiceExtraFiles(server.cfg, currentRevision, params.ServiceDir)
		if err != nil {
			return nil, rpcError(connect.CodeFailedPrecondition, err)
		}
		currentFiles, err := repo.ServiceManifest(ctx, server.cfg.RepoDir, currentRevision, params.ServiceDir, currentExtras)
		if err != nil || !slices.Equal(files, currentFiles) {
			return nil, connect.NewError(connect.CodeFailedPrecondition, "controller service files changed since this check was queued; deploy or update and check again")
		}
	}
	response := &agentv1.GetServiceManifestResponse{RepoRevision: record.RepoRevision, RelativeRoot: params.ServiceDir}
	for _, file := range files {
		response.Files = append(response.Files, &agentv1.ServiceManifestFile{Path: file.Path, Sha256: file.SHA256, Mode: file.Mode})
	}
	return response, nil
}

func (server *bundleServer) GetServiceBundle(ctx context.Context, req *agentv1.GetServiceBundleRequest, stream agentv1connect.BundleServiceGetServiceBundleServerStream) error {
	record, params, err := server.serviceTask(ctx, req.GetTaskId(), req.GetExecutionId())
	if err != nil {
		return err
	}
	if record.Type != task.TypeDeploy && record.Type != task.TypeUpdate {
		return connect.NewError(connect.CodeFailedPrecondition, "only deploy and update tasks can install service bundles; upgrade the agent to use local service files")
	}
	params.ServiceDir, err = authorizedBundleServiceDir(server.cfg, record, params, req.GetServiceDir())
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

	pipeReader, pipeWriter := io.Pipe()
	go func() {
		pipeWriter.CloseWithError(repo.StreamServiceBundleWithExtras(ctx, server.cfg.RepoDir, record.RepoRevision, params.ServiceDir, extraFiles, pipeWriter))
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

func authorizedBundleServiceDir(cfg *config.ControllerConfig, record task.Record, params serviceTaskParams, requested string) (string, error) {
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
	case task.TypeBackup, task.TypeRestore:
		rustic, findErr := repo.FindRusticInfraServiceAtRevision(cfg.RepoDir, record.RepoRevision, configuredNodeIDs(cfg))
		if findErr != nil {
			return "", rpcError(connect.CodeInternal, findErr)
		}
		if err := validateRusticServiceTargetNode(rustic, record.NodeID); err != nil {
			return "", rpcError(connect.CodePermissionDenied, err)
		}
		rusticDir, relErr := filepath.Rel(cfg.RepoDir, rustic.Directory)
		if relErr != nil {
			return "", rpcError(connect.CodeInternal, relErr)
		}
		if cleaned, cleanErr := cleanBundleServiceDir(rusticDir); cleanErr == nil && requested == cleaned {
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
