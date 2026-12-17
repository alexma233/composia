package controller

import (
	"context"
	"strings"

	"connectrpc.com/connect/v2"
	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
)

const (
	reasonMissingBackupIntegration           = "missing_backup_integration"
	reasonMissingBackupDefinition            = "missing_backup_definition"
	reasonMissingRestoreDefinition           = "missing_restore_definition"
	reasonMissingMigrateDefinition           = "missing_migrate_definition"
	reasonMissingDNSIntegration              = "missing_dns_integration"
	reasonMissingCloudflareTunnelIntegration = "missing_cloudflare_tunnel_integration"
	reasonMissingSecretsConfig               = "missing_secrets_config"
	reasonMissingCaddyInfra                  = "missing_caddy_infra"
	reasonMissingServiceMeta                 = "missing_service_meta"
	reasonServiceNotDeclared                 = "service_not_declared"
	reasonServiceDNSNotDeclared              = "service_dns_not_declared"
	reasonServiceNotCaddyManaged             = "service_not_caddy_managed"
	reasonServiceNotCloudflareTunnelManaged  = "service_not_cloudflare_tunnel_managed"
	reasonNodeDisabled                       = "node_disabled"
	reasonNodeOffline                        = "node_offline"
	reasonNodeNotEligible                    = "node_not_eligible"
	reasonNodeNotRusticManaged               = "node_not_rustic_managed"
	reasonMissingEligibleRusticNode          = "missing_eligible_rustic_node"
	reasonMissingOnlineRusticNode            = "missing_online_rustic_node"
	reasonBackupNotSucceeded                 = "backup_not_succeeded"
	reasonBackupArtifactMissing              = "backup_artifact_missing"
	reasonMissingRestoreTargetNode           = "missing_restore_target_node"
)

func (server *systemServer) GetCapabilities(ctx context.Context, _ *controllerv1.GetCapabilitiesRequest) (*controllerv1.GetCapabilitiesResponse, error) {
	snapshotByNodeID, err := buildNodeSnapshotMap(ctx, server.db)
	if err != nil {
		return nil, rpcError(connect.CodeInternal, err)
	}
	return &controllerv1.GetCapabilitiesResponse{
		Global: buildGlobalCapabilities(server.cfg, server.availableNodeIDs, snapshotByNodeID),
	}, nil
}

func buildGlobalCapabilities(cfg *config.ControllerConfig, availableNodeIDs map[string]struct{}, snapshotByNodeID map[string]store.NodeSnapshot) *controllerv1.GlobalCapabilities {
	return &controllerv1.GlobalCapabilities{
		Backup:            backupIntegrationCapability(cfg, availableNodeIDs),
		Dns:               dnsIntegrationCapability(cfg),
		Secrets:           secretsCapability(cfg),
		RusticMaintenance: rusticMaintenanceGlobalCapability(cfg, availableNodeIDs, snapshotByNodeID),
	}
}

func buildDisabledServiceActionCapabilities(reason string) *controllerv1.ServiceActionCapabilities {
	return &controllerv1.ServiceActionCapabilities{
		Update:               disabledCapability(reason),
		Restart:              disabledCapability(reason),
		ImageCheck:           disabledCapability(reason),
		Backup:               disabledCapability(reason),
		Restore:              disabledCapability(reason),
		Migrate:              disabledCapability(reason),
		DnsUpdate:            disabledCapability(reason),
		CaddySync:            disabledCapability(reason),
		CloudflareTunnelSync: disabledCapability(reason),
	}
}

func (d actionDecision) capability() *controllerv1.Capability {
	if d.err != nil {
		return disabledCapability(d.reason)
	}
	return enabledCapability()
}

func buildNodeActionCapabilities(cfg *config.ControllerConfig, availableNodeIDs map[string]struct{}, snapshotByNodeID map[string]store.NodeSnapshot, nodeID string) *controllerv1.NodeActionCapabilities {
	return &controllerv1.NodeActionCapabilities{
		CaddySync:         nodeCaddySyncCapability(cfg, snapshotByNodeID, nodeID),
		CaddyReload:       nodeCaddyReloadCapability(cfg, availableNodeIDs, snapshotByNodeID, nodeID),
		RusticMaintenance: nodeRusticMaintenanceCapability(cfg, availableNodeIDs, snapshotByNodeID, nodeID),
	}
}

func buildNodeSnapshotMap(ctx context.Context, db *store.DB) (map[string]store.NodeSnapshot, error) {
	snapshots, err := db.ListNodeSnapshots(ctx)
	if err != nil {
		return nil, err
	}
	snapshotByNodeID := make(map[string]store.NodeSnapshot, len(snapshots))
	for _, snapshot := range snapshots {
		snapshotByNodeID[snapshot.NodeID] = snapshot
	}
	return snapshotByNodeID, nil
}

func enabledCapability() *controllerv1.Capability {
	return &controllerv1.Capability{Enabled: true}
}

func disabledCapability(reason string) *controllerv1.Capability {
	return &controllerv1.Capability{Enabled: false, ReasonCode: protoCapabilityReason(reason)}
}

func backupIntegrationCapability(cfg *config.ControllerConfig, availableNodeIDs map[string]struct{}) *controllerv1.Capability {
	if cfg == nil {
		return disabledCapability(reasonMissingBackupIntegration)
	}
	if _, err := repo.FindRusticInfraService(cfg.RepoDir, availableNodeIDs); err != nil {
		return disabledCapability(reasonMissingBackupIntegration)
	}
	return enabledCapability()
}

func dnsIntegrationCapability(cfg *config.ControllerConfig) *controllerv1.Capability {
	if !hasConfiguredDNSProvider(cfg) {
		return disabledCapability(reasonMissingDNSIntegration)
	}
	return enabledCapability()
}

func secretsCapability(cfg *config.ControllerConfig) *controllerv1.Capability {
	if cfg == nil || cfg.Secrets == nil {
		return disabledCapability(reasonMissingSecretsConfig)
	}
	if cfg.Secrets.Provider != "age" || strings.TrimSpace(cfg.Secrets.IdentityFile) == "" {
		return disabledCapability(reasonMissingSecretsConfig)
	}
	return enabledCapability()
}

func rusticMaintenanceGlobalCapability(cfg *config.ControllerConfig, availableNodeIDs map[string]struct{}, snapshotByNodeID map[string]store.NodeSnapshot) *controllerv1.Capability {
	if cfg == nil {
		return disabledCapability(reasonMissingBackupIntegration)
	}
	rusticService, err := repo.FindRusticInfraService(cfg.RepoDir, availableNodeIDs)
	if err != nil {
		return disabledCapability(reasonMissingBackupIntegration)
	}
	candidates := rusticMainNodes(cfg, rusticService)
	if len(candidates) == 0 {
		return disabledCapability(reasonMissingEligibleRusticNode)
	}
	for _, nodeID := range candidates {
		if taskTargetNodeCapability(cfg, snapshotByNodeID, nodeID, task.TypeRusticInit).GetEnabled() {
			return enabledCapability()
		}
	}
	return disabledCapability(reasonMissingOnlineRusticNode)
}

func serviceRestoreCapability(cfg *config.ControllerConfig, availableNodeIDs map[string]struct{}, service repo.Service) *controllerv1.Capability {
	if capability := backupIntegrationCapability(cfg, availableNodeIDs); !capability.GetEnabled() {
		return capability
	}
	if !serviceHasRestoreDefinition(service, "") {
		return disabledCapability(reasonMissingRestoreDefinition)
	}
	return enabledCapability()
}

func serviceMigrateCapability(service repo.Service) *controllerv1.Capability {
	if _, err := migrationItems(service); err != nil {
		return disabledCapability(reasonMissingMigrateDefinition)
	}
	return enabledCapability()
}

func nodeCaddySyncCapability(cfg *config.ControllerConfig, snapshotByNodeID map[string]store.NodeSnapshot, nodeID string) *controllerv1.Capability {
	return taskTargetNodeCapability(cfg, snapshotByNodeID, nodeID, task.TypeCaddySync)
}

func nodeCaddyReloadCapability(cfg *config.ControllerConfig, availableNodeIDs map[string]struct{}, snapshotByNodeID map[string]store.NodeSnapshot, nodeID string) *controllerv1.Capability {
	if capability := taskTargetNodeCapability(cfg, snapshotByNodeID, nodeID, task.TypeCaddyReload); !capability.GetEnabled() {
		return capability
	}
	if _, err := repo.FindCaddyInfraService(cfg.RepoDir, availableNodeIDs); err != nil {
		return disabledCapability(reasonMissingCaddyInfra)
	}
	return enabledCapability()
}

func nodeRusticMaintenanceCapability(cfg *config.ControllerConfig, availableNodeIDs map[string]struct{}, snapshotByNodeID map[string]store.NodeSnapshot, nodeID string) *controllerv1.Capability {
	if capability := taskTargetNodeCapability(cfg, snapshotByNodeID, nodeID, task.TypeRusticInit); !capability.GetEnabled() {
		return capability
	}
	rusticService, err := repo.FindRusticInfraService(cfg.RepoDir, availableNodeIDs)
	if err != nil {
		return disabledCapability(reasonMissingBackupIntegration)
	}
	if err := validateRusticServiceTargetNode(rusticService, nodeID); err != nil {
		return disabledCapability(reasonNodeNotRusticManaged)
	}
	return enabledCapability()
}

func taskTargetNodeCapability(cfg *config.ControllerConfig, snapshotByNodeID map[string]store.NodeSnapshot, nodeID string, taskType task.Type) *controllerv1.Capability {
	return taskNodeDecision(cfg, nodeID, taskType, snapshotByNodeID[nodeID].IsOnline).capability()
}

func serviceHasRestoreDefinition(service repo.Service, dataName string) bool {
	if service.Meta.DataProtect == nil {
		return false
	}
	for _, item := range service.Meta.DataProtect.Data {
		if dataName != "" && item.Name != dataName {
			continue
		}
		if item.Restore != nil {
			return true
		}
	}
	return false
}
