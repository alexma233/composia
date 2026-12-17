package controller

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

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

func serviceFingerprint(ctx context.Context, cfg *config.ControllerConfig, revision, dir string) (string, error) {
	extras, err := persistentServiceExtraFiles(cfg, revision, dir)
	if err != nil {
		return "", err
	}
	files, err := repo.ServiceManifest(ctx, cfg.RepoDir, revision, dir, extras)
	if err != nil {
		return "", err
	}
	return repo.ServiceFingerprint(files), nil
}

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

func appliedService(cfg *config.ControllerConfig, instance store.ServiceInstanceSnapshot) (repo.Service, error) {
	if instance.ApplicationUnknown || instance.AppliedRevision == "" || instance.AppliedFingerprint == "" {
		return repo.Service{}, fmt.Errorf("%s@%s has no trusted applied configuration; deploy first", instance.ServiceName, instance.NodeID)
	}
	service, err := repo.FindHistoricalServiceAtRevision(cfg.RepoDir, instance.AppliedRevision, instance.AppliedServiceDir)
	if err != nil {
		return repo.Service{}, err
	}
	if service.Name != instance.ServiceName {
		return repo.Service{}, fmt.Errorf("service %q does not match its applied configuration", instance.ServiceName)
	}
	return service, nil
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

// The worktree locates the directory only. Targets and policy must come from the same commit as the bundle.
func savedService(cfg *config.ControllerConfig, nodes map[string]struct{}, name, revision string) (repo.Service, error) {
	service, err := repo.FindService(cfg.RepoDir, nodes, name)
	if err != nil {
		return repo.Service{}, err
	}
	dir, err := filepath.Rel(cfg.RepoDir, service.Directory)
	if err != nil {
		return repo.Service{}, err
	}
	service, err = repo.FindServiceAtRevision(cfg.RepoDir, revision, dir, nodes)
	if err != nil {
		return repo.Service{}, err
	}
	if service.Name != name {
		return repo.Service{}, fmt.Errorf("service %q does not match the requested revision", name)
	}
	return service, nil
}

// Rendering failure must not hide the service or turn its last application into a match.
func desiredServiceVersion(ctx context.Context, cfg *config.ControllerConfig, service repo.Service) (string, desiredVersion) {
	revision, err := repo.CurrentRevision(cfg.RepoDir)
	if err != nil {
		return "", desiredVersion{}
	}
	dir := mustRelativeServiceDir(cfg.RepoDir, service.Directory)
	fingerprint, err := serviceFingerprint(ctx, cfg, revision, dir)
	if err != nil {
		return revision, desiredVersion{}
	}
	return revision, desiredVersion{dir, fingerprint}
}

func instanceVersionActions(ctx context.Context, db *store.DB, cfg *config.ControllerConfig, nodes map[string]store.NodeSnapshot, instance store.ServiceInstanceSnapshot, version *controllerv1.ServiceVersion) *controllerv1.ServiceActionCapabilities {
	phase, err := db.WaitingRestorePhase(ctx, instance.ServiceName, instance.NodeID)
	if err != nil || !instance.IsDeclared && phase != backup.PhaseSwitched {
		return buildDisabledServiceActionCapabilities(reasonServiceNotDeclared)
	}
	local, err := appliedService(cfg, instance)
	if err != nil {
		return buildDisabledServiceActionCapabilities("")
	}
	local.TargetNodes = []string{instance.NodeID}
	actions := buildServiceActionCapabilities(cfg, configuredNodeIDs(cfg), nodes, local)
	actions.Update = &controllerv1.Capability{Enabled: version.Status == versionCurrent}
	if actions.Update.Enabled {
		actions.Update = taskTargetNodeCapability(cfg, nodes, instance.NodeID, task.TypeUpdate)
	}
	if actions.Restart.Enabled {
		actions.Restart = taskTargetNodeCapability(cfg, nodes, instance.NodeID, task.TypeRestart)
	}
	if actions.ImageCheck.Enabled {
		actions.ImageCheck = taskTargetNodeCapability(cfg, nodes, instance.NodeID, task.TypeImageCheck)
	}
	if phase != "" {
		actions.Update, actions.Restore = disabledCapability(""), disabledCapability("")
	}
	if guard, err := db.MigrationGuard(ctx, instance.ServiceName, instance.NodeID); err != nil || guard != "" {
		actions.Update, actions.Restart, actions.Restore = disabledCapability(""), disabledCapability(""), disabledCapability("")
	}
	if blocked, err := db.MigrationBlocked(ctx, instance.ServiceName); err != nil || blocked || !actions.Update.Enabled {
		actions.Migrate = disabledCapability("")
	}
	backupEnabled := len(repo.EnabledBackupDataNames(local)) != 0
	migrateData := actions.Migrate.GetEnabled() && !actions.MigrateConfigOnly
	if backupEnabled || migrateData {
		if err := pinAppliedRustic(ctx, db, cfg, instance.NodeID, &serviceTaskParams{}); err != nil {
			if backupEnabled {
				actions.Backup = disabledCapability(reasonMissingBackupIntegration)
			}
			if migrateData {
				actions.Migrate = disabledCapability(reasonMissingBackupIntegration)
			}
		} else if backupEnabled {
			actions.Backup = taskTargetNodeCapability(cfg, nodes, instance.NodeID, task.TypeBackup)
		}
	}
	if phase != "" && phase != backup.PhaseSwitched {
		actions.Backup, actions.Restart = disabledCapability(""), disabledCapability("")
	}
	if !instance.IsDeclared {
		verification := buildDisabledServiceActionCapabilities(reasonServiceNotDeclared)
		verification.Backup, verification.Restart = actions.Backup, actions.Restart
		return verification
	}
	return actions
}

func serviceVersionActions(ctx context.Context, db *store.DB, cfg *config.ControllerConfig, available map[string]struct{}, nodes map[string]store.NodeSnapshot, service repo.Service, instances []store.ServiceInstanceSnapshot, desired desiredVersion) (*controllerv1.ServiceActionCapabilities, map[string]*controllerv1.ServiceActionCapabilities) {
	actions := buildServiceActionCapabilities(cfg, available, nodes, service)
	actions.Backup, actions.ImageCheck, actions.Restart, actions.Update = enabledCapability(), enabledCapability(), enabledCapability(), enabledCapability()
	byNode := make(map[string]*controllerv1.ServiceActionCapabilities)
	for _, instance := range instances {
		version := serviceVersion(instance, desired)
		byNode[instance.NodeID] = instanceVersionActions(ctx, db, cfg, nodes, instance, version)
	}
	canMigrate := false
	for _, node := range service.TargetNodes {
		local := byNode[node]
		if !local.GetBackup().GetEnabled() {
			actions.Backup = local.GetBackup()
		}
		if !local.GetImageCheck().GetEnabled() {
			actions.ImageCheck = local.GetImageCheck()
		}
		if !local.GetRestart().GetEnabled() {
			actions.Restart = local.GetRestart()
		}
		if !local.GetUpdate().GetEnabled() {
			actions.Update = &controllerv1.Capability{}
		}
		canMigrate = canMigrate || local.GetMigrate().GetEnabled()
	}
	if !canMigrate {
		actions.Migrate = disabledCapability("")
	}
	return actions, byNode
}

func setInstanceVersion(detail *controllerv1.ServiceInstanceDetail, instance store.ServiceInstanceSnapshot, revision string, desired desiredVersion, actions *controllerv1.ServiceActionCapabilities) {
	detail.Version, detail.Actions = serviceVersion(instance, desired), actions
	detail.PendingDeployRevision = ""
	if detail.Version.Status == versionPending && instance.IsDeclared {
		detail.PendingDeployRevision = revision
	}
}

func pinAppliedRustic(ctx context.Context, db *store.DB, cfg *config.ControllerConfig, node string, params *serviceTaskParams) error {
	instance, err := db.AppliedRusticInstance(ctx, node)
	if err != nil {
		return err
	}
	rustic, err := appliedService(cfg, instance)
	if err != nil {
		return err
	}
	if rustic.Meta.Infra == nil || rustic.Meta.Infra.Rustic == nil {
		return fmt.Errorf("%s is not a rustic infra service", rustic.Name)
	}
	if err := validateRusticServiceTargetNode(rustic, node); err != nil {
		return err
	}
	params.RusticRevision, params.RusticFingerprint = instance.AppliedRevision, instance.AppliedFingerprint
	params.RusticDir = instance.AppliedServiceDir
	return nil
}

func validateServiceTaskVersion(ctx context.Context, db *store.DB, record task.Attempt, params serviceTaskParams) error {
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
			return fmt.Errorf("deployment has no pinned configuration; start a new deployment")
		}
		return nil
	case task.TypeRestore:
		plan := params.Restore
		if plan == nil || (record.ParentTaskID != "") != (plan.Action == backup.ActionMigration) || params.Fingerprint == "" || record.RepoRevision == "" || params.RusticRevision == "" {
			return fmt.Errorf("restore requires a pinned restore plan")
		}
		if (plan.Action == backup.ActionApply || plan.Action == backup.ActionImport || plan.Action == backup.ActionMigration) && (plan.Progress.Phase == "" || plan.Progress.Phase == backup.PhaseStaging) {
			target, err := db.GetServiceInstanceSnapshot(ctx, record.ServiceName, record.NodeID)
			if err != nil {
				return err
			}
			if target.ApplicationUnknown || target.AppliedRevision != plan.PreviousRevision || target.AppliedFingerprint != plan.PreviousFingerprint {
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
	if params.Fingerprint == "" || record.RepoRevision == "" || fingerprint == "" || revision == "" || instance.ApplicationUnknown || instance.AppliedRevision != revision || instance.AppliedFingerprint != fingerprint {
		return store.ErrAppliedVersionChanged
	}
	if record.Type == task.TypeBackup {
		return validatePinnedRustic(ctx, db, record.NodeID, params)
	}
	return nil
}

func validatePinnedRustic(ctx context.Context, db *store.DB, node string, params serviceTaskParams) error {
	rustic, err := db.AppliedRusticInstance(ctx, node)
	if err != nil {
		return err
	}
	if rustic.AppliedFingerprint != params.RusticFingerprint || rustic.AppliedServiceDir != params.RusticDir || (rustic.AppliedRevision != params.RusticRevision && params.Restore == nil) {
		return store.ErrAppliedVersionChanged
	}
	return nil
}
