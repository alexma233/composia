package controller

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect/v2"

	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
	"github.com/distribution/reference"
	"github.com/google/uuid"
	"go.yaml.in/yaml/v4"
)

type serviceCommandServer struct {
	db                     *store.DB
	cfg                    *config.ControllerConfig
	availableNodeIDs       map[string]struct{}
	taskQueue              *taskQueueNotifier
	taskResults            *taskResultNotifier
	repoMu                 *sync.Mutex
	startUpdatePreparation func(func(context.Context))
}

func (server *serviceCommandServer) RunServiceAction(ctx context.Context, req *controllerv1.RunServiceActionRequest) (*controllerv1.RunServiceActionResponse, error) {
	if req == nil || req.GetServiceName() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "service_name is required")
	}

	if req.GetAction() == controllerv1.ServiceAction_SERVICE_ACTION_DEPLOY && server.repoMu != nil {
		// A concurrent repo write may change service discovery before HEAD advances.
		server.repoMu.Lock()
		defer server.repoMu.Unlock()
	}
	revision, err := repo.CurrentRevision(server.cfg.RepoDir)
	if err != nil {
		return nil, rpcError(connect.CodeFailedPrecondition, err)
	}
	service, err := savedService(server.cfg, server.availableNodeIDs, req.GetServiceName(), revision)
	if err != nil {
		return nil, rpcError(connect.CodeNotFound, err)
	}

	var (
		taskType  task.Type
		nodeIDs   []string
		dataNames []string
	)

	switch req.GetAction() {
	case controllerv1.ServiceAction_SERVICE_ACTION_DEPLOY:
		taskType = task.TypeDeploy
		nodeIDs = req.GetNodeIds()
	case controllerv1.ServiceAction_SERVICE_ACTION_UPDATE:
		taskType = task.TypeUpdate
		nodeIDs = req.GetNodeIds()
	case controllerv1.ServiceAction_SERVICE_ACTION_STOP:
		taskType = task.TypeStop
		nodeIDs = req.GetNodeIds()
	case controllerv1.ServiceAction_SERVICE_ACTION_RESTART:
		taskType = task.TypeRestart
		nodeIDs = req.GetNodeIds()
	case controllerv1.ServiceAction_SERVICE_ACTION_BACKUP:
		taskType = task.TypeBackup
		nodeIDs = req.GetNodeIds()
		dataNames = req.GetDataNames()
	case controllerv1.ServiceAction_SERVICE_ACTION_DNS_UPDATE:
		taskType = task.TypeDNSUpdate
		if service.Meta.Network == nil || service.Meta.Network.DNS == nil || len(service.Meta.Network.DNS.Entries()) == 0 {
			return nil, connect.Errorf(connect.CodeFailedPrecondition, "service %q does not declare network.dns", service.Name)
		}
		if server.cfg.DNS == nil {
			return nil, connect.NewError(connect.CodeFailedPrecondition, "controller dns is not configured")
		}
	case controllerv1.ServiceAction_SERVICE_ACTION_CADDY_SYNC:
		taskType = task.TypeCaddySync
		nodeIDs = req.GetNodeIds()
		if !repo.CaddyManaged(service) {
			return nil, connect.Errorf(connect.CodeFailedPrecondition, "service %q does not declare network.caddy", service.Name)
		}
	case controllerv1.ServiceAction_SERVICE_ACTION_CLOUDFLARE_TUNNEL_SYNC:
		createdTask, err := createServiceCloudflareTunnelSyncTask(ctx, server.db, server.cfg, server.availableNodeIDs, service.Name, "", requestTaskSource(ctx))
		if err != nil {
			return nil, err
		}
		notifyTaskQueue(server.taskQueue)
		return runServiceActionResponse([]task.Record{createdTask}, nil), nil
	case controllerv1.ServiceAction_SERVICE_ACTION_IMAGE_CHECK:
		taskType = task.TypeImageCheck
		nodeIDs = req.GetNodeIds()
	default:
		return nil, connect.NewError(connect.CodeInvalidArgument, "action is required")
	}

	if taskType == task.TypeUpdate && req.GetBaseRevision() != "" && req.GetBaseRevision() != revision {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "base_revision does not match current HEAD")
	}
	if taskType == task.TypeUpdate && (len(req.GetImageUpdates()) > 0 || req.GetUseAllDetectedImageUpdates()) {
		createdTasks, repoWrite, err := server.runServiceUpdateWithImageSelections(ctx, service, nodeIDs, req.GetImageUpdates(), req.GetUseAllDetectedImageUpdates(), req.BackupBeforeUpdate, req.GetBaseRevision(), req.GetCommitMessage(), revision, requestTaskSource(ctx), composeRecreateModeParam(taskType, req.GetComposeRecreateMode()), "")
		if err != nil {
			return nil, err
		}
		return runServiceActionResponse(createdTasks, repoWrite), nil
	}

	options := serviceTaskCreateOptions{Source: requestTaskSource(ctx), ComposeRecreateMode: composeRecreateModeParam(taskType, req.GetComposeRecreateMode())}
	if taskType == task.TypeUpdate {
		options.BaseRevision = revision
		options.PrepareBackup = effectiveBackupBeforeUpdate(server.cfg, service.Meta.Update, nil, req.BackupBeforeUpdate)
		updates, write, err := server.prepareServiceUpdate(ctx, service, nodeIDs, options, req.BackupBeforeUpdate, nil)
		if err != nil {
			return nil, err
		}
		return runServiceActionResponse(updates, write), nil
	}
	if taskType == task.TypeDeploy {
		options.BaseRevision = revision
		if req.GetBaseRevision() != "" {
			options.BaseRevision = req.GetBaseRevision()
		}
	}
	if taskType == task.TypeImageCheck {
		options.SemverAllow = effectiveControllerSemverAllow(server.cfg)
	}
	createdTasks, err := server.createServiceTasksWithOptions(ctx, req.GetServiceName(), nodeIDs, taskType, dataNames, options)
	if err != nil {
		return nil, err
	}

	return runServiceActionResponse(createdTasks, nil), nil
}

type serviceTaskCreateOptions struct {
	AttemptOfTaskID       string
	Source                task.Source
	CreatedAt             *time.Time
	ComposeRecreateMode   string
	ImageNames            []string
	ImageCheckBatchID     string
	SemverAllow           []string
	ForgeCandidates       map[string][]string
	ForgeCandidateSources map[string]map[string][]string
	DedupeKey             string
	BaseRevision          string
	PrepareBackup         bool
	PrepareRepoEdit       bool
	RetryServiceDir       string
	RetryFingerprint      string
	RetryRevision         string
}

func composeRecreateModeParam(taskType task.Type, mode controllerv1.ComposeRecreateMode) string {
	if taskType != task.TypeDeploy && taskType != task.TypeUpdate {
		return ""
	}
	switch mode {
	case controllerv1.ComposeRecreateMode_COMPOSE_RECREATE_MODE_NO_RECREATE:
		return composeRecreateNo
	case controllerv1.ComposeRecreateMode_COMPOSE_RECREATE_MODE_FORCE_RECREATE:
		return composeRecreateForce
	case controllerv1.ComposeRecreateMode_COMPOSE_RECREATE_MODE_AUTO, controllerv1.ComposeRecreateMode_COMPOSE_RECREATE_MODE_UNSPECIFIED:
		return composeRecreateAuto
	default:
		return composeRecreateAuto
	}
}

func imageUpdateSelectionNames(selections []*controllerv1.ImageUpdateSelection) []string {
	if len(selections) == 0 {
		return nil
	}
	names := make([]string, 0, len(selections))
	seen := make(map[string]struct{}, len(selections))
	for _, selection := range selections {
		name := strings.TrimSpace(selection.GetImageName())
		if name == "" {
			continue
		}
		if _, exists := seen[name]; exists {
			continue
		}
		seen[name] = struct{}{}
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

type plannedImageUpdate struct {
	ImageName  string
	Tag        string
	Digest     string
	RepoBacked bool
}

var errImageUpdatesAlreadyApplied = errors.New("image updates are already applied")

func (server *serviceCommandServer) runServiceUpdateWithImageSelections(ctx context.Context, service repo.Service, nodeIDs []string, selections []*controllerv1.ImageUpdateSelection, useAllDetected bool, backupBeforeUpdateOverride *bool, baseRevision, commitMessage, revision string, source task.Source, composeRecreateMode, imageCheckBatchID string) ([]task.Record, *repoWriteResult, error) {
	targetNodeIDs, err := resolveTargetNodeIDs(service, nodeIDs)
	if err != nil {
		return nil, nil, rpcError(connect.CodeFailedPrecondition, err)
	}
	if len(targetNodeIDs) == 0 {
		return nil, nil, connect.Errorf(connect.CodeFailedPrecondition, "service %q does not have any target nodes", service.Name)
	}
	if (useAllDetected || imageSelectionsUseDetected(selections)) && !sameNodeSet(targetNodeIDs, service.TargetNodes) {
		return nil, nil, connect.NewError(connect.CodeFailedPrecondition, "detected image updates require all service target nodes")
	}
	planned, err := server.planRequestedServiceImageUpdates(ctx, service, targetNodeIDs, selections, useAllDetected)
	if err != nil {
		return nil, nil, err
	}
	repoBackedPlanned := repoBackedPlannedImageUpdates(planned)
	if len(repoBackedPlanned) > 0 {
		if strings.TrimSpace(baseRevision) == "" {
			return nil, nil, connect.NewError(connect.CodeInvalidArgument, "base_revision is required for repo-backed image updates")
		}
		if strings.TrimSpace(commitMessage) == "" {
			return nil, nil, connect.NewError(connect.CodeInvalidArgument, "commit_message is required for repo-backed image updates")
		}
	}
	options := serviceTaskCreateOptions{BaseRevision: revision, Source: source, ComposeRecreateMode: composeRecreateMode, ImageNames: imageUpdateSelectionNames(selections), ImageCheckBatchID: imageCheckBatchID, DedupeKey: imageCheckUpdateKey(imageCheckBatchID)}
	options.PrepareBackup = serviceImageUpdatesNeedBackup(server.cfg, service.Meta.Update, service.Meta.Update.Images, planned, selections, backupBeforeUpdateOverride)
	var apply updateRepoEdit
	if len(repoBackedPlanned) > 0 {
		options.BaseRevision = baseRevision
		apply = func(ctx context.Context, owners []string) (*repoWriteResult, error) {
			return server.applyPlannedServiceImageUpdates(ctx, service, repoBackedPlanned, baseRevision, commitMessage, imageCheckBatchID != "", owners...)
		}
	}
	return server.prepareServiceUpdate(ctx, service, targetNodeIDs, options, backupBeforeUpdateOverride, apply)
}

func imageSelectionsUseDetected(selections []*controllerv1.ImageUpdateSelection) bool {
	for _, selection := range selections {
		if selection.GetUseDetected() {
			return true
		}
	}
	return false
}

func sameNodeSet(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	seen := make(map[string]struct{}, len(left))
	for _, nodeID := range left {
		seen[nodeID] = struct{}{}
	}
	for _, nodeID := range right {
		if _, ok := seen[nodeID]; !ok {
			return false
		}
	}
	return true
}

func (server *serviceCommandServer) planRequestedServiceImageUpdates(ctx context.Context, service repo.Service, targetNodeIDs []string, selections []*controllerv1.ImageUpdateSelection, useAllDetected bool) ([]plannedImageUpdate, error) {
	if service.Meta.Update == nil || len(service.Meta.Update.Images) == 0 {
		return nil, connect.Errorf(connect.CodeFailedPrecondition, "service %q does not declare update.images", service.Name)
	}
	if len(targetNodeIDs) == 0 {
		return nil, connect.Errorf(connect.CodeFailedPrecondition, "service %q does not have any target nodes", service.Name)
	}
	checks, err := server.db.LatestServiceImageUpdateChecks(ctx, service.Name, service.TargetNodes[0])
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
	checksByImage := make(map[string]store.ServiceImageUpdateCheck, len(checks))
	for _, check := range checks {
		checksByImage[check.ImageName] = check
	}
	planned := make([]plannedImageUpdate, 0)
	explicitNames := make(map[string]struct{}, len(selections))
	for _, selection := range selections {
		if imageName := strings.TrimSpace(selection.GetImageName()); imageName != "" {
			explicitNames[imageName] = struct{}{}
		}
	}
	if useAllDetected {
		for imageName, image := range service.Meta.Update.Images {
			if _, explicit := explicitNames[imageName]; explicit {
				continue
			}
			check, ok := checksByImage[imageName]
			if !ok || check.CheckStatus != store.ImageCheckStatusOK || !check.UpdateAvailable {
				continue
			}
			if repo.IsDigestImageDiscovery(image.Discovery, service.Meta.Update.DiscoverySources) {
				planned = append(planned, plannedImageUpdate{ImageName: imageName})
				continue
			}
			if check.CandidateTag == "" {
				return nil, connect.Errorf(connect.CodeFailedPrecondition, "detected image update %q is missing candidate_tag", imageName)
			}
			planned = append(planned, plannedImageUpdate{ImageName: imageName, Tag: check.CandidateTag, Digest: check.CandidateDigest, RepoBacked: true})
		}
	}
	seen := make(map[string]struct{}, len(selections))
	for _, selection := range selections {
		imageName := strings.TrimSpace(selection.GetImageName())
		if imageName == "" {
			return nil, connect.NewError(connect.CodeInvalidArgument, "image update image_name is required")
		}
		if _, exists := seen[imageName]; exists {
			return nil, connect.Errorf(connect.CodeInvalidArgument, "image update %q is duplicated", imageName)
		}
		seen[imageName] = struct{}{}
		image, ok := service.Meta.Update.Images[imageName]
		if !ok {
			return nil, connect.Errorf(connect.CodeFailedPrecondition, "service %q does not declare update.images[%q]", service.Name, imageName)
		}
		if repo.IsDigestImageDiscovery(image.Discovery, service.Meta.Update.DiscoverySources) {
			if selection.GetTargetTag() != "" || selection.GetUseDetected() {
				return nil, connect.Errorf(connect.CodeInvalidArgument, "mutable image update %q does not accept target_tag or use_detected", imageName)
			}
			planned = append(planned, plannedImageUpdate{ImageName: imageName})
			continue
		}
		tag := strings.TrimSpace(selection.GetTargetTag())
		digest := ""
		if selection.GetUseDetected() {
			check, ok := checksByImage[imageName]
			if !ok || check.CheckStatus != store.ImageCheckStatusOK || !check.UpdateAvailable || check.CandidateTag == "" {
				return nil, connect.Errorf(connect.CodeFailedPrecondition, "image update %q does not have a detected candidate", imageName)
			}
			tag = check.CandidateTag
			digest = check.CandidateDigest
		}
		if tag == "" {
			return nil, connect.Errorf(connect.CodeInvalidArgument, "pinned image update %q requires target_tag or use_detected", imageName)
		}
		if !selection.GetUseDetected() && reference.TagRegexp.FindString(tag) != tag {
			return nil, connect.NewError(connect.CodeInvalidArgument, "invalid image update target_tag")
		}
		planned = append(planned, plannedImageUpdate{ImageName: imageName, Tag: tag, Digest: digest, RepoBacked: true})
	}
	if useAllDetected && len(selections) == 0 && len(planned) == 0 {
		return nil, connect.Errorf(connect.CodeFailedPrecondition, "service %q does not have any detected image updates", service.Name)
	}
	return planned, nil
}

func repoBackedPlannedImageUpdates(planned []plannedImageUpdate) []plannedImageUpdate {
	repoBacked := make([]plannedImageUpdate, 0, len(planned))
	for _, update := range planned {
		if update.RepoBacked {
			repoBacked = append(repoBacked, update)
		}
	}
	return repoBacked
}

func (server *serviceCommandServer) applyPlannedServiceImageUpdates(ctx context.Context, service repo.Service, planned []plannedImageUpdate, baseRevision, commitMessage string, allowAlreadyApplied bool, owners ...string) (*repoWriteResult, error) {
	serviceDir, err := filepath.Rel(server.cfg.RepoDir, service.Directory)
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
	paths := make([]string, 0, len(planned))
	seenPaths := make(map[string]struct{}, len(planned))
	for _, update := range planned {
		image := service.Meta.Update.Images[update.ImageName]
		if repo.ImageUpdateCurrentFile(image.Current) == "" {
			return nil, connect.Errorf(connect.CodeFailedPrecondition, "image update %q is not repo-backed", update.ImageName)
		}
		path := filepath.ToSlash(filepath.Join(serviceDir, repo.ImageUpdateCurrentFile(image.Current)))
		if _, exists := seenPaths[path]; !exists {
			seenPaths[path] = struct{}{}
			paths = append(paths, path)
		}
	}
	slices.Sort(paths)
	repoSrv := &repoCommandServer{db: server.db, cfg: server.cfg, availableNodeIDs: server.availableNodeIDs, repoMu: server.repoMu, updateTaskIDs: owners}
	result, err := repoSrv.runRepoWrite(ctx, baseRevision, paths, func(baseSyncState store.RepoSyncState) (repoWriteResult, error) {
		contents := make(map[string]string, len(paths))
		for _, path := range paths {
			file, err := repo.ReadFile(server.cfg.RepoDir, path)
			if err != nil {
				return repoWriteResult{}, mapRepoMutationError(err)
			}
			content, err := repoFileContent(server.cfg, path, file.Content)
			if err != nil {
				return repoWriteResult{}, rpcError(connect.CodeFailedPrecondition, err)
			}
			contents[path] = content
		}
		changed := false
		for _, update := range planned {
			image := service.Meta.Update.Images[update.ImageName]
			targetDigest := update.Digest
			if effectiveDigestPin(server.cfg, service.Meta.Update, image) && targetDigest == "" {
				var err error
				targetDigest, err = inspectControllerRemoteImageDigest(ctx, image.Image+":"+update.Tag)
				if err != nil {
					return repoWriteResult{}, rpcError(connect.CodeFailedPrecondition, err)
				}
			}
			targetValue := update.Tag
			if effectiveDigestPin(server.cfg, service.Meta.Update, image) && targetDigest != "" {
				targetValue = update.Tag + "@" + targetDigest
			}
			path := filepath.ToSlash(filepath.Join(serviceDir, repo.ImageUpdateCurrentFile(image.Current)))
			updatedContent, err := applyImageCurrentUpdate(contents[path], image.Current, image.Image, targetValue)
			if err != nil {
				return repoWriteResult{}, rpcError(connect.CodeFailedPrecondition, fmt.Errorf("update image %q: %w", update.ImageName, err))
			}
			changed = changed || updatedContent != contents[path]
			contents[path] = updatedContent
		}
		if !changed {
			return repoWriteResult{}, errImageUpdatesAlreadyApplied
		}
		return repoSrv.writeRepoFilesTransaction(ctx, paths, contents, strings.TrimSpace(commitMessage), baseSyncState, false)
	})
	if err != nil {
		if allowAlreadyApplied && errors.Is(err, errImageUpdatesAlreadyApplied) {
			return &repoWriteResult{}, nil
		}
		if errors.Is(err, errImageUpdatesAlreadyApplied) {
			return nil, rpcError(connect.CodeFailedPrecondition, err)
		}
		return nil, err
	}
	return &result, nil
}

func effectiveDigestPin(cfg *config.ControllerConfig, update *repo.UpdateConfig, image repo.ImageUpdateConfig) bool {
	var sources map[string]repo.ImageUpdateDiscovery
	if update != nil {
		sources = update.DiscoverySources
	}
	if repo.IsDigestImageDiscovery(image.Discovery, sources) {
		return false
	}
	if image.DigestPin != nil {
		return *image.DigestPin
	}
	if update != nil && update.DigestPin != nil {
		return *update.DigestPin
	}
	if cfg != nil && cfg.Updates != nil && cfg.Updates.DigestPin != nil {
		return *cfg.Updates.DigestPin
	}
	return true
}

func effectiveImageAutoApply(cfg *config.ControllerConfig, update *repo.UpdateConfig, image repo.ImageUpdateConfig) bool {
	if image.AutoApply != nil {
		return *image.AutoApply
	}
	if update != nil && update.AutoApply != nil {
		return *update.AutoApply
	}
	if cfg != nil && cfg.Updates != nil && cfg.Updates.AutoApply != nil {
		return *cfg.Updates.AutoApply
	}
	return false
}

func effectiveBackupBeforeUpdate(cfg *config.ControllerConfig, update *repo.UpdateConfig, image *repo.ImageUpdateConfig, requestOverride *bool) bool {
	if requestOverride != nil {
		return *requestOverride
	}
	if image != nil && image.BackupBeforeUpdate != nil {
		return *image.BackupBeforeUpdate
	}
	if update != nil && update.BackupBeforeUpdate != nil {
		return *update.BackupBeforeUpdate
	}
	if cfg != nil && cfg.Updates != nil && cfg.Updates.BackupBeforeUpdate != nil {
		return *cfg.Updates.BackupBeforeUpdate
	}
	return false
}

func serviceImageUpdatesNeedBackup(cfg *config.ControllerConfig, update *repo.UpdateConfig, images map[string]repo.ImageUpdateConfig, planned []plannedImageUpdate, selections []*controllerv1.ImageUpdateSelection, requestOverride *bool) bool {
	seen := make(map[string]struct{}, len(planned)+len(selections))
	for _, plan := range planned {
		seen[plan.ImageName] = struct{}{}
	}
	for _, selection := range selections {
		if name := strings.TrimSpace(selection.GetImageName()); name != "" {
			seen[name] = struct{}{}
		}
	}
	for imageName := range seen {
		image, ok := images[imageName]
		if ok && effectiveBackupBeforeUpdate(cfg, update, &image, requestOverride) {
			return true
		}
	}
	return false
}

func resolveUpdateBackupDataNames(service repo.Service) ([]string, error) {
	requested := repo.EnabledUpdateBackupDataNames(service)
	if service.Meta.Update != nil && len(service.Meta.Update.BackupData) > 0 {
		if len(requested) == 0 {
			return nil, fmt.Errorf("service %q does not have any enabled update backup data items", service.Name)
		}
	}
	return repo.ValidateRequestedBackupDataNames(service, requested)
}

func (server *serviceCommandServer) waitTask(ctx context.Context, taskID string, timeout time.Duration) error {
	return waitTask(ctx, server.db, server.taskResults, taskID, timeout, 5*time.Second)
}

func applyImageCurrentUpdate(content string, current repo.ImageUpdateCurrent, imageRef, targetValue string) (string, error) {
	if current.Env != nil {
		return replaceEnvFileValue(content, current.Env.Key, targetValue)
	}
	if current.YAML != nil {
		return replaceYAMLPathImageValue(content, current.YAML.Path, imageRef, targetValue)
	}
	return "", errors.New("current must specify env or yaml")
}

func replaceEnvFileValue(content, key, targetValue string) (string, error) {
	lines := strings.SplitAfter(content, "\n")
	found := false
	for index, line := range lines {
		lineBody := strings.TrimSuffix(line, "\n")
		trimmed := strings.TrimSpace(lineBody)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		name, _, ok := strings.Cut(trimmed, "=")
		if ok && strings.TrimSpace(name) == key {
			newline := ""
			if strings.HasSuffix(line, "\n") {
				newline = "\n"
			}
			lines[index] = key + "=" + targetValue + newline
			found = true
			break
		}
	}
	if !found {
		return "", fmt.Errorf("source key %q not found", key)
	}
	return strings.Join(lines, ""), nil
}

func replaceYAMLPathImageValue(content, sourcePath, imageRef, targetValue string) (string, error) {
	var node yaml.Node
	if err := yaml.Unmarshal([]byte(content), &node); err != nil {
		return "", fmt.Errorf("decode yaml source: %w", err)
	}
	target, err := yamlPathNode(&node, sourcePath)
	if err != nil {
		return "", err
	}
	if target.Kind != yaml.ScalarNode {
		return "", fmt.Errorf("source path %q is not scalar", sourcePath)
	}
	target.Value = imageRef + ":" + targetValue
	var buffer bytes.Buffer
	encoder := yaml.NewEncoder(&buffer)
	encoder.SetIndent(2)
	if err := encoder.Encode(&node); err != nil {
		_ = encoder.Close()
		return "", fmt.Errorf("encode yaml source: %w", err)
	}
	if err := encoder.Close(); err != nil {
		return "", fmt.Errorf("close yaml encoder: %w", err)
	}
	return buffer.String(), nil
}

func yamlPathNode(root *yaml.Node, sourcePath string) (*yaml.Node, error) {
	current := root
	if current.Kind == yaml.DocumentNode && len(current.Content) > 0 {
		current = current.Content[0]
	}
	for _, part := range strings.Split(sourcePath, ".") {
		if current.Kind != yaml.MappingNode {
			return nil, fmt.Errorf("source path %q is not a mapping", sourcePath)
		}
		var next *yaml.Node
		for index := 0; index+1 < len(current.Content); index += 2 {
			if current.Content[index].Value == part {
				next = current.Content[index+1]
				break
			}
		}
		if next == nil {
			return nil, fmt.Errorf("source path %q not found", sourcePath)
		}
		current = next
	}
	return current, nil
}

func inspectControllerRemoteImageDigest(ctx context.Context, imageRef string) (string, error) {
	command := exec.CommandContext(ctx, "docker", "buildx", "imagetools", "inspect", "--format", "{{.Manifest.Digest}}", imageRef) //nolint:gosec
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		return "", fmt.Errorf("docker buildx imagetools inspect failed for %q: %w %s", imageRef, err, strings.TrimSpace(stderr.String()))
	}
	digest := strings.TrimSpace(stdout.String())
	if digest == "" || digest == "<no value>" {
		return "", fmt.Errorf("docker buildx imagetools inspect did not return a digest for %q", imageRef)
	}
	return digest, nil
}

func (server *serviceCommandServer) createServiceTaskWithOptions(ctx context.Context, serviceName string, nodeIDs []string, taskType task.Type, dataNames []string, options serviceTaskCreateOptions) (task.Record, error) {
	createdTasks, err := server.createServiceTasksWithOptions(ctx, serviceName, nodeIDs, taskType, dataNames, options)
	if err != nil {
		return task.Record{}, err
	}
	return createdTasks[0], nil
}

func (server *serviceCommandServer) createServiceTasksWithOptions(ctx context.Context, serviceName string, nodeIDs []string, taskType task.Type, dataNames []string, options serviceTaskCreateOptions) ([]task.Record, error) {
	pending, err := server.planServiceTasks(ctx, serviceName, nodeIDs, taskType, dataNames, options)
	if err != nil {
		return nil, err
	}
	return server.admitServiceTasks(ctx, pending, options.DedupeKey)
}

func (server *serviceCommandServer) planServiceTasks(ctx context.Context, serviceName string, nodeIDs []string, taskType task.Type, dataNames []string, options serviceTaskCreateOptions) ([]task.Record, error) {
	if serviceName == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "service_name is required")
	}

	repoRevision, err := repo.CurrentRevision(server.cfg.RepoDir)
	if err != nil {
		return nil, rpcError(connect.CodeFailedPrecondition, err)
	}
	if options.BaseRevision != "" && options.BaseRevision != repoRevision {
		return nil, connect.Errorf(connect.CodeFailedPrecondition, "base_revision %q does not match current HEAD %q", options.BaseRevision, repoRevision)
	}
	service, err := savedService(server.cfg, server.availableNodeIDs, serviceName, repoRevision)
	if err != nil {
		return nil, rpcError(connect.CodeFailedPrecondition, err)
	}
	serviceDir := mustRelativeServiceDir(server.cfg.RepoDir, service.Directory)
	// Recovery targets never participate in an implicit all-node action.
	allowed := service
	recovery := map[string]task.Record{}
	if taskType == task.TypeStop || taskType == task.TypeRestart || taskType == task.TypeBackup {
		for _, node := range nodeIDs {
			if slices.Contains(allowed.TargetNodes, node) {
				continue
			}
			owner, err := server.db.RecoveryTarget(ctx, serviceName, node)
			if err != nil {
				return nil, rpcError(connect.CodeInternal, err)
			}
			if owner.Type == task.TypeRestore || owner.Type == task.TypeMigrate && taskType == task.TypeStop {
				allowed.TargetNodes = append(allowed.TargetNodes, node)
				recovery[node] = owner
			}
		}
	}
	targetNodeIDs, err := resolveTargetNodeIDs(allowed, nodeIDs)
	if err != nil {
		return nil, rpcError(connect.CodeFailedPrecondition, err)
	}
	if len(targetNodeIDs) == 0 {
		return nil, connect.Errorf(connect.CodeFailedPrecondition, "service %q does not have any target nodes", serviceName)
	}
	for _, nodeID := range targetNodeIDs {
		if taskType == task.TypeDeploy || taskType == task.TypeUpdate || taskType == task.TypeRestart {
			if guard, err := server.db.MigrationGuard(ctx, serviceName, nodeID); err != nil || guard != "" {
				return nil, rpcError(connect.CodeFailedPrecondition, store.ErrMigrationGuarded)
			}
		}
		if err := validateTaskTargetNode(ctx, server.db, server.cfg, nodeID, taskType); err != nil {
			return nil, err
		}
	}
	triggeredBy, _ := rpcutil.BearerSubject(ctx)
	if taskType == task.TypeImageCheck && sameNodeSet(targetNodeIDs, service.TargetNodes) {
		targetNodeIDs = service.TargetNodes
	}
	if taskType == task.TypeImageCheck && options.ImageCheckBatchID == "" {
		options.ImageCheckBatchID = uuid.NewString()
	}
	params := serviceTaskParams{ServiceDir: serviceDir, DataNames: dataNames, ImageNames: options.ImageNames, ImageCheckBatchID: options.ImageCheckBatchID, SemverAllow: options.SemverAllow, ForgeCandidates: options.ForgeCandidates, ForgeCandidateSources: options.ForgeCandidateSources, ComposeRecreateMode: options.ComposeRecreateMode, UpdateBackup: options.PrepareBackup, UpdateRepoEdit: options.PrepareRepoEdit}
	if publishesService(taskType) && taskType != task.TypeStop {
		params.PublishService = true
		params.CaddyReloadDir, err = caddyReloadDir(server.cfg, server.availableNodeIDs, service)
		if err != nil {
			return nil, err
		}
	}
	if taskType == task.TypeDeploy || taskType == task.TypeUpdate {
		params.StopProject = repo.ComposeProjectName(service.Meta.ProjectName, service.Name)
		params.RusticInfra = service.Meta.Infra != nil && service.Meta.Infra.Rustic != nil
		params.Fingerprint, err = serviceFingerprint(ctx, server.cfg, repoRevision, serviceDir)
		if err != nil {
			return nil, rpcError(connect.CodeFailedPrecondition, err)
		}
		if options.RetryRevision != "" {
			if options.RetryFingerprint != params.Fingerprint || options.RetryServiceDir != serviceDir {
				return nil, connect.NewError(connect.CodeFailedPrecondition, "service configuration changed; start a new action")
			}
			repoRevision = options.RetryRevision
		}
	}
	applied := make(map[string]store.ServiceInstanceSnapshot)
	groups := make(map[string][]string)
	for _, node := range targetNodeIDs {
		var instance store.ServiceInstanceSnapshot
		switch taskType {
		case task.TypeUpdate:
			instance, err = requireCurrentVersion(ctx, server.db, serviceName, node, desiredVersion{serviceDir, params.Fingerprint})
		case task.TypeBackup, task.TypeRestart, task.TypeImageCheck, task.TypeStop:
			instance, err = server.db.GetServiceInstanceSnapshot(ctx, serviceName, node)
		default:
			continue
		}
		if err != nil {
			return nil, rpcError(connect.CodeFailedPrecondition, err)
		}
		if options.RetryRevision != "" && instance.Consistency != nil && instance.Consistency.RepoRevision == instance.AppliedRevision {
			check := instance.Consistency
			checkFiles := taskType == task.TypeRestart || taskType == task.TypeBackup || taskType == task.TypeImageCheck || options.PrepareBackup
			if (checkFiles && check.Files.Status == store.ConsistencyDrifted) || (taskType == task.TypeImageCheck && check.Compose.Status == store.ConsistencyDrifted) {
				return nil, connect.Errorf(connect.CodeFailedPrecondition, "service %q has drifted on node %q", serviceName, node)
			}
		}
		applied[node] = instance
		groups[instance.AppliedFingerprint] = append(groups[instance.AppliedFingerprint], node)
	}
	discovery := make(map[string]serviceTaskCreateOptions)
	taskSource := options.Source
	if taskSource == "" {
		taskSource = task.SourceCLI
	}
	preparing := options.PrepareBackup || options.PrepareRepoEdit
	pendingTasks := make([]task.Record, 0, len(targetNodeIDs))
	for _, nodeID := range targetNodeIDs {
		nodeParams, revision := params, repoRevision
		instance := applied[nodeID]
		if instance.AppliedRevision != "" {
			nodeParams.AppliedRevision = instance.AppliedRevision
			nodeParams.AppliedFingerprint = instance.AppliedFingerprint
		}
		if taskType == task.TypeStop {
			identity := service
			owner := recovery[nodeID]
			// A failed startup can leave a switched project without trusted Applied, even on a declared node.
			if instance.ApplicationUnknown && owner.TaskID == "" {
				owner, err = server.db.RecoveryTarget(ctx, serviceName, nodeID)
				if err != nil {
					return nil, rpcError(connect.CodeInternal, err)
				}
			}
			if owner.TaskID != "" {
				pinned, err := taskParams(owner.ParamsJSON)
				if err != nil {
					return nil, rpcError(connect.CodeInternal, err)
				}
				revision = owner.RepoRevision
				nodeParams.ServiceDir, nodeParams.StopProject, nodeParams.CaddyReloadDir = pinned.ServiceDir, pinned.StopProject, pinned.CaddyReloadDir
				nodeParams.Fingerprint = pinned.Fingerprint
				if owner.Type == task.TypeMigrate {
					nodeParams.Fingerprint = pinned.AppliedFingerprint
				}
			} else {
				if local, err := appliedService(server.cfg, instance); err == nil {
					identity = local
					nodeParams.ServiceDir, revision = instance.AppliedServiceDir, instance.AppliedRevision
				}
				nodeParams.Fingerprint = instance.AppliedFingerprint
				if nodeParams.Fingerprint == "" {
					// Failure to render must not prevent stopping a known project.
					nodeParams.Fingerprint, _ = serviceFingerprint(ctx, server.cfg, revision, nodeParams.ServiceDir)
				}
				nodeParams.StopProject = repo.ComposeProjectName(identity.Meta.ProjectName, identity.Name)
				nodeParams.CaddyReloadDir, err = caddyReloadDir(server.cfg, server.availableNodeIDs, identity)
				if err != nil {
					return nil, err
				}
			}
			nodeParams.PublishService = true
		}
		if taskType == task.TypeBackup || taskType == task.TypeRestart || taskType == task.TypeImageCheck {
			local, err := appliedService(server.cfg, instance)
			if err != nil {
				return nil, rpcError(connect.CodeFailedPrecondition, err)
			}
			revision, nodeParams.ServiceDir, nodeParams.Fingerprint = instance.AppliedRevision, instance.AppliedServiceDir, instance.AppliedFingerprint
			if options.RetryRevision != "" && (options.RetryFingerprint != instance.AppliedFingerprint || options.RetryServiceDir != instance.AppliedServiceDir) {
				return nil, connect.NewError(connect.CodeFailedPrecondition, "applied configuration changed; start a new action")
			}
			switch taskType {
			case task.TypeRestart:
				nodeParams.StopProject = repo.ComposeProjectName(local.Meta.ProjectName, local.Name)
				if local.Meta.IsConfigInfra() {
					return nil, connect.Errorf(connect.CodeFailedPrecondition, "service %q declares infra.config and cannot be restarted", service.Name)
				}
			case task.TypeBackup:
				nodeParams.DataNames, err = repo.ValidateRequestedBackupDataNames(local, dataNames)
				if err != nil {
					return nil, rpcError(connect.CodeFailedPrecondition, err)
				}
			case task.TypeImageCheck:
				if !canCheckServiceImages(local) {
					return nil, connect.Errorf(connect.CodeFailedPrecondition, "service %q does not enable image update checks", service.Name)
				}
				if options.RetryRevision != "" {
					break
				}
				nodeParams.DiscoveryNodes = groups[instance.AppliedFingerprint]
				check, ok := discovery[instance.AppliedFingerprint]
				if !ok {
					check = options
					if err := collectForgeImageCandidates(ctx, server.cfg, local, &check); err != nil {
						return nil, rpcError(connect.CodeFailedPrecondition, err)
					}
					discovery[instance.AppliedFingerprint] = check
				}
				nodeParams.ImageNames, nodeParams.ForgeCandidates, nodeParams.ForgeCandidateSources = check.ImageNames, check.ForgeCandidates, check.ForgeCandidateSources
			}
		}
		if taskType == task.TypeBackup || options.PrepareBackup {
			if err := pinAppliedRustic(ctx, server.db, server.cfg, nodeID, &nodeParams); err != nil {
				return nil, rpcError(connect.CodeFailedPrecondition, err)
			}
		}
		paramsJSON, err := json.Marshal(nodeParams)
		if err != nil {
			return nil, rpcError(connect.CodeInternal, err)
		}
		taskID := uuid.NewString()
		pendingTasks = append(pendingTasks, task.Record{
			TaskID:          taskID,
			Type:            taskType,
			Source:          taskSource,
			TriggeredBy:     triggeredBy,
			ServiceName:     service.Name,
			NodeID:          nodeID,
			ParamsJSON:      string(paramsJSON),
			RepoRevision:    revision,
			AttemptOfTaskID: options.AttemptOfTaskID,
			CreatedAt:       derefTime(options.CreatedAt),
			LogPath:         filepath.Join(server.cfg.LogDir, "tasks", taskID+".log"),
			DedupeKey:       dedupeTaskKey(options.DedupeKey, nodeID),
		})
		if preparing {
			pending := &pendingTasks[len(pendingTasks)-1]
			now := time.Now().UTC()
			pending.Status, pending.ExecutionState, pending.StartedAt = task.StatusRunning, task.ExecutionPreparing, &now
		}
	}
	return pendingTasks, nil
}

func (server *serviceCommandServer) admitServiceTasks(ctx context.Context, pendingTasks []task.Record, dedupeKey string) ([]task.Record, error) {
	if pendingTasks[0].OperationID == "" {
		operationID := uuid.NewString()
		for i := range pendingTasks {
			pendingTasks[i].OperationID = operationID
		}
	}
	for _, pending := range pendingTasks {
		if pending.ExecutionState != task.ExecutionPreparing {
			if err := os.WriteFile(pending.LogPath, nil, 0o600); err != nil {
				return nil, rpcError(connect.CodeInternal, fmt.Errorf("create task log file: %w", err))
			}
		}
	}
	createdTasks, err := server.db.CreateTasksIfNoActiveServiceInstanceTasks(ctx, pendingTasks)
	if err != nil {
		for _, pending := range pendingTasks {
			_ = os.Remove(pending.LogPath)
		}
		if dedupeKey != "" && pendingTasks[0].ExecutionState != task.ExecutionPreparing {
			nodes := make([]string, len(pendingTasks))
			for i, r := range pendingTasks {
				nodes[i] = r.NodeID
			}
			existing, lookupErr := existingServiceTasks(ctx, server.db, dedupeKey, nodes)
			if lookupErr != nil {
				return nil, rpcError(connect.CodeInternal, lookupErr)
			}
			if len(existing) != 0 {
				return existing, nil
			}
		}
		return nil, connectTaskAdmissionError(err)
	}
	notifyTaskQueue(server.taskQueue)
	return createdTasks, nil
}

func existingServiceTasks(ctx context.Context, db *store.DB, key string, nodes []string) ([]task.Record, error) {
	records := make([]task.Record, 0, len(nodes))
	for _, node := range nodes {
		record, err := db.GetTaskByDedupeKey(ctx, dedupeTaskKey(key, node))
		if errors.Is(err, store.ErrTaskNotFound) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		records = append(records, record)
	}
	return records, nil
}

func dedupeTaskKey(base, nodeID string) string {
	if base == "" {
		return ""
	}
	return base + ":" + nodeID
}

func runServiceActionResponse(records []task.Record, repoWrite *repoWriteResult) *controllerv1.RunServiceActionResponse {
	response := &controllerv1.RunServiceActionResponse{Tasks: make([]*controllerv1.TaskActionResponse, 0, len(records))}
	for _, record := range records {
		response.Tasks = append(response.Tasks, taskActionResponse(record))
	}
	if repoWrite != nil {
		response.RepoWrite = repoWriteResultMessage(*repoWrite)
	}
	return response
}
