package cli

import (
	"time"

	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"github.com/spf13/cobra"
)

func (application *app) systemCommand() *cobra.Command {
	status := command("status", "Show controller status", cobra.NoArgs)
	status.RunE = func(_ *cobra.Command, _ []string) error {
		response, err := application.client.system.GetSystemStatus(application.ctx, &controllerv1.GetSystemStatusRequest{})
		if err != nil {
			return err
		}
		if application.isJSONOutput() {
			return application.printMessage(response)
		}
		return application.printSystemStatus(response)
	}
	reload := command("reload", "Reload controller config", cobra.NoArgs)
	reload.RunE = func(_ *cobra.Command, _ []string) error {
		response, err := application.client.system.ReloadControllerConfig(application.ctx, &controllerv1.ReloadControllerConfigRequest{})
		if err != nil {
			return err
		}
		if application.isJSONOutput() {
			return application.printMessage(response)
		}
		return application.writeKV([][2]string{{"accepted", boolText(response.GetAccepted())}})
	}
	capabilities := command("capabilities", "Show controller capabilities", cobra.NoArgs)
	capabilities.RunE = func(_ *cobra.Command, _ []string) error {
		response, err := application.client.system.GetCapabilities(application.ctx, &controllerv1.GetCapabilitiesRequest{})
		if err != nil {
			return err
		}
		if application.isJSONOutput() {
			return application.printMessage(response)
		}
		return application.printSystemCapabilities(response)
	}
	edit := command("edit", "Edit the whitelist-only controller config", cobra.NoArgs)
	edit.RunE = func(_ *cobra.Command, _ []string) error { return application.runControllerConfigEdit() }
	return group("system", "Controller status, config editing, reload, and capability checks", status, reload, capabilities, group("config", edit.Short, edit))
}

func (application *app) runControllerConfigEdit() error {
	response, err := application.client.controllerConfig.GetEditableConfig(application.ctx, &controllerv1.GetEditableConfigRequest{})
	if err != nil {
		return err
	}
	updated, changed, err := editText(application.ctx, response.GetYaml(), ".composia-controller-config-*.yaml", 0o600)
	if err != nil {
		return err
	}
	if !changed {
		return nil
	}
	result, err := application.client.controllerConfig.UpdateEditableConfig(application.ctx, &controllerv1.UpdateEditableConfigRequest{Yaml: updated, BaseRevision: response.GetRevision()})
	if err != nil {
		return err
	}
	if application.isJSONOutput() {
		return application.printMessage(result)
	}
	return application.writeKV([][2]string{{"revision", result.GetRevision()}})
}

func (application *app) printSystemStatus(message *controllerv1.GetSystemStatusResponse) error {
	now := ""
	if message.GetNow() != nil {
		now = message.GetNow().AsTime().Format(time.RFC3339)
	}
	return application.writeKV([][2]string{
		{"version", message.GetVersion()},
		{"now", now},
		{"configured_node_count", uint64Text(message.GetConfiguredNodeCount())},
		{"online_node_count", uint64Text(message.GetOnlineNodeCount())},
		{"service_count", uint64Text(message.GetServiceCount())},
		{"running_service_count", uint64Text(message.GetRunningServiceCount())},
	})
}

func (application *app) printSystemCapabilities(message *controllerv1.GetCapabilitiesResponse) error {
	global := message.GetGlobal()
	rows := [][]string{
		capabilityRow("backup", global.GetBackup()),
		capabilityRow("dns", global.GetDns()),
		capabilityRow("secrets", global.GetSecrets()),
		capabilityRow("rustic_maintenance", global.GetRusticMaintenance()),
	}
	return application.writeTable([]string{"CAPABILITY", "ENABLED", "REASON"}, rows)
}

func capabilityRow(name string, capability *controllerv1.Capability) []string {
	enabled, reason := capabilityText(capability)
	return []string{name, boolText(enabled), reason}
}
