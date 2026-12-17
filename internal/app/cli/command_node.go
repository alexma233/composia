package cli

import (
	"fmt"

	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"github.com/spf13/cobra"
)

func (application *app) nodeCommand() *cobra.Command {
	cmd := group("node", "Inspect nodes and run node maintenance", application.nodeListCommand())
	for _, action := range []*cobra.Command{application.nodeGetCommand(), application.nodeTasksCommand(), application.nodeStatsCommand(), application.nodeSyncCaddyFilesCommand(), application.nodeReloadCaddyCommand(), application.nodePruneCommand()} {
		action.ValidArgsFunction = application.complete(application.completeNodeIDs)
		cmd.AddCommand(action)
	}
	return cmd
}

func (application *app) nodeStatsCommand() *cobra.Command {
	cmd := command("stats <node>", "Show node Docker stats", cobra.ExactArgs(1))

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		response, err := application.client.nodes.GetNodeDockerStats(application.ctx, &controllerv1.GetNodeDockerStatsRequest{NodeId: args[0]})
		if err != nil {
			return err
		}
		if application.isJSONOutput() {
			return application.printMessage(response)
		}
		stats := response.GetStats()
		if stats == nil {
			return fmt.Errorf("docker stats for node %q were not found", args[0])
		}
		return application.writeKV([][2]string{
			{"containers_total", uintText(stats.GetContainersTotal())},
			{"containers_running", uintText(stats.GetContainersRunning())},
			{"containers_stopped", uintText(stats.GetContainersStopped())},
			{"containers_paused", uintText(stats.GetContainersPaused())},
			{"images", uintText(stats.GetImages())},
			{"networks", uintText(stats.GetNetworks())},
			{"volumes", uintText(stats.GetVolumes())},
			{"volumes_size_bytes", uint64Text(stats.GetVolumesSizeBytes())},
			{"disks_usage_bytes", uint64Text(stats.GetDisksUsageBytes())},
			{"docker_server_version", stats.GetDockerServerVersion()},
		})
	}
	return cmd
}

func (application *app) nodeListCommand() *cobra.Command {
	cmd := command("list", "List nodes", cobra.NoArgs)

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		response, err := application.client.nodes.ListNodes(application.ctx, &controllerv1.ListNodesRequest{})
		if err != nil {
			return err
		}
		if application.isJSONOutput() {
			return application.printMessage(response)
		}
		rows := make([][]string, 0, len(response.GetNodes()))
		for _, node := range response.GetNodes() {
			rows = append(rows, []string{
				node.GetNodeId(),
				node.GetDisplayName(),
				boolText(node.GetEnabled()),
				boolText(node.GetIsOnline()),
				node.GetLastHeartbeat(),
			})
		}
		return application.writeTable([]string{"NODE", "NAME", "ENABLED", "ONLINE", "LAST_HEARTBEAT"}, rows)
	}
	return cmd
}

func (application *app) nodeGetCommand() *cobra.Command {
	cmd := command("get <node>", "Show one node", cobra.ExactArgs(1))

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		response, err := application.client.nodes.GetNode(application.ctx, &controllerv1.GetNodeRequest{NodeId: args[0]})
		if err != nil {
			return err
		}
		if application.isJSONOutput() {
			return application.printMessage(response)
		}
		node := response.GetNode()
		if node == nil {
			return fmt.Errorf("node %q was not found", args[0])
		}
		caddySyncEnabled, caddySyncReason := capabilityText(node.GetActions().GetCaddySync())
		caddyReloadEnabled, caddyReloadReason := capabilityText(node.GetActions().GetCaddyReload())
		rusticEnabled, rusticReason := capabilityText(node.GetActions().GetRusticMaintenance())
		return application.writeKV([][2]string{
			{"node_id", node.GetNodeId()},
			{"display_name", node.GetDisplayName()},
			{"enabled", boolText(node.GetEnabled())},
			{"is_online", boolText(node.GetIsOnline())},
			{"last_heartbeat", node.GetLastHeartbeat()},
			{"caddy_sync_enabled", boolText(caddySyncEnabled)},
			{"caddy_sync_reason", caddySyncReason},
			{"caddy_reload_enabled", boolText(caddyReloadEnabled)},
			{"caddy_reload_reason", caddyReloadReason},
			{"rustic_maintenance_enabled", boolText(rusticEnabled)},
			{"rustic_maintenance_reason", rusticReason},
		})
	}
	return cmd
}

func (application *app) nodeTasksCommand() *cobra.Command {
	cmd := command("tasks <node>", "List node tasks", cobra.ExactArgs(1))
	fs := cmd.Flags()
	status := fs.String("status", "", "status filter")
	pageSize, page := addPageFlags(cmd)

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		response, err := application.client.tasks.ListOperations(application.ctx, &controllerv1.ListOperationsRequest{NodeId: []string{args[0]}, Status: taskStatusesFromTexts([]string{*status}), PageSize: *pageSize, Page: *page})
		if err != nil {
			return err
		}
		return application.printTaskList(response)
	}
	return cmd
}

func (application *app) nodeReloadCaddyCommand() *cobra.Command {
	cmd := command("reload-caddy <node>", "Reload node Caddy", cobra.ExactArgs(1))
	waitOptions := addWaitFlags(cmd)

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		response, err := application.client.nodeCommands.ReloadNodeCaddy(application.ctx, &controllerv1.ReloadNodeCaddyRequest{NodeId: args[0]})
		if err != nil {
			return err
		}
		return application.printTaskActionWithWait(response, waitOptions)
	}
	return cmd
}

func (application *app) nodeSyncCaddyFilesCommand() *cobra.Command {
	cmd := command("sync-caddy-files <node>", "Sync node Caddy files", cobra.ExactArgs(1))
	fs := cmd.Flags()
	serviceName := fs.String("service", "", "service name filter")
	fullRebuild := fs.Bool("full-rebuild", false, "force a full Caddy file rebuild")
	waitOptions := addWaitFlags(cmd)

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		response, err := application.client.nodeCommands.SyncNodeCaddyFiles(application.ctx, &controllerv1.SyncNodeCaddyFilesRequest{NodeId: args[0], ServiceName: *serviceName, FullRebuild: *fullRebuild})
		if err != nil {
			return err
		}
		return application.printTaskActionWithWait(response, waitOptions)
	}
	return cmd
}

func (application *app) nodePruneCommand() *cobra.Command {
	cmd := command("prune <node>", "Prune Docker resources on a node", cobra.ExactArgs(1))
	fs := cmd.Flags()
	target := fs.String("target", "all", "Docker prune target: all, container, image, network, volume")
	yes := addYesFlag(cmd)
	waitOptions := addWaitFlags(cmd)

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if err := application.confirmDestructive(fmt.Sprintf("This will prune %s Docker resources on node %q.", *target, args[0]), yes); err != nil {
			return err
		}
		response, err := application.client.nodeCommands.PruneNodeDocker(application.ctx, &controllerv1.PruneNodeDockerRequest{NodeId: args[0], Target: *target})
		if err != nil {
			return err
		}
		return application.printTaskActionWithWait(response, waitOptions)
	}
	return cmd
}

func capabilityText(capability *controllerv1.Capability) (bool, string) {
	if capability == nil {
		return false, ""
	}
	return capability.GetEnabled(), capabilityReasonText(capability.GetReasonCode())
}
