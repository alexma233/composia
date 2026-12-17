package controller

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
)

// Capabilities expose the reason code, while commands retain the underlying error.
type actionDecision struct {
	reason string
	err    error
}

func lookupConfiguredNode(cfg *config.ControllerConfig, nodeID string) (config.NodeConfig, bool) {
	if cfg != nil {
		for _, node := range cfg.Nodes {
			if node.ID == nodeID {
				return node, true
			}
		}
	}
	return config.NodeConfig{}, false
}

func taskNodeDecision(cfg *config.ControllerConfig, nodeID string, kind task.Type, online bool) actionDecision {
	node, ok := lookupConfiguredNode(cfg, nodeID)
	switch {
	case !ok:
		return actionDecision{reasonNodeNotEligible, fmt.Errorf("node %q is not configured", nodeID)}
	case node.Enabled != nil && !*node.Enabled:
		return actionDecision{reasonNodeDisabled, fmt.Errorf("node %q is disabled", nodeID)}
	case task.RequiresOnlineNode(kind) && !online:
		return actionDecision{reasonNodeOffline, fmt.Errorf("node %q is offline", nodeID)}
	}
	return actionDecision{}
}

func serviceDefinitionDecision(cfg *config.ControllerConfig, service repo.Service, kind task.Type) actionDecision {
	switch kind {
	case task.TypeRestart:
		if service.Meta.IsConfigInfra() {
			return actionDecision{"", fmt.Errorf("service %q declares infra.config and cannot be restarted", service.Name)}
		}
	case task.TypeImageCheck:
		if !canCheckServiceImages(service) {
			return actionDecision{"", fmt.Errorf("service %q does not enable image update checks", service.Name)}
		}
	case task.TypeDNSUpdate:
		if service.Meta.Network == nil || service.Meta.Network.DNS == nil || len(service.Meta.Network.DNS.Entries()) == 0 {
			return actionDecision{reasonServiceDNSNotDeclared, fmt.Errorf("service %q does not declare network.dns", service.Name)}
		}
		if !hasConfiguredDNSProvider(cfg) {
			return actionDecision{reasonMissingDNSIntegration, errors.New("controller dns is not configured")}
		}
	case task.TypeCaddySync:
		if !repo.CaddyManaged(service) {
			return actionDecision{reasonServiceNotCaddyManaged, fmt.Errorf("service %q does not declare network.caddy", service.Name)}
		}
	case task.TypeCloudflareTunnelSync:
		if !repo.CloudflareTunnelManaged(service) {
			return actionDecision{reasonServiceNotCloudflareTunnelManaged, fmt.Errorf("service %q does not declare network.cloudflare_tunnel", service.Name)}
		}
		if !hasConfiguredCloudflareTunnel(cfg) {
			return actionDecision{reasonMissingCloudflareTunnelIntegration, errors.New("controller cloudflare_tunnel is not configured")}
		}
	default:
		// Other actions do not require an opt-in declaration.
	}
	return actionDecision{}
}

func hasConfiguredDNSProvider(cfg *config.ControllerConfig) bool {
	if cfg == nil || cfg.DNS == nil {
		return false
	}
	return (cfg.DNS.Cloudflare != nil && strings.TrimSpace(cfg.DNS.Cloudflare.APIToken) != "") ||
		(cfg.DNS.AliDNS != nil && strings.TrimSpace(cfg.DNS.AliDNS.AccessKeyID) != "" && strings.TrimSpace(cfg.DNS.AliDNS.AccessKeySecret) != "") ||
		(cfg.DNS.DNSPod != nil && strings.TrimSpace(cfg.DNS.DNSPod.SecretID) != "" && strings.TrimSpace(cfg.DNS.DNSPod.SecretKey) != "") ||
		cfg.DNS.Route53 != nil ||
		(cfg.DNS.HuaweiCloud != nil && strings.TrimSpace(cfg.DNS.HuaweiCloud.AccessKeyID) != "" && strings.TrimSpace(cfg.DNS.HuaweiCloud.SecretAccessKey) != "")
}

func canCheckServiceImages(service repo.Service) bool {
	update := service.Meta.Update
	return !service.Meta.IsConfigInfra() && update != nil && (update.Enabled == nil || *update.Enabled) && len(update.Images) != 0
}

func rusticMainNodes(cfg *config.ControllerConfig, service repo.Service) []string {
	nodes := slices.Clone(service.TargetNodes)
	if cfg.Rustic != nil && len(cfg.Rustic.MainNodes) > 0 {
		nodes = slices.DeleteFunc(nodes, func(id string) bool { return !slices.Contains(cfg.Rustic.MainNodes, id) })
	}
	return nodes
}

func hasConfiguredCloudflareTunnel(cfg *config.ControllerConfig) bool {
	return cfg != nil && cfg.CloudflareTunnel != nil && strings.TrimSpace(cfg.CloudflareTunnel.APIToken) != "" &&
		strings.TrimSpace(cfg.CloudflareTunnel.AccountID) != "" && len(cfg.CloudflareTunnel.Tunnels) != 0
}

type serviceTarget struct {
	service, node string
	declared      bool
	recovery      task.Attempt
	current       bool
	guarded       bool
	busy          bool
}

func (t serviceTarget) decision(kind task.Type) actionDecision {
	// A switched restore can be verified. A migration target can only be stopped.
	verify := t.recovery.Type == task.TypeRestore && (kind == task.TypeRestart || kind == task.TypeBackup)
	stop := kind == task.TypeStop && (t.recovery.Type == task.TypeRestore || t.recovery.Type == task.TypeMigrate)
	if !t.declared && !verify && !stop {
		return actionDecision{reasonServiceNotDeclared, fmt.Errorf("service %q is not declared on node %q", t.service, t.node)}
	}
	if t.guarded && (kind == task.TypeDeploy || kind == task.TypeUpdate || kind == task.TypeRestart || kind == task.TypeRestore || kind == task.TypeMigrate) {
		return actionDecision{"", store.ErrMigrationGuarded}
	}
	if (kind == task.TypeUpdate || kind == task.TypeMigrate) && !t.current {
		return actionDecision{"", fmt.Errorf("%s@%s is not up to date; deploy first", t.service, t.node)}
	}
	if t.busy {
		if kind == task.TypeMigrate {
			return actionDecision{"", store.ActiveServiceTaskError{ServiceName: t.service}}
		}
		return actionDecision{"", store.ActiveServiceInstanceTaskError{ServiceName: t.service, NodeID: t.node}}
	}
	return actionDecision{}
}
