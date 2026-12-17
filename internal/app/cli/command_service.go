package cli

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"connectrpc.com/connect/v2"
	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"github.com/spf13/cobra"
)

func (application *app) serviceCommand() *cobra.Command {
	cmd := group("service <service> [action]", "List/create services or target one service by name", application.serviceListCommand(), application.serviceCreateCommand())
	cmd.ValidArgsFunction = application.complete(application.completeServiceNames)
	cmd.Example = `  composia service create vaultwarden
  composia service vaultwarden
  composia service vaultwarden edit docker-compose.yaml
  composia service vaultwarden up
  composia service vaultwarden exec`
	target := application.serviceGetCommand()
	target.AddCommand(
		application.serviceEditCommand(),
		application.serviceUpdateCandidatesCommand(),
		application.serviceActionCommand("up", "Deploy a service. By default this follows operation logs and waits for all nodes; use --detach to return immediately.", `  composia service vaultwarden up
  composia service vaultwarden up --node miniserver
  composia service vaultwarden up --detach`),
		application.serviceActionCommand("down", "Stop a service. By default this waits for the stop task; use --detach to return immediately.", `  composia service vaultwarden down
  composia service vaultwarden down --node miniserver`),
		application.serviceActionCommand(actionUpdate, "Run an image update for a service. You can select detected updates, force all detected updates, or set explicit image tags.", `  composia service vaultwarden update
  composia service vaultwarden update --all-detected
  composia service vaultwarden update --set-image app=1.2.3`),
		application.serviceActionCommand(actionRestart, "Restart a service and wait for the task by default.", `  composia service vaultwarden restart
  composia service vaultwarden restart --node miniserver`),
		application.serviceActionCommand("backup", "Create a backup for a service or one data entry defined in composia-meta.yaml.", `  composia service vaultwarden backup
  composia service vaultwarden backup --data app-data`),
		application.serviceActionCommand("image-check", "Check configured service images for available updates.", `  composia service vaultwarden image-check
  composia service vaultwarden image-check --node miniserver`),
		application.serviceActionCommand("dns-update", "Run the DNS update task for a service.", `  composia service vaultwarden dns-update`),
		application.serviceActionCommand("caddy-sync", "Regenerate and sync Caddy files for a service.", `  composia service vaultwarden caddy-sync`),
		application.serviceActionCommand("tunnel-sync", "Sync Cloudflare Tunnel ingress and DNS for a service.", `  composia service vaultwarden tunnel-sync`),
		application.serviceMigrateCommand(),
		application.serviceLogsCommand(),
		application.servicePSCommand(),
		application.serviceExecCommand(),
	)
	addTarget(cmd, target)
	return cmd
}

func (application *app) serviceCreateCommand() *cobra.Command {
	cmd := command("create <name>", "Create a new top-level service workspace with empty docker-compose.yaml and composia-meta.yaml files.", cobra.ExactArgs(1))
	message := addMessageFlag(cmd)

	cmd.Example = `  composia service create vaultwarden
  composia service create --message 'create vaultwarden service' vaultwarden`
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		folder, err := normalizeServiceRelativePath(args[0])
		if err != nil {
			return err
		}
		if folder == "" || strings.Contains(folder, "/") {
			return errors.New("service name must be a single top-level folder")
		}
		commitMessage := *message
		if commitMessage == "" {
			commitMessage = "create service " + folder
		}
		baseRevision, err := application.currentRepoRevision()
		if err != nil {
			return err
		}
		composePath := serviceRepoPath(folder, "docker-compose.yaml")
		metaPath := serviceRepoPath(folder, "composia-meta.yaml")
		write, err := application.client.repoCommands.CreateRepoServiceFolder(application.ctx, &controllerv1.CreateRepoServiceFolderRequest{Path: folder, BaseRevision: baseRevision, CommitMessage: commitMessage})
		if err != nil {
			return repoWriteError(err)
		}
		if application.isJSONOutput() {
			return application.printMessage(write)
		}
		if err := application.writeKV([][2]string{
			{"folder", folder},
			{"compose", composePath},
			{"meta", metaPath},
		}); err != nil {
			return err
		}
		return application.printRepoWriteMessage(write)
	}
	return cmd
}

func (application *app) serviceEditCommand() *cobra.Command {
	cmd := command("edit <path>", "Edit a service repo file in your editor. The path is relative to the service directory and is used literally.", cobra.ExactArgs(1))
	message := addMessageFlag(cmd)

	cmd.Example = `  composia service vaultwarden edit docker-compose.yaml
  composia service vaultwarden edit composia-meta.yaml
  composia service vaultwarden edit caddy/Caddyfile`
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		serviceName := cmd.Parent().Use
		folder, err := application.resolveServiceFolder(serviceName)
		if err != nil {
			return err
		}
		filePath, err := normalizeServiceRelativePath(args[0])
		if err != nil {
			return err
		}
		return application.editServiceRepoFile(folder, filePath, *message)
	}
	return cmd
}

func (application *app) serviceUpdateCandidatesCommand() *cobra.Command {
	cmd := command("updates", "Show detected image update candidates for a service.", cobra.NoArgs)
	fs := cmd.Flags()
	nodeID := fs.String("node", "", "node ID filter")

	cmd.Example = `  composia service vaultwarden updates
  composia service vaultwarden updates --node miniserver`
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		serviceName := cmd.Parent().Use
		response, err := application.client.services.GetServiceImageUpdateChecks(application.ctx, &controllerv1.GetServiceImageUpdateChecksRequest{ServiceName: serviceName, NodeId: *nodeID})
		if err != nil {
			return err
		}
		if application.isJSONOutput() {
			return application.printMessage(response)
		}
		rows := make([][]string, 0, len(response.GetChecks()))
		for _, check := range response.GetChecks() {
			rows = append(rows, []string{
				check.GetNodeId(),
				check.GetImageName(),
				check.GetPolicyType(),
				check.GetCurrentTag(),
				check.GetCandidateTag(),
				boolText(check.GetUpdateAvailable()),
				check.GetCheckStatus(),
				check.GetCheckedAt(),
			})
		}
		return application.writeTable([]string{"NODE", "IMAGE", "POLICY", "CURRENT", "CANDIDATE", "AVAILABLE", "STATUS", "CHECKED"}, rows)
	}
	return cmd
}

func (application *app) serviceListCommand() *cobra.Command {
	cmd := command("list", "List declared and discovered services with runtime status and instance counts.", cobra.NoArgs)
	fs := cmd.Flags()
	status := fs.String("status", "", "runtime status filter")
	pageSize, page := addPageFlags(cmd)

	cmd.Example = `  composia service list
  composia service list --status running`
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		response, err := application.client.services.ListServices(application.ctx, &controllerv1.ListServicesRequest{RuntimeStatus: *status, PageSize: *pageSize, Page: *page})
		if err != nil {
			return err
		}
		if application.isJSONOutput() {
			return application.printMessage(response)
		}
		rows := make([][]string, 0, len(response.GetServices()))
		for _, service := range response.GetServices() {
			rows = append(rows, []string{
				service.GetName(),
				boolText(service.GetIsDeclared()),
				service.GetRuntimeStatus(),
				uintText(service.GetInstanceCount()),
				uintText(service.GetRunningCount()),
				uintText(service.GetTargetNodeCount()),
				service.GetUpdatedAt(),
			})
		}
		if err := application.writeTable([]string{"NAME", "DECLARED", "STATUS", "INSTANCES", "RUNNING", "TARGETS", "UPDATED"}, rows); err != nil {
			return err
		}
		return application.writeCount("total_count", response.GetTotalCount())
	}
	return cmd
}

func (application *app) serviceGetCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "<service>", Short: "Show one service. Add an action after the service name to edit, deploy, read logs, or enter a container."}
	fs := cmd.Flags()
	includeContainers := fs.Bool("containers", false, "include per-instance containers")
	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if len(args) > 0 {
			return fmt.Errorf("unknown action %q for service %q", args[0], cmd.Use)
		}
		return nil
	}

	cmd.Example = `  composia service vaultwarden
  composia service vaultwarden --containers
  composia service vaultwarden up`
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		serviceName := cmd.Use
		response, err := application.client.services.GetService(application.ctx, &controllerv1.GetServiceRequest{ServiceName: serviceName, IncludeContainers: *includeContainers})
		if err != nil {
			return err
		}
		if application.isJSONOutput() {
			return application.printMessage(response)
		}
		return application.printServiceDetail(response)
	}
	return cmd
}

func (application *app) editServiceRepoFile(folder string, filePath string, message string) error {
	repoPath := serviceRepoPath(folder, filePath)
	baseRevision, err := application.currentRepoRevision()
	if err != nil {
		return err
	}
	content := ""
	fileResponse, err := application.client.repos.GetRepoFile(application.ctx, &controllerv1.GetRepoFileRequest{Path: repoPath})
	if err == nil {
		content = fileResponse.GetContent()
	} else if connect.CodeOf(err) != connect.CodeNotFound {
		return err
	}
	updatedContent, changed, err := editText(application.ctx, content, "composia-service-*", 0o600)
	if err != nil {
		return err
	}
	if !changed {
		_, err := fmt.Fprintln(application.out, "unchanged")
		return err
	}
	if message == "" {
		message = "update " + repoPath
	}
	response, err := application.client.repoCommands.UpdateRepoFile(application.ctx, &controllerv1.UpdateRepoFileRequest{Path: repoPath, Content: updatedContent, BaseRevision: baseRevision, CommitMessage: message})
	if err != nil {
		return repoWriteError(err)
	}
	return application.printRepoWriteMessage(response)
}

func addRecreateFlag(cmd *cobra.Command, mode *string) {
	cmd.Flags().StringVar(mode, "recreate", "auto", "compose recreate mode: auto, never, always")
}

func (application *app) serviceActionCommand(actionName, short, examples string) *cobra.Command {
	cmd := command(actionName, short, cobra.NoArgs)
	cmd.Example = examples
	if actionName == "tunnel-sync" {
		cmd.Aliases = []string{"cloudflare-tunnel-sync"}
	}
	fs := cmd.Flags()
	var nodes, dataNames, imageNames, setImages stringListFlag
	var recreateMode string
	var useDetectedImages, useAllDetectedImages, forceBackupBeforeUpdate, skipBackupBeforeUpdate bool
	fs.Var(&nodes, "node", "target node ID; repeat or comma-separate")
	fs.Var(&dataNames, "data", "data entry name for backup-like actions; repeat or comma-separate")
	if actionName == "up" || actionName == actionUpdate {
		addRecreateFlag(cmd, &recreateMode)
	}
	if actionName == actionUpdate {
		fs.Var(&imageNames, "image", "configured image update name; repeat or comma-separate")
		fs.Var(&setImages, "set-image", "configured image update assignment name=tag; repeat or comma-separate")
		fs.BoolVar(&useDetectedImages, "use-detected", false, "apply detected candidate for --image entries")
		fs.BoolVar(&useAllDetectedImages, "all-detected", false, "apply all detected image updates")
		fs.BoolVar(&forceBackupBeforeUpdate, "backup", false, "force backup before update")
		fs.BoolVar(&skipBackupBeforeUpdate, "no-backup", false, "skip backup before update")
	}
	waitOptions := addWaitFlags(cmd)
	detach := fs.Bool("detach", false, "return immediately without waiting")

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		serviceName := cmd.Parent().Use
		action, err := serviceActionFromName(actionName)
		if err != nil {
			return err
		}
		if forceBackupBeforeUpdate && skipBackupBeforeUpdate {
			return errorsWithUsage("--backup and --no-backup cannot be used together", cmd.UseLine())
		}
		if !*detach {
			*waitOptions.wait = true
			if actionName == "up" {
				*waitOptions.follow = true
			}
		}
		composeRecreateMode, err := composeRecreateModeFromName(recreateMode)
		if err != nil {
			return err
		}
		imageUpdates, err := imageUpdateSelections(imageNames, setImages, useDetectedImages)
		if err != nil {
			return err
		}
		var backupBeforeUpdate *bool
		if actionName == actionUpdate {
			switch {
			case forceBackupBeforeUpdate:
				backupBeforeUpdate = boolPtr(true)
			case skipBackupBeforeUpdate:
				backupBeforeUpdate = boolPtr(false)
			}
		}
		baseRevision := ""
		commitMessage := ""
		if action == controllerv1.ServiceAction_SERVICE_ACTION_UPDATE && (len(imageUpdates) > 0 || useAllDetectedImages) {
			head, err := application.client.repos.GetRepoHead(application.ctx, &controllerv1.GetRepoHeadRequest{})
			if err != nil {
				return err
			}
			baseRevision = strings.TrimSpace(head.GetHeadRevision())
			if baseRevision == "" {
				return errors.New("repo head_revision is required for repo-backed image updates")
			}
			commitMessage = "update images for " + serviceName
		}
		response, err := application.client.serviceCommands.RunServiceAction(application.ctx, &controllerv1.RunServiceActionRequest{
			ServiceName:                serviceName,
			Action:                     action,
			NodeIds:                    nodes,
			DataNames:                  dataNames,
			ComposeRecreateMode:        composeRecreateMode,
			ImageUpdates:               imageUpdates,
			UseAllDetectedImageUpdates: useAllDetectedImages,
			BackupBeforeUpdate:         backupBeforeUpdate,
			BaseRevision:               baseRevision,
			CommitMessage:              commitMessage,
		})
		if err != nil {
			return err
		}
		return application.printServiceActionWithWait(response, waitOptions)
	}
	return cmd
}

func (application *app) serviceMigrateCommand() *cobra.Command {
	cmd := command("migrate", "Move an up-to-date instance. Without protected data this moves configuration only.", cobra.NoArgs)
	fs := cmd.Flags()
	sourceNodeID := fs.String("source", "", "source node ID")
	fs.StringVar(sourceNodeID, "from", "", "source node ID")
	targetNodeID := fs.String("target", "", "target node ID")
	fs.StringVar(targetNodeID, "to", "", "target node ID")
	waitOptions := addWaitFlags(cmd)

	cmd.Example = `  composia service vaultwarden migrate --from old-node --to new-node`
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		serviceName := cmd.Parent().Use
		if strings.TrimSpace(*sourceNodeID) == "" {
			return errorsWithUsage("source node is required", cmd.UseLine())
		}
		if strings.TrimSpace(*targetNodeID) == "" {
			return errorsWithUsage("target node is required", cmd.UseLine())
		}
		source, err := application.client.instances.GetServiceInstance(application.ctx, &controllerv1.GetServiceInstanceRequest{ServiceName: serviceName, NodeId: strings.TrimSpace(*sourceNodeID)})
		if err != nil {
			return err
		}
		actions := source.GetInstance().GetActions()
		if !actions.GetMigrate().GetEnabled() {
			return fmt.Errorf("migration is unavailable; check instance get %s %s", serviceName, *sourceNodeID)
		}
		if actions.GetMigrateConfigOnly() {
			if _, err := fmt.Fprintln(application.errOut, "Configuration-only migration: no persistent data will be transferred."); err != nil {
				return err
			}
		}
		response, err := application.client.serviceCommands.MigrateService(application.ctx, &controllerv1.MigrateServiceRequest{
			ServiceName:  serviceName,
			SourceNodeId: strings.TrimSpace(*sourceNodeID),
			TargetNodeId: strings.TrimSpace(*targetNodeID),
		})
		if err != nil {
			return err
		}
		return application.printTaskActionWithWait(response, waitOptions)
	}
	return cmd
}

func (application *app) serviceLogsCommand() *cobra.Command {
	cmd := command("logs", "Stream logs for the latest task of a service. Use --task when you already know the task ID.", cobra.NoArgs)
	fs := cmd.Flags()
	taskID := fs.String("task", "", "task ID to stream instead of resolving the latest service task")
	nodeID := fs.String("node", "", "node ID filter")

	cmd.Example = `  composia service vaultwarden logs
  composia service vaultwarden logs --task task_123`
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		serviceName := cmd.Parent().Use
		if *taskID != "" {
			return application.streamTaskLogs(application.ctx, *taskID, nil)
		}
		request := &controllerv1.ListOperationsRequest{ServiceName: []string{serviceName}, PageSize: 1, Page: 1}
		if strings.TrimSpace(*nodeID) != "" {
			request.NodeId = []string{strings.TrimSpace(*nodeID)}
		}
		response, err := application.client.tasks.ListOperations(application.ctx, request)
		if err != nil {
			return err
		}
		tasks := response.GetOperations()
		if len(tasks) == 0 {
			return fmt.Errorf("no tasks found for service %q", serviceName)
		}
		return application.streamTaskLogs(application.ctx, tasks[0].GetOperationId(), nil)
	}
	return cmd
}

func (application *app) servicePSCommand() *cobra.Command {
	cmd := command("ps", "List containers that belong to a service, including node, container ID, image, state, and compose service name.", cobra.NoArgs)

	cmd.Example = `  composia service vaultwarden ps`
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		serviceName := cmd.Parent().Use
		response, err := application.client.services.GetService(application.ctx, &controllerv1.GetServiceRequest{ServiceName: serviceName, IncludeContainers: true})
		if err != nil {
			return err
		}
		if application.isJSONOutput() {
			return application.printMessage(response)
		}
		rows := serviceContainerRows(response.GetInstances())
		return application.writeTable([]string{"NODE", "CONTAINER", "NAME", "IMAGE", "STATE", "STATUS", "SERVICE"}, rows)
	}
	return cmd
}

func (application *app) serviceExecCommand() *cobra.Command {
	cmd := command("exec [flags] [command] [args...]", "Open a shell or run a command inside a service container. It auto-resolves the node and container when there is only one match.", cobra.ArbitraryArgs)
	cmd.Example = `  composia service vaultwarden exec
  composia service vaultwarden exec /bin/bash
  composia service vaultwarden exec --container app sh
  composia service vaultwarden exec --no-tty env`
	nodeID := cmd.Flags().String("node", "", "node ID filter")
	containerName := cmd.Flags().String("container", "", "container ID, name, or compose service")
	noTTY := cmd.Flags().Bool("no-tty", false, "run without an interactive terminal")
	timeout, maxOutput := addExecFlags(cmd)
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if len(args) == 0 {
			args = []string{"/bin/sh"}
		}
		target, err := application.resolveServiceExecTarget(cmd.Parent().Use, strings.TrimSpace(*nodeID), strings.TrimSpace(*containerName))
		if err != nil {
			return err
		}
		if !*noTTY {
			return application.runContainerExecTTY(target.nodeID, target.containerID, args, 24, 80)
		}
		return application.runExec("service", &controllerv1.RunContainerExecRequest{NodeId: target.nodeID, ContainerId: target.containerID, Command: args, MaxOutputBytes: *maxOutput}, *timeout)
	}
	return cmd
}

func (application *app) printServiceDetail(service *controllerv1.GetServiceResponse) error {
	if err := application.writeKV([][2]string{
		{"name", service.GetName()},
		{"runtime_status", service.GetRuntimeStatus()},
		{"updated_at", service.GetUpdatedAt()},
		{"nodes", strings.Join(service.GetNodes(), ",")},
		{"enabled", boolText(service.GetEnabled())},
		{"directory", service.GetDirectory()},
		{"migrate_config_only", boolText(service.GetActions().GetMigrateConfigOnly())},
	}); err != nil {
		return err
	}
	if err := application.printServiceCapabilities(service.GetActions()); err != nil {
		return err
	}
	instances := service.GetInstances()
	if len(instances) == 0 {
		return nil
	}
	if _, err := fmt.Fprintln(application.out); err != nil {
		return err
	}
	rows := make([][]string, 0, len(instances))
	for _, instance := range instances {
		consistency := instance.GetConsistency()
		files, compose := consistency.GetFiles().GetStatus(), consistency.GetCompose().GetStatus()
		if files == "" {
			files = "unknown"
		}
		if compose == "" {
			compose = "unknown"
		}
		rows = append(rows, []string{
			instance.GetServiceName(),
			instance.GetNodeId(),
			instance.GetRuntimeStatus(),
			boolText(instance.GetIsDeclared()),
			strconv.Itoa(len(instance.GetContainers())),
			instance.GetUpdatedAt(),
			instance.GetVersion().GetStatus(), instance.GetVersion().GetAppliedRevision(),
			files, compose, consistency.GetCheckedAt(), consistency.GetRepoRevision(), consistency.GetAttemptId(),
			strings.Join(consistency.GetFiles().GetReasons(), "; "), strings.Join(consistency.GetCompose().GetReasons(), "; "),
		})
	}
	return application.writeTable([]string{"SERVICE", "NODE", "STATUS", "DECLARED", "CONTAINERS", "UPDATED", "CONFIG", "APPLIED REVISION", "RECENT FILES", "RECENT COMPOSE", "CHECKED AT", "REVISION", "CHECK TASK", "FILE REASONS", "COMPOSE REASONS"}, rows)
}

func (application *app) printServiceCapabilities(actions *controllerv1.ServiceActionCapabilities) error {
	if actions == nil {
		return nil
	}
	return application.writeTable([]string{"ACTION", "ENABLED", "REASON"}, [][]string{
		capabilityRow("restart", actions.GetRestart()),
		capabilityRow("backup", actions.GetBackup()),
		capabilityRow("restore", actions.GetRestore()),
		capabilityRow("image_check", actions.GetImageCheck()),
		capabilityRow("update", actions.GetUpdate()),
		capabilityRow("migrate", actions.GetMigrate()),
		capabilityRow("dns_update", actions.GetDnsUpdate()),
		capabilityRow("caddy_sync", actions.GetCaddySync()),
		capabilityRow("cloudflare_tunnel_sync", actions.GetCloudflareTunnelSync()),
	})
}

func serviceActionFromName(name string) (controllerv1.ServiceAction, error) {
	switch name {
	case "up", "deploy":
		return controllerv1.ServiceAction_SERVICE_ACTION_DEPLOY, nil
	case actionUpdate:
		return controllerv1.ServiceAction_SERVICE_ACTION_UPDATE, nil
	case "down", "stop":
		return controllerv1.ServiceAction_SERVICE_ACTION_STOP, nil
	case actionRestart:
		return controllerv1.ServiceAction_SERVICE_ACTION_RESTART, nil
	case "backup":
		return controllerv1.ServiceAction_SERVICE_ACTION_BACKUP, nil
	case "image-check":
		return controllerv1.ServiceAction_SERVICE_ACTION_IMAGE_CHECK, nil
	case "dns-update":
		return controllerv1.ServiceAction_SERVICE_ACTION_DNS_UPDATE, nil
	case "caddy-sync":
		return controllerv1.ServiceAction_SERVICE_ACTION_CADDY_SYNC, nil
	case "tunnel-sync":
		return controllerv1.ServiceAction_SERVICE_ACTION_CLOUDFLARE_TUNNEL_SYNC, nil
	default:
		return controllerv1.ServiceAction_SERVICE_ACTION_UNSPECIFIED, fmt.Errorf("unknown service action %q", name)
	}
}

func imageUpdateSelections(imageNames, setImages []string, useDetected bool) ([]*controllerv1.ImageUpdateSelection, error) {
	if len(imageNames) == 0 && len(setImages) == 0 {
		return nil, nil
	}
	selectionsByName := make(map[string]*controllerv1.ImageUpdateSelection, len(imageNames)+len(setImages))
	for _, imageName := range imageNames {
		imageName = strings.TrimSpace(imageName)
		if imageName == "" {
			continue
		}
		if _, exists := selectionsByName[imageName]; exists {
			return nil, fmt.Errorf("image update %q is duplicated", imageName)
		}
		selectionsByName[imageName] = &controllerv1.ImageUpdateSelection{ImageName: imageName, UseDetected: useDetected}
	}
	for _, assignment := range setImages {
		assignment = strings.TrimSpace(assignment)
		if assignment == "" {
			continue
		}
		imageName, targetTag, ok := strings.Cut(assignment, "=")
		imageName = strings.TrimSpace(imageName)
		targetTag = strings.TrimSpace(targetTag)
		if !ok || imageName == "" || targetTag == "" {
			return nil, fmt.Errorf("invalid set-image %q; expected name=tag", assignment)
		}
		if _, exists := selectionsByName[imageName]; exists {
			return nil, fmt.Errorf("image update %q is duplicated", imageName)
		}
		selectionsByName[imageName] = &controllerv1.ImageUpdateSelection{ImageName: imageName, TargetTag: targetTag}
	}
	selections := make([]*controllerv1.ImageUpdateSelection, 0, len(selectionsByName))
	for _, selection := range selectionsByName {
		selections = append(selections, selection)
	}
	slices.SortFunc(selections, func(left, right *controllerv1.ImageUpdateSelection) int {
		return strings.Compare(left.GetImageName(), right.GetImageName())
	})
	return selections, nil
}

func boolPtr(value bool) *bool {
	return &value
}

func composeRecreateModeFromName(name string) (controllerv1.ComposeRecreateMode, error) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "", "auto":
		return controllerv1.ComposeRecreateMode_COMPOSE_RECREATE_MODE_AUTO, nil
	case "never":
		return controllerv1.ComposeRecreateMode_COMPOSE_RECREATE_MODE_NO_RECREATE, nil
	case "always":
		return controllerv1.ComposeRecreateMode_COMPOSE_RECREATE_MODE_FORCE_RECREATE, nil
	default:
		return controllerv1.ComposeRecreateMode_COMPOSE_RECREATE_MODE_UNSPECIFIED, fmt.Errorf("unsupported recreate mode %q; expected auto, never, or always", name)
	}
}

func errorsWithUsage(message string, usage string) error {
	return fmt.Errorf("%s; usage: %s", message, usage)
}

type serviceExecTarget struct {
	nodeID      string
	containerID string
}

func (application *app) resolveServiceFolder(input string) (string, error) {
	input = strings.TrimSpace(input)
	if input == "" {
		return "", errors.New("service is required")
	}
	response, err := application.client.services.ListServiceWorkspaces(application.ctx, &controllerv1.ListServiceWorkspacesRequest{})
	if err != nil {
		return "", err
	}
	matches := make([]string, 0, 1)
	for _, workspace := range response.GetWorkspaces() {
		if input == workspace.GetFolder() || input == workspace.GetServiceName() || input == workspace.GetDisplayName() {
			matches = append(matches, workspace.GetFolder())
		}
	}
	if len(matches) > 1 {
		return "", fmt.Errorf("service %q matches multiple workspaces; use the folder name", input)
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	return normalizeServiceRelativePath(input)
}

func (application *app) resolveServiceExecTarget(serviceName string, nodeID string, containerFilter string) (serviceExecTarget, error) {
	response, err := application.client.services.GetService(application.ctx, &controllerv1.GetServiceRequest{ServiceName: serviceName, IncludeContainers: true})
	if err != nil {
		return serviceExecTarget{}, err
	}
	matches := make([]serviceExecTarget, 0, 1)
	for _, instance := range response.GetInstances() {
		if nodeID != "" && nodeID != instance.GetNodeId() {
			continue
		}
		for _, container := range instance.GetContainers() {
			if containerFilter != "" && containerFilter != container.GetContainerId() && containerFilter != container.GetName() && containerFilter != container.GetComposeService() {
				continue
			}
			matches = append(matches, serviceExecTarget{nodeID: instance.GetNodeId(), containerID: container.GetContainerId()})
		}
	}
	if len(matches) == 0 {
		return serviceExecTarget{}, fmt.Errorf("no container found for service %q", serviceName)
	}
	if len(matches) > 1 {
		return serviceExecTarget{}, fmt.Errorf("multiple containers found for service %q; pass --node and/or --container", serviceName)
	}
	return matches[0], nil
}

func serviceContainerRows(instances []*controllerv1.ServiceInstanceDetail) [][]string {
	rows := make([][]string, 0)
	for _, instance := range instances {
		for _, container := range instance.GetContainers() {
			rows = append(rows, []string{
				instance.GetNodeId(),
				container.GetContainerId(),
				container.GetName(),
				container.GetImage(),
				container.GetState(),
				container.GetStatus(),
				container.GetComposeService(),
			})
		}
	}
	return rows
}

func serviceRepoPath(folder string, filePath string) string {
	return strings.TrimRight(folder, "/") + "/" + strings.TrimLeft(filePath, "/")
}

func normalizeServiceRelativePath(input string) (string, error) {
	trimmed := strings.TrimSpace(strings.ReplaceAll(input, "\\", "/"))
	if trimmed == "" {
		return "", nil
	}
	parts := strings.Split(trimmed, "/")
	cleanParts := make([]string, 0, len(parts))
	for _, part := range parts {
		if part == "" {
			continue
		}
		if part == "." || part == ".." {
			return "", errors.New("path must stay inside the service directory")
		}
		cleanParts = append(cleanParts, part)
	}
	return strings.Join(cleanParts, "/"), nil
}
