package cli

import (
	"fmt"
	"slices"
	"strings"

	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
)

func (application *app) runBackupList(args []string) error {
	fs := newCommandFlagSet("backup list")
	var services stringListFlag
	var statuses stringListFlag
	var dataNames stringListFlag
	var nodes stringListFlag
	var excludeServices stringListFlag
	var excludeStatuses stringListFlag
	var excludeDataNames stringListFlag
	var excludeNodes stringListFlag
	fs.Var(&services, "service", "service name filter; repeat or comma-separate")
	fs.Var(&statuses, "status", "status filter; repeat or comma-separate")
	fs.Var(&dataNames, "data", "data entry filter; repeat or comma-separate")
	fs.Var(&nodes, "node", "node ID filter; repeat or comma-separate")
	fs.Var(&excludeServices, "exclude-service", "service exclusion; repeat or comma-separate")
	fs.Var(&excludeStatuses, "exclude-status", "status exclusion; repeat or comma-separate")
	fs.Var(&excludeDataNames, "exclude-data", "data entry exclusion; repeat or comma-separate")
	fs.Var(&excludeNodes, "exclude-node", "node exclusion; repeat or comma-separate")
	pageValues, _ := parsePageFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := requireArgs(fs.Args(), 0, "composia backup list [filters]"); err != nil {
		return err
	}
	pageSize, page, err := pageValues()
	if err != nil {
		return err
	}
	response, err := application.client.backupQueries.ListBackups(application.ctx, &controllerv1.ListBackupsRequest{
		ServiceName:        []string(services),
		Status:             []string(statuses),
		DataName:           []string(dataNames),
		NodeId:             []string(nodes),
		ExcludeServiceName: []string(excludeServices),
		ExcludeStatus:      []string(excludeStatuses),
		ExcludeDataName:    []string(excludeDataNames),
		ExcludeNodeId:      []string(excludeNodes),
		PageSize:           pageSize,
		Page:               page,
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

func (application *app) runBackupGet(args []string) error {
	if err := requireArgs(args, 1, "composia backup get <backup>"); err != nil {
		return err
	}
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

func (application *app) runBackupRestore(args []string) error {
	fs := newCommandFlagSet("backup restore")
	mode := fs.String("mode", "", "backup_config or data_only")
	var additional stringListFlag
	fs.Var(&additional, "additional-backup", "additional file backup ID from the same task; repeat or comma-separate")
	yes := addYesFlag(fs)
	waitOptions := addWaitFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := requireArgs(fs.Args(), 2, commandUsageText("backup restore")); err != nil {
		return err
	}
	node, id := fs.Arg(0), fs.Arg(1)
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
