package cli

import (
	"fmt"
	"slices"
	"strings"

	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"github.com/spf13/cobra"
)

func (application *app) backupCommand() *cobra.Command {
	return group("backup", "List and restore backups", application.backupListCommand(), application.backupGetCommand(), application.backupRestoreCommand())
}

func (application *app) backupListCommand() *cobra.Command {
	cmd := command("list", "List backups", cobra.NoArgs)
	statuses, excludeStatuses := addFilterFlags(cmd, "status")
	services, excludeServices := addFilterFlags(cmd, "service")
	nodes, excludeNodes := addFilterFlags(cmd, "node")
	dataNames, excludeDataNames := addFilterFlags(cmd, "data")
	pageSize, page := addPageFlags(cmd)

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		response, err := application.client.backupQueries.ListBackups(application.ctx, &controllerv1.ListBackupsRequest{
			ServiceName:        *services,
			Status:             *statuses,
			DataName:           *dataNames,
			NodeId:             *nodes,
			ExcludeServiceName: *excludeServices,
			ExcludeStatus:      *excludeStatuses,
			ExcludeDataName:    *excludeDataNames,
			ExcludeNodeId:      *excludeNodes,
			PageSize:           *pageSize,
			Page:               *page,
		})
		if err != nil {
			return err
		}
		if application.isJSONOutput() {
			return application.printMessage(response)
		}
		rows := make([][]string, 0, len(response.GetBackups()))
		for _, backup := range response.GetBackups() {
			rows = append(rows, []string{
				backup.GetBackupId(),
				backup.GetAttemptId(),
				backup.GetServiceName(),
				backup.GetNodeId(),
				backup.GetDataName(),
				backup.GetStatus(),
				backup.GetStartedAt(),
				backup.GetFinishedAt(),
				backup.GetSourceRevision(),
			})
		}
		if err := application.writeTable([]string{"BACKUP", "TASK", "SERVICE", "NODE", "DATA", "STATUS", "STARTED", "FINISHED", "SOURCE REVISION"}, rows); err != nil {
			return err
		}
		return application.writeCount("total_count", response.GetTotalCount())
	}
	return cmd
}

func (application *app) backupGetCommand() *cobra.Command {
	cmd := command("get <backup>", "Show one backup", cobra.ExactArgs(1))

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		response, err := application.client.backupQueries.GetBackup(application.ctx, &controllerv1.GetBackupRequest{BackupId: args[0]})
		if err != nil {
			return err
		}
		if application.isJSONOutput() {
			return application.printMessage(response)
		}
		backup := response
		restoreEnabled, restoreReason := capabilityText(backup.GetActions().GetRestore())
		if err := application.writeKV([][2]string{
			{"source_revision", backup.GetSourceRevision()},
			{"source_fingerprint", backup.GetSourceFingerprint()},
			{"backup_id", backup.GetBackupId()},
			{"attempt_id", backup.GetAttemptId()},
			{"service_name", backup.GetServiceName()},
			{"node_id", backup.GetNodeId()},
			{"data_name", backup.GetDataName()},
			{"status", backup.GetStatus()},
			{"started_at", backup.GetStartedAt()},
			{"finished_at", backup.GetFinishedAt()},
			{"artifact_ref", backup.GetArtifactRef()},
			{"error_summary", backup.GetErrorSummary()},
			{"restore_enabled", boolText(restoreEnabled)},
			{"restore_reason", restoreReason},
		}); err != nil {
			return err
		}
		var rows [][]string
		for _, target := range backup.GetRestoreTargets() {
			rows = append(rows, []string{target.GetNodeId(), target.GetAppliedRevision(), target.GetAppliedFingerprint(), boolText(target.GetModeRequired()), strings.Join(target.GetModes(), ",")})
		}
		return application.writeTable([]string{"TARGET", "APPLIED REVISION", "APPLIED FINGERPRINT", "MODE REQUIRED", "MODES"}, rows)
	}
	return cmd
}

func (application *app) backupRestoreCommand() *cobra.Command {
	cmd := command("restore <node> <backup>", "Restore a backup", cobra.ExactArgs(2))
	fs := cmd.Flags()
	mode := fs.String("mode", "", "backup_config or data_only")
	var additional stringListFlag
	fs.Var(&additional, "additional-backup", "additional file backup ID from the same task; repeat or comma-separate")
	yes := addYesFlag(cmd)
	waitOptions := addWaitFlags(cmd)

	cmd.ValidArgsFunction = application.complete(application.completeNodeIDs)
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		node, id := args[0], args[1]
		backup, err := application.client.backupQueries.GetBackup(application.ctx, &controllerv1.GetBackupRequest{BackupId: id})
		if err != nil {
			return err
		}
		var target *controllerv1.RestoreTarget
		for _, t := range backup.GetRestoreTargets() {
			if t.GetNodeId() == node {
				target = t
				break
			}
		}
		if !backup.GetActions().GetRestore().GetEnabled() || len(target.GetModes()) == 0 {
			return fmt.Errorf("backup %q cannot be restored on %q; inspect backup get", id, node)
		}
		// Leave an omitted mode unset in the RPC so a new mismatch still requires an explicit choice.
		displayMode := *mode
		if displayMode == "" && !target.GetModeRequired() {
			displayMode = target.GetModes()[0]
		}
		if !slices.Contains(target.GetModes(), displayMode) {
			return fmt.Errorf("choose --mode %s; switching configuration may be incompatible with unselected data", strings.Join(target.GetModes(), " or "))
		}
		warning := fmt.Sprintf("Restore %q onto %q (%s, backup revision %q, applied revision %q). Selected data may be overwritten; switching configuration may be incompatible with unselected data.", append([]string{id}, additional...), node, displayMode, backup.GetSourceRevision(), target.GetAppliedRevision())
		if err := application.confirmRecovery(warning, yes); err != nil {
			return err
		}
		response, err := application.client.backupCommands.RestoreBackup(application.ctx, &controllerv1.RestoreBackupRequest{BackupId: id, NodeId: node, Mode: *mode, AdditionalBackupIds: additional})
		if err != nil {
			return err
		}
		return application.printTaskActionWithWait(response, waitOptions)
	}
	return cmd
}
