package controller

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/internal/core/backup"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
)

const (
	versionNotDeployed = "not_deployed"
	versionUnknown     = "unknown"
	versionCurrent     = "up_to_date"
	versionPending     = "pending_deploy"
)

type desiredVersion struct {
	dir, fingerprint string
}

func serviceVersion(instance store.ServiceInstanceSnapshot, desired desiredVersion) *controllerv1.ServiceVersion {
	v := &controllerv1.ServiceVersion{DesiredFingerprint: desired.fingerprint, AppliedFingerprint: instance.AppliedFingerprint, AppliedRevision: instance.AppliedRevision}
	switch {
	case instance.ApplicationUnknown:
		v.Status = versionUnknown
	case instance.AppliedRevision == "":
		v.Status = versionNotDeployed
	case desired.fingerprint == "":
		v.Status = versionUnknown
	case instance.AppliedFingerprint == desired.fingerprint && filepath.Clean(instance.AppliedServiceDir) == filepath.Clean(desired.dir):
		v.Status = versionCurrent
	default:
		v.Status = versionPending
	}
	return v
}

func requireCurrentVersion(ctx context.Context, db *store.DB, name, node string, desired desiredVersion) (store.ServiceInstanceSnapshot, error) {
	instance, err := db.GetServiceInstanceSnapshot(ctx, name, node)
	if err != nil {
		return instance, err
	}
	if serviceVersion(instance, desired).Status != versionCurrent {
		return instance, fmt.Errorf("%s@%s is not up to date; deploy first", name, node)
	}
	return instance, nil
}

// Rendering failure must not hide the service or turn its last application into a match.
func desiredServiceVersion(ctx context.Context, cfg *config.ControllerConfig, service repo.Service) (string, desiredVersion) {
	revision := service.Commit
	if revision == "" {
		revision = "HEAD"
	}
	catalog, err := repo.CatalogAt(ctx, cfg.RepoDir, revision)
	if err != nil {
		return "", desiredVersion{}
	}
	version, err := catalog.Desired(ctx, service.Name, configuredNodeIDs(cfg), serviceDecryptor(cfg))
	if err != nil || version.Directory != mustRelativeServiceDir(cfg.RepoDir, service.Directory) {
		return catalog.Commit(), desiredVersion{}
	}
	return version.Commit, desiredVersion{version.Directory, version.Fingerprint}
}

func instanceVersionActions(ctx context.Context, db *store.DB, cfg *config.ControllerConfig, nodes map[string]store.NodeSnapshot, service repo.Service, instance store.ServiceInstanceSnapshot, version *controllerv1.ServiceVersion) *controllerv1.ServiceActionCapabilities {
	declared := instance.IsDeclared && slices.Contains(service.TargetNodes, instance.NodeID)
	target, err := readServiceTarget(ctx, db, instance.ServiceName, instance.NodeID, declared)
	if err != nil {
		return buildDisabledServiceActionCapabilities(reasonNodeNotEligible)
	}
	target.current = version.Status == versionCurrent
	check := func(kind task.Type, definition repo.Service) *controllerv1.Capability {
		if d := target.check(ctx, db, kind); d.err != nil {
			return d.capability()
		}
		if d := serviceDefinitionDecision(cfg, definition, kind); d.err != nil {
			return d.capability()
		}
		if kind == task.TypeMigrate {
			// The controller owns the operation, but the source still needs an online agent.
			kind = task.TypeBackup
		}
		return taskTargetNodeCapability(cfg, nodes, instance.NodeID, kind)
	}

	actions := buildDisabledServiceActionCapabilities("")
	if declared {
		actions.DnsUpdate = check(task.TypeDNSUpdate, service)
		actions.CaddySync = check(task.TypeCaddySync, service)
		actions.CloudflareTunnelSync = cloudflareTunnelDecision(ctx, db, cfg, service).capability()
	} else {
		actions = buildDisabledServiceActionCapabilities(reasonServiceNotDeclared)
	}
	applied, err := appliedRevision(ctx, cfg, instance)
	if err != nil {
		return actions
	}
	local := applied.Definition
	actions.Restart = check(task.TypeRestart, local)
	actions.Backup = check(task.TypeBackup, local)
	if _, err := repo.ValidateRequestedBackupDataNames(local, nil); err != nil {
		actions.Backup = disabledCapability(reasonMissingBackupDefinition)
	}
	if declared {
		actions.Update = check(task.TypeUpdate, local)
		actions.ImageCheck = check(task.TypeImageCheck, local)
		actions.Restore = check(task.TypeRestore, local)
		if actions.Restore.Enabled {
			actions.Restore = serviceRestoreCapability(cfg, configuredNodeIDs(cfg), local)
		}
		actions.Migrate = check(task.TypeMigrate, local)
		if actions.Migrate.Enabled {
			actions.Migrate = serviceMigrateCapability(local)
		}
		actions.MigrateConfigOnly = migrationConfigOnly(local)
		if actions.Update.Enabled || actions.Migrate.Enabled {
			if _, err := caddyReloadDir(cfg, configuredNodeIDs(cfg), service); err != nil {
				actions.Update, actions.Migrate = disabledCapability(reasonMissingCaddyInfra), disabledCapability(reasonMissingCaddyInfra)
			}
		}
	}
	migrateData := actions.Migrate.Enabled && !actions.MigrateConfigOnly
	if actions.Backup.Enabled || actions.Restore.Enabled || migrateData {
		if err := pinAppliedRustic(ctx, db, cfg, instance.NodeID, &task.Plan{}); err != nil {
			if actions.Backup.Enabled {
				actions.Backup = disabledCapability(reasonMissingBackupIntegration)
			}
			if actions.Restore.Enabled {
				actions.Restore = disabledCapability(reasonMissingBackupIntegration)
			}
			if migrateData {
				actions.Migrate = disabledCapability(reasonMissingBackupIntegration)
			}
		}
	}
	return actions
}

func migrationConfigOnly(service repo.Service) bool {
	return service.Meta.DataProtect == nil || len(service.Meta.DataProtect.Data) == 0
}

func serviceVersionActions(ctx context.Context, db *store.DB, cfg *config.ControllerConfig, available map[string]struct{}, nodes map[string]store.NodeSnapshot, service repo.Service, instances []store.ServiceInstanceSnapshot, desired desiredVersion) (*controllerv1.ServiceActionCapabilities, map[string]*controllerv1.ServiceActionCapabilities) {
	byNode := make(map[string]*controllerv1.ServiceActionCapabilities, len(instances))
	canMigrate := false
	for _, instance := range instances {
		version := serviceVersion(instance, desired)
		local := instanceVersionActions(ctx, db, cfg, nodes, service, instance, version)
		byNode[instance.NodeID] = local
		canMigrate = canMigrate || local.Migrate.Enabled
	}
	type actions = controllerv1.ServiceActionCapabilities
	all := func(get func(*actions) *controllerv1.Capability) *controllerv1.Capability {
		if len(service.TargetNodes) == 0 {
			return disabledCapability(reasonNodeNotEligible)
		}
		for _, node := range service.TargetNodes {
			if capability := get(byNode[node]); capability == nil {
				return disabledCapability(reasonNodeNotEligible)
			} else if !capability.Enabled {
				return capability
			}
		}
		return enabledCapability()
	}
	result := &actions{
		Update: all((*actions).GetUpdate), Restart: all((*actions).GetRestart),
		ImageCheck: all((*actions).GetImageCheck), Backup: all((*actions).GetBackup),
		CaddySync: all((*actions).GetCaddySync), DnsUpdate: all((*actions).GetDnsUpdate),
		Restore: serviceRestoreCapability(cfg, available, service),
		Migrate: serviceMigrateCapability(service), MigrateConfigOnly: migrationConfigOnly(service),
		CloudflareTunnelSync: cloudflareTunnelDecision(ctx, db, cfg, service).capability(),
	}
	if !canMigrate {
		result.Migrate = disabledCapability("")
	}
	return result, byNode
}

func setInstanceVersion(detail *controllerv1.ServiceInstanceDetail, instance store.ServiceInstanceSnapshot, revision string, desired desiredVersion, actions *controllerv1.ServiceActionCapabilities) {
	detail.Version, detail.Actions = serviceVersion(instance, desired), actions
	detail.PendingDeployRevision = ""
	if detail.Version.Status == versionPending && instance.IsDeclared {
		detail.PendingDeployRevision = revision
	}
}

func pinAppliedRustic(ctx context.Context, db *store.DB, cfg *config.ControllerConfig, node string, params *task.Plan) error {
	instance, err := db.AppliedRusticInstance(ctx, node)
	if err != nil {
		return err
	}
	rustic, err := appliedRevision(ctx, cfg, instance)
	if err != nil {
		return err
	}
	if err := validateRusticServiceTargetNode(rustic.Definition, node); err != nil {
		return err
	}
	params.RusticRevision, params.RusticFingerprint = rustic.Commit, rustic.Fingerprint
	params.RusticDir = rustic.Directory
	return nil
}

func validateServiceTaskVersion(ctx context.Context, db *store.DB, record task.Attempt, params task.Plan) error {
	if record.ParentTaskID != "" {
		parent, err := db.GetTask(ctx, record.ParentTaskID)
		if err != nil {
			return err
		}
		if parent.Record.Type == task.TypeMigrate || parent.Record.Type == task.TypeMigrateRollback {
			if params.Migration == nil || parent.Record.Status != task.StatusRunning {
				return errors.New("migration is not active or has no verified plan")
			}
		}
	}
	if record.Type == task.TypeMigrate && record.ParentTaskID != "" && params.RusticRevision != "" {
		return validatePinnedRustic(ctx, db, record.NodeID, params)
	}
	switch record.Type {
	case task.TypeDeploy:
		if params.Fingerprint == "" || record.RepoRevision == "" {
			return errors.New("deployment has no pinned configuration; start a new deployment")
		}
		return nil
	case task.TypeRestore:
		plan := params.Restore
		if plan == nil || (record.ParentTaskID != "") != (plan.Action == backup.ActionMigration) || params.Fingerprint == "" || record.RepoRevision == "" || params.RusticRevision == "" {
			return errors.New("restore requires a pinned restore plan")
		}
		if plan.Action != backup.ActionMigration {
			revision, fingerprint := plan.SourceRevision, plan.SourceFingerprint
			if plan.Mode == backup.ModeDataOnly {
				revision, fingerprint = plan.PreviousRevision, plan.PreviousFingerprint
			}
			if record.RepoRevision != revision || params.Fingerprint != fingerprint {
				return repo.ErrVersionMismatch
			}
		}
		if (plan.Action == backup.ActionApply || plan.Action == backup.ActionImport || plan.Action == backup.ActionMigration) && (plan.Progress.Phase == "" || plan.Progress.Phase == backup.PhaseStaging) {
			target, err := db.GetServiceInstanceSnapshot(ctx, record.ServiceName, record.NodeID)
			if err != nil {
				return err
			}
			if target.ApplicationUnknown || target.AppliedRevision != plan.PreviousRevision || target.AppliedFingerprint != plan.PreviousFingerprint || plan.PreviousRevision != "" && target.AppliedServiceDir != params.ServiceDir {
				return store.ErrAppliedVersionChanged
			}
		}
		return validatePinnedRustic(ctx, db, record.NodeID, params)
	case task.TypeBackup, task.TypeImageCheck, task.TypeRestart, task.TypeUpdate:
	default:
		return nil
	}
	instance, err := db.GetServiceInstanceSnapshot(ctx, record.ServiceName, record.NodeID)
	if err != nil {
		return err
	}
	revision, fingerprint := record.RepoRevision, params.Fingerprint
	if record.Type == task.TypeUpdate {
		revision, fingerprint = params.AppliedRevision, params.AppliedFingerprint
	}
	if params.Fingerprint == "" || record.RepoRevision == "" || fingerprint == "" || revision == "" || instance.ApplicationUnknown || instance.AppliedRevision != revision || instance.AppliedFingerprint != fingerprint || instance.AppliedServiceDir != params.ServiceDir {
		return store.ErrAppliedVersionChanged
	}
	if record.Type == task.TypeBackup {
		return validatePinnedRustic(ctx, db, record.NodeID, params)
	}
	return nil
}

func validatePinnedRustic(ctx context.Context, db *store.DB, node string, params task.Plan) error {
	rustic, err := db.AppliedRusticInstance(ctx, node)
	if err != nil {
		return err
	}
	if rustic.AppliedFingerprint != params.RusticFingerprint || rustic.AppliedServiceDir != params.RusticDir || (rustic.AppliedRevision != params.RusticRevision && params.Restore == nil) {
		return store.ErrAppliedVersionChanged
	}
	return nil
}
