package controller

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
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

type serviceCommands struct {
	db               *store.DB
	cfg              *config.ControllerConfig
	availableNodeIDs map[string]struct{}
	taskQueue        *taskQueueNotifier
	catalog          *catalogWorkspace
}

func newServiceCommandServer(catalog *catalogWorkspace, taskQueue *taskQueueNotifier) *serviceCommandServer {
	return (*serviceCommandServer)(newServiceCommands(catalog, taskQueue))
}

func newServiceCommands(catalog *catalogWorkspace, taskQueue *taskQueueNotifier) *serviceCommands {
	return &serviceCommands{db: catalog.db, cfg: catalog.cfg, availableNodeIDs: catalog.availableNodeIDs, taskQueue: taskQueue, catalog: catalog}
}

type serviceCommandServer serviceCommands

func (server *serviceCommandServer) RunServiceAction(ctx context.Context, req *controllerv1.RunServiceActionRequest) (*controllerv1.RunServiceActionResponse, error) {
	if req.GetServiceName() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "service_name is required")
	}

	if req.GetAction() == controllerv1.ServiceAction_SERVICE_ACTION_DEPLOY {
		release := server.catalog.beginRead()
		defer release()
	}
	commands := (*serviceCommands)(server)
	source := requestTaskSource(ctx)
	nodes := req.GetNodeIds()
	var kind task.Type
	var data []string
	switch req.GetAction() {
	case controllerv1.ServiceAction_SERVICE_ACTION_DEPLOY:
		kind = task.TypeDeploy
	case controllerv1.ServiceAction_SERVICE_ACTION_UPDATE:
		update := serviceUpdate{
			useAllDetected: req.GetUseAllDetectedImageUpdates(), backupBeforeUpdate: req.BackupBeforeUpdate,
			baseRevision: req.GetBaseRevision(), commitMessage: req.GetCommitMessage(),
		}
		for _, selection := range req.GetImageUpdates() {
			update.selections = append(update.selections, imageUpdateSelection{
				ImageName: selection.GetImageName(), TargetTag: selection.GetTargetTag(), UseDetected: selection.GetUseDetected(),
			})
		}
		options := serviceTaskCreateOptions{Source: source, ComposeRecreateMode: composeRecreateModeParam(task.TypeUpdate, req.GetComposeRecreateMode())}
		created, write, err := commands.updateService(ctx, req.ServiceName, nodes, options, update)
		if err != nil {
			return nil, err
		}
		return runServiceActionResponse(created, write), nil
	case controllerv1.ServiceAction_SERVICE_ACTION_STOP:
		kind = task.TypeStop
	case controllerv1.ServiceAction_SERVICE_ACTION_RESTART:
		kind = task.TypeRestart
	case controllerv1.ServiceAction_SERVICE_ACTION_BACKUP:
		kind, data = task.TypeBackup, req.GetDataNames()
	case controllerv1.ServiceAction_SERVICE_ACTION_DNS_UPDATE:
		kind, nodes = task.TypeDNSUpdate, nil
	case controllerv1.ServiceAction_SERVICE_ACTION_CADDY_SYNC:
		kind = task.TypeCaddySync
	case controllerv1.ServiceAction_SERVICE_ACTION_CLOUDFLARE_TUNNEL_SYNC:
		created, err := commands.syncCloudflareTunnel(ctx, req.ServiceName, source)
		if err != nil {
			return nil, err
		}
		return runServiceActionResponse([]task.Attempt{created}, nil), nil
	case controllerv1.ServiceAction_SERVICE_ACTION_IMAGE_CHECK:
		kind = task.TypeImageCheck
	default:
		return nil, connect.NewError(connect.CodeInvalidArgument, "action is required")
	}
	options := serviceTaskCreateOptions{Source: source, ComposeRecreateMode: composeRecreateModeParam(kind, req.GetComposeRecreateMode())}
	if kind == task.TypeDeploy {
		options.BaseRevision = req.GetBaseRevision()
	}
	created, err := commands.createServiceTasksWithOptions(ctx, req.ServiceName, nodes, kind, data, options)
	if err != nil {
		return nil, err
	}
	return runServiceActionResponse(created, nil), nil
}

type imageUpdateSelection struct {
	ImageName, TargetTag string
	UseDetected          bool
}

type serviceUpdate struct {
	selections                  []imageUpdateSelection
	useAllDetected              bool
	backupBeforeUpdate          *bool
	baseRevision, commitMessage string
}

func (server *serviceCommands) updateService(ctx context.Context, name string, nodes []string, options serviceTaskCreateOptions, update serviceUpdate) ([]task.Attempt, *repoWriteResult, error) {
	service, _, err := server.currentService(ctx, name, update.baseRevision)
	if err != nil {
		return nil, nil, err
	}
	options.BaseRevision = service.Commit
	if len(update.selections) > 0 || update.useAllDetected {
		return server.runServiceUpdateWithImageSelections(ctx, service, nodes, options, update)
	}
	backup := effectiveBackupBeforeUpdate(server.cfg, service.Meta.Update, nil, update.backupBeforeUpdate)
	return server.prepareServiceUpdate(ctx, service, nodes, options, backup, update.backupBeforeUpdate)
}

type serviceTaskCreateOptions struct {
	AttemptOfTaskID       string
	Source                task.Source
	CreatedAt             *time.Time
	ComposeRecreateMode   string
	ImageNames            []string
	ImageCheckBatchID     string
	ImageCheckID          string
	ForgeCandidates       map[string][]string
	ForgeCandidateSources map[string]map[string][]string
	DedupeKey             string
	BaseRevision          string
	Preparation           *task.Update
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

func imageUpdateSelectionNames(selections []imageUpdateSelection) []string {
	if len(selections) == 0 {
		return nil
	}
	names := make([]string, 0, len(selections))
	seen := make(map[string]struct{}, len(selections))
	for _, selection := range selections {
		name := strings.TrimSpace(selection.ImageName)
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

func (server *serviceCommands) runServiceUpdateWithImageSelections(ctx context.Context, service repo.Service, nodeIDs []string, options serviceTaskCreateOptions, update serviceUpdate) ([]task.Attempt, *repoWriteResult, error) {
	targetNodeIDs, err := resolveTargetNodeIDs(service, nodeIDs)
	if err != nil {
		return nil, nil, rpcError(connect.CodeFailedPrecondition, err)
	}
	if (update.useAllDetected || imageSelectionsUseDetected(update.selections)) && !sameNodeSet(targetNodeIDs, service.TargetNodes) {
		return nil, nil, connect.NewError(connect.CodeFailedPrecondition, "detected image updates require all service target nodes")
	}
	planned, err := server.planRequestedServiceImageUpdates(ctx, service, targetNodeIDs, update.selections, update.useAllDetected)
	if err != nil {
		return nil, nil, err
	}
	if images := repoBackedPlannedImageUpdates(planned); len(images) > 0 {
		if strings.TrimSpace(update.baseRevision) == "" {
			return nil, nil, connect.NewError(connect.CodeInvalidArgument, "base_revision is required for repo-backed image updates")
		}
		if strings.TrimSpace(update.commitMessage) == "" {
			return nil, nil, connect.NewError(connect.CodeInvalidArgument, "commit_message is required for repo-backed image updates")
		}
		options.BaseRevision = update.baseRevision
		options.Preparation = &task.Update{Images: images, CommitMessage: update.commitMessage, TargetCount: len(targetNodeIDs)}
	}
	options.ImageNames = imageUpdateSelectionNames(update.selections)
	options.DedupeKey = imageCheckUpdateKey(options.ImageCheckBatchID)
	backup := serviceImageUpdatesNeedBackup(server.cfg, service.Meta.Update, service.Meta.Update.Images, planned, update.selections, update.backupBeforeUpdate)
	return server.prepareServiceUpdate(ctx, service, targetNodeIDs, options, backup, update.backupBeforeUpdate)
}

func imageSelectionsUseDetected(selections []imageUpdateSelection) bool {
	for _, selection := range selections {
		if selection.UseDetected {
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

func (server *serviceCommands) planRequestedServiceImageUpdates(ctx context.Context, service repo.Service, targetNodeIDs []string, selections []imageUpdateSelection, useAllDetected bool) ([]task.ImageUpdate, error) {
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
	planned := make([]task.ImageUpdate, 0)
	explicitNames := make(map[string]struct{}, len(selections))
	for _, selection := range selections {
		if imageName := strings.TrimSpace(selection.ImageName); imageName != "" {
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
				planned = append(planned, task.ImageUpdate{ImageName: imageName})
				continue
			}
			if check.CandidateTag == "" {
				return nil, connect.Errorf(connect.CodeFailedPrecondition, "detected image update %q is missing candidate_tag", imageName)
			}
			planned = append(planned, task.ImageUpdate{ImageName: imageName, Tag: check.CandidateTag, Digest: check.CandidateDigest, RepoBacked: true})
		}
	}
	seen := make(map[string]struct{}, len(selections))
	for _, selection := range selections {
		imageName := strings.TrimSpace(selection.ImageName)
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
			if selection.TargetTag != "" || selection.UseDetected {
				return nil, connect.Errorf(connect.CodeInvalidArgument, "mutable image update %q does not accept target_tag or use_detected", imageName)
			}
			planned = append(planned, task.ImageUpdate{ImageName: imageName})
			continue
		}
		tag := strings.TrimSpace(selection.TargetTag)
		digest := ""
		if selection.UseDetected {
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
		if !selection.UseDetected && reference.TagRegexp.FindString(tag) != tag {
			return nil, connect.NewError(connect.CodeInvalidArgument, "invalid image update target_tag")
		}
		planned = append(planned, task.ImageUpdate{ImageName: imageName, Tag: tag, Digest: digest, RepoBacked: true})
	}
	if useAllDetected && len(selections) == 0 && len(planned) == 0 {
		return nil, connect.Errorf(connect.CodeFailedPrecondition, "service %q does not have any detected image updates", service.Name)
	}
	return planned, nil
}

func repoBackedPlannedImageUpdates(planned []task.ImageUpdate) []task.ImageUpdate {
	repoBacked := make([]task.ImageUpdate, 0, len(planned))
	for _, update := range planned {
		if update.RepoBacked {
			repoBacked = append(repoBacked, update)
		}
	}
	return repoBacked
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

func serviceImageUpdatesNeedBackup(cfg *config.ControllerConfig, update *repo.UpdateConfig, images map[string]repo.ImageUpdateConfig, planned []task.ImageUpdate, selections []imageUpdateSelection, requestOverride *bool) bool {
	seen := make(map[string]struct{}, len(planned)+len(selections))
	for _, plan := range planned {
		seen[plan.ImageName] = struct{}{}
	}
	for _, selection := range selections {
		if name := strings.TrimSpace(selection.ImageName); name != "" {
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
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	command := exec.CommandContext(ctx, "docker", "buildx", "imagetools", "inspect", "--format", "{{.Manifest.Digest}}", imageRef) //nolint:gosec
	// The buildx plugin can outlive the Docker CLI and keep its output pipes open.
	command.WaitDelay = 2 * time.Second
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return "", fmt.Errorf("docker buildx imagetools inspect failed for %q: %w %s", imageRef, err, strings.TrimSpace(stderr.String()))
	}
	digest := strings.TrimSpace(stdout.String())
	if digest == "" || digest == "<no value>" {
		return "", fmt.Errorf("docker buildx imagetools inspect did not return a digest for %q", imageRef)
	}
	return digest, nil
}

func (server *serviceCommands) createServiceTaskWithOptions(ctx context.Context, serviceName string, nodeIDs []string, kind task.Type, dataNames []string, options serviceTaskCreateOptions) (task.Attempt, error) {
	created, err := server.createServiceTasksWithOptions(ctx, serviceName, nodeIDs, kind, dataNames, options)
	if err != nil {
		return task.Attempt{}, err
	}
	return created[0], nil
}

func (server *serviceCommands) createServiceTasksWithOptions(ctx context.Context, serviceName string, nodeIDs []string, kind task.Type, dataNames []string, options serviceTaskCreateOptions) ([]task.Attempt, error) {
	plans, err := server.prepareServiceTasks(ctx, serviceName, nodeIDs, kind, dataNames, options)
	if err != nil {
		return nil, err
	}
	return server.admitServiceTasks(ctx, task.Operation{Type: kind, ServiceName: serviceName, ImageCheckID: options.ImageCheckID}, plans, options.DedupeKey)
}

// Only new checks need discovery. Retry reuses the original batch and its pinned candidates.
func (server *serviceCommands) prepareServiceTasks(ctx context.Context, name string, nodes []string, kind task.Type, data []string, options serviceTaskCreateOptions) ([]serviceTaskPlan, error) {
	plans, err := server.planServiceTasks(ctx, name, nodes, kind, data, options)
	if err != nil || kind != task.TypeImageCheck || options.RetryRevision != "" {
		return plans, err
	}
	batch := options.ImageCheckBatchID
	if batch == "" {
		batch = uuid.NewString()
	}
	discovery := make(map[string]serviceTaskCreateOptions)
	for i := range plans {
		p := &plans[i]
		check, ok := discovery[p.Plan.Fingerprint]
		if !ok {
			check = options
			if err := collectForgeImageCandidates(ctx, server.cfg, *p.discovery, &check); err != nil {
				return nil, rpcError(connect.CodeFailedPrecondition, err)
			}
			discovery[p.Plan.Fingerprint] = check
		}
		p.Plan.ImageCheckBatchID = batch
		p.Plan.ImageNames, p.Plan.ForgeCandidates, p.Plan.ForgeCandidateSources = check.ImageNames, check.ForgeCandidates, check.ForgeCandidateSources
	}
	return plans, nil
}

func (server *serviceCommands) admitServiceTasks(ctx context.Context, op task.Operation, plans []serviceTaskPlan, dedupeKey string) ([]task.Attempt, error) {
	triggeredBy, _ := rpcutil.BearerSubject(ctx)
	pendingTasks := make([]task.Attempt, len(plans))
	for i, plan := range plans {
		r := plan.Attempt
		r.TaskID, r.TriggeredBy = uuid.NewString(), triggeredBy
		r.LogPath = filepath.Join(server.cfg.LogDir, "tasks", r.TaskID+".log")
		if plan.Plan.UpdateBackup || plan.Plan.UpdateRepoEdit {
			now := time.Now().UTC()

			r.Status, r.Phase, r.StartedAt = task.StatusRunning, task.PhasePreparing, &now
		}
		pendingTasks[i] = r
	}
	if op.Round == 0 {
		op.Source, op.TriggeredBy, op.CreatedAt = pendingTasks[0].Source, pendingTasks[0].TriggeredBy, pendingTasks[0].CreatedAt
	}
	createdTasks, err := admitOperation(ctx, server.db, op, pendingTasks, store.TaskAdmissionConstraints{})
	if err != nil {
		if dedupeKey != "" && pendingTasks[0].Phase != task.PhasePreparing {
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
	server.taskQueue.Notify()
	return createdTasks, nil
}

func existingServiceTasks(ctx context.Context, db *store.DB, key string, nodes []string) ([]task.Attempt, error) {
	records := make([]task.Attempt, 0, len(nodes))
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

func runServiceActionResponse(records []task.Attempt, repoWrite *repoWriteResult) *controllerv1.RunServiceActionResponse {
	response := &controllerv1.RunServiceActionResponse{Attempts: make([]*controllerv1.OperationActionResponse, 0, len(records))}
	for _, record := range records {
		response.Attempts = append(response.Attempts, taskActionResponse(record))
	}
	if repoWrite != nil {
		response.RepoWrite = repoWriteResultMessage(*repoWrite)
	}
	return response
}
