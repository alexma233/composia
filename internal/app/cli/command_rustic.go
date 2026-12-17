package cli

import (
	"fmt"

	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"github.com/spf13/cobra"
)

func (application *app) rusticCommand() *cobra.Command {
	cmd := group("rustic", "Rustic repository maintenance", application.rusticInitCommand(), application.rusticMaintenanceCommand("forget"), application.rusticMaintenanceCommand("prune"))
	for _, action := range cmd.Commands() {
		action.ValidArgsFunction = application.complete(application.completeNodeIDs)
	}
	return cmd
}

func (application *app) rusticInitCommand() *cobra.Command {
	cmd := command("init <node>", "Initialize rustic on a node", cobra.ExactArgs(1))
	waitOptions := addWaitFlags(cmd)

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		response, err := application.client.nodeCommands.InitNodeRustic(application.ctx, &controllerv1.InitNodeRusticRequest{NodeId: args[0]})
		if err != nil {
			return err
		}
		return application.printTaskActionWithWait(response, waitOptions)
	}
	return cmd
}

func (application *app) rusticMaintenanceCommand(action string) *cobra.Command {
	cmd := command(action+" <node>", "Run rustic "+action, cobra.ExactArgs(1))
	fs := cmd.Flags()
	serviceName := fs.String("service", "", "service name")
	dataName := fs.String("data", "", "data entry name")
	yes := addYesFlag(cmd)
	waitOptions := addWaitFlags(cmd)

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if err := application.confirmDestructive(fmt.Sprintf("This will run rustic %s on node %q.", action, args[0]), yes); err != nil {
			return err
		}
		if action == "forget" {
			response, err := application.client.nodeCommands.ForgetNodeRustic(application.ctx, &controllerv1.ForgetNodeRusticRequest{NodeId: args[0], ServiceName: *serviceName, DataName: *dataName})
			if err != nil {
				return err
			}
			return application.printTaskActionWithWait(response, waitOptions)
		}
		response, err := application.client.nodeCommands.PruneNodeRustic(application.ctx, &controllerv1.PruneNodeRusticRequest{NodeId: args[0], ServiceName: *serviceName, DataName: *dataName})
		if err != nil {
			return err
		}
		return application.printTaskActionWithWait(response, waitOptions)
	}
	return cmd
}
