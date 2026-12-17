package cli

import (
	"fmt"

	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"github.com/spf13/cobra"
)

func (application *app) instanceCommand() *cobra.Command {
	list := application.instanceListCommand()
	list.ValidArgsFunction = application.complete(application.completeServiceNames)
	cmd := group("instance", "Low-level service instance operations by service and node", list)
	for _, action := range []*cobra.Command{
		application.instanceGetCommand(),
		application.instanceActionCommand("deploy", "Deploy one service instance"),
		application.instanceActionCommand(actionUpdate, "Update one service instance"),
		application.instanceActionCommand("stop", "Stop one service instance"),
		application.instanceActionCommand(actionRestart, "Restart one service instance"),
		application.instanceBackupCommand(),
	} {
		action.ValidArgsFunction = application.complete(application.completeServiceNames, application.completeNodeIDs)
		cmd.AddCommand(action)
	}
	return cmd
}

func (application *app) instanceListCommand() *cobra.Command {
	cmd := command("list <service>", "List service instances", cobra.ExactArgs(1))

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		response, err := application.client.instances.ListServiceInstances(application.ctx, &controllerv1.ListServiceInstancesRequest{ServiceName: args[0]})
		if err != nil {
			return err
		}
		if application.isJSONOutput() {
			return application.printMessage(response)
		}
		rows := make([][]string, 0, len(response.GetInstances()))
		for _, instance := range response.GetInstances() {
			rows = append(rows, []string{
				instance.GetServiceName(),
				instance.GetNodeId(),
				instance.GetRuntimeStatus(),
				boolText(instance.GetIsDeclared()),
				instance.GetUpdatedAt(),
				instance.GetVersion().GetStatus(), instance.GetVersion().GetAppliedRevision(),
			})
		}
		return application.writeTable([]string{"SERVICE", "NODE", "STATUS", "DECLARED", "UPDATED", "CONFIG", "APPLIED REVISION"}, rows)
	}
	return cmd
}

func (application *app) instanceGetCommand() *cobra.Command {
	cmd := command("get <service> <node>", "Show one service instance", cobra.ExactArgs(2))
	fs := cmd.Flags()
	includeContainers := fs.Bool("containers", false, "include containers")

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		response, err := application.client.instances.GetServiceInstance(application.ctx, &controllerv1.GetServiceInstanceRequest{ServiceName: args[0], NodeId: args[1], IncludeContainers: *includeContainers})
		if err != nil {
			return err
		}
		if application.isJSONOutput() {
			return application.printMessage(response)
		}
		if response.GetInstance() == nil {
			return fmt.Errorf("service instance %q on node %q was not found", args[0], args[1])
		}
		return application.printInstanceDetail(response.GetInstance())
	}
	return cmd
}

func (application *app) instanceActionCommand(actionName, short string) *cobra.Command {
	cmd := command(actionName+" <service> <node>", short, cobra.ExactArgs(2))
	var recreateMode string
	if actionName == "deploy" || actionName == actionUpdate {
		addRecreateFlag(cmd, &recreateMode)
	}
	waitOptions := addWaitFlags(cmd)

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		action, err := serviceActionFromName(actionName)
		if err != nil {
			return err
		}
		composeRecreateMode, err := composeRecreateModeFromName(recreateMode)
		if err != nil {
			return err
		}
		response, err := application.client.serviceCommands.RunServiceAction(application.ctx, &controllerv1.RunServiceActionRequest{ServiceName: args[0], NodeIds: []string{args[1]}, Action: action, ComposeRecreateMode: composeRecreateMode})
		if err != nil {
			return err
		}
		return application.printServiceActionWithWait(response, waitOptions)
	}
	return cmd
}

func (application *app) instanceBackupCommand() *cobra.Command {
	cmd := command("backup <service> <node>", "Back up one service instance", cobra.ExactArgs(2))
	fs := cmd.Flags()
	var dataNames stringListFlag
	fs.Var(&dataNames, "data", "data entry name; repeat or comma-separate")
	waitOptions := addWaitFlags(cmd)

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		response, err := application.client.serviceCommands.RunServiceAction(application.ctx, &controllerv1.RunServiceActionRequest{
			ServiceName: args[0],
			Action:      controllerv1.ServiceAction_SERVICE_ACTION_BACKUP,
			NodeIds:     []string{args[1]},
			DataNames:   dataNames,
		})
		if err != nil {
			return err
		}
		return application.printServiceActionWithWait(response, waitOptions)
	}
	return cmd
}

func (application *app) printInstanceDetail(instance *controllerv1.ServiceInstanceDetail) error {
	if err := application.writeKV([][2]string{
		{"service_name", instance.GetServiceName()},
		{"node_id", instance.GetNodeId()},
		{"runtime_status", instance.GetRuntimeStatus()},
		{"updated_at", instance.GetUpdatedAt()},
		{"is_declared", boolText(instance.GetIsDeclared())},
		{"config_status", instance.GetVersion().GetStatus()},
		{"desired_fingerprint", instance.GetVersion().GetDesiredFingerprint()},
		{"applied_fingerprint", instance.GetVersion().GetAppliedFingerprint()},
		{"applied_revision", instance.GetVersion().GetAppliedRevision()},
		{"migrate_config_only", boolText(instance.GetActions().GetMigrateConfigOnly())},
	}); err != nil {
		return err
	}
	if err := application.printServiceCapabilities(instance.GetActions()); err != nil {
		return err
	}
	containers := instance.GetContainers()
	if len(containers) == 0 {
		return nil
	}
	if _, err := fmt.Fprintln(application.out); err != nil {
		return err
	}
	rows := make([][]string, 0, len(containers))
	for _, container := range containers {
		rows = append(rows, []string{
			container.GetContainerId(),
			container.GetName(),
			container.GetImage(),
			container.GetState(),
			container.GetStatus(),
			container.GetComposeProject(),
			container.GetComposeService(),
		})
	}
	return application.writeTable([]string{"CONTAINER", "NAME", "IMAGE", "STATE", "STATUS", "PROJECT", "SERVICE"}, rows)
}
