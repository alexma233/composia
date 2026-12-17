package controller

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"connectrpc.com/connect/v2"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	secretutil "forgejo.alexma.top/alexma233/composia/internal/platform/secret"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
)

func serviceDecryptor(cfg *config.ControllerConfig) repo.SecretSource {
	return func() ([32]byte, func([]byte) (string, error), error) {
		if cfg.Secrets == nil {
			return [32]byte{}, nil, errSecretsNotConfigured
		}
		return secretutil.OpenDecryptor(cfg.Secrets)
	}
}

// A pin identifies an existing installation, artifact, or operation, never a worktree lookup.
type servicePin struct {
	commit, dir, name, fingerprint string
}

var errServiceNameMismatch = errors.New("service directory does not match task service")

func (pin servicePin) resolve(ctx context.Context, cfg *config.ControllerConfig, targets []string) (repo.ServiceRevision, error) {
	if pin.commit == "" || pin.dir == "" || pin.fingerprint == "" {
		return repo.ServiceRevision{}, repo.ErrVersionMismatch
	}
	return pin.render(ctx, cfg, targets)
}

func (pin servicePin) render(ctx context.Context, cfg *config.ControllerConfig, targets []string) (repo.ServiceRevision, error) {
	catalog, err := repo.CatalogAt(ctx, cfg.RepoDir, pin.commit)
	if err != nil {
		return repo.ServiceRevision{}, err
	}
	if catalog.Commit() != pin.commit {
		return repo.ServiceRevision{}, repo.ErrVersionMismatch
	}
	if pin.name != "" && catalog.Name(pin.dir) != pin.name {
		return repo.ServiceRevision{}, errServiceNameMismatch
	}
	var version repo.ServiceRevision
	if len(targets) != 0 {
		version, err = catalog.Candidate(ctx, pin.dir, targets, configuredNodeIDs(cfg), serviceDecryptor(cfg))
	} else {
		version, err = catalog.Render(ctx, pin.dir, serviceDecryptor(cfg))
	}
	if err != nil {
		return repo.ServiceRevision{}, err
	}
	if pin.fingerprint != "" && version.Fingerprint != pin.fingerprint {
		return repo.ServiceRevision{}, repo.ErrVersionMismatch
	}
	return version, nil
}

func renderService(ctx context.Context, cfg *config.ControllerConfig, revision, dir string) (repo.ServiceRevision, error) {
	catalog, err := repo.CatalogAt(ctx, cfg.RepoDir, revision)
	if err != nil {
		return repo.ServiceRevision{}, err
	}
	return catalog.Render(ctx, dir, serviceDecryptor(cfg))
}

func serviceFingerprint(ctx context.Context, cfg *config.ControllerConfig, revision, dir string) (string, error) {
	version, err := renderService(ctx, cfg, revision, dir)
	return version.Fingerprint, err
}

func savedService(cfg *config.ControllerConfig, nodes map[string]struct{}, name, revision string) (repo.Service, error) {
	catalog, err := repo.CatalogAt(context.Background(), cfg.RepoDir, revision)
	if err != nil {
		return repo.Service{}, err
	}
	return catalog.Find(name, nodes)
}

func appliedRevision(ctx context.Context, cfg *config.ControllerConfig, instance store.ServiceInstanceSnapshot) (repo.ServiceRevision, error) {
	if instance.ApplicationUnknown || instance.ServiceName == "" || instance.AppliedRevision == "" || instance.AppliedFingerprint == "" {
		return repo.ServiceRevision{}, fmt.Errorf("%s@%s has no trusted applied configuration; deploy first", instance.ServiceName, instance.NodeID)
	}
	pin := servicePin{instance.AppliedRevision, instance.AppliedServiceDir, instance.ServiceName, instance.AppliedFingerprint}
	return pin.resolve(ctx, cfg, nil)
}

// Scheduling and stopping a known project depend on metadata, not the current decryption key.
func appliedDefinition(ctx context.Context, cfg *config.ControllerConfig, instance store.ServiceInstanceSnapshot) (repo.Service, error) {
	if instance.ApplicationUnknown || instance.AppliedRevision == "" || instance.AppliedFingerprint == "" {
		return repo.Service{}, repo.ErrVersionMismatch
	}
	catalog, err := repo.CatalogAt(ctx, cfg.RepoDir, instance.AppliedRevision)
	if err != nil {
		return repo.Service{}, err
	}
	if catalog.Commit() != instance.AppliedRevision || catalog.Name(instance.AppliedServiceDir) != instance.ServiceName {
		return repo.Service{}, repo.ErrVersionMismatch
	}
	return catalog.Historical(instance.AppliedServiceDir)
}

func backupSource(ctx context.Context, cfg *config.ControllerConfig, b store.BackupDetail) (repo.ServiceRevision, error) {
	if b.Status != string(task.StatusSucceeded) || strings.TrimSpace(b.ArtifactRef) == "" {
		return repo.ServiceRevision{}, fmt.Errorf("backup %q has no successful artifact", b.BackupID)
	}
	if b.ServiceName == "" || b.SourceRevision == "" || b.SourceFingerprint == "" || b.SourceDir == "" {
		return repo.ServiceRevision{}, errors.New("backup has no verifiable applied configuration")
	}
	pin := servicePin{b.SourceRevision, b.SourceDir, b.ServiceName, b.SourceFingerprint}
	source, err := pin.resolve(ctx, cfg, nil)
	if err != nil {
		return repo.ServiceRevision{}, fmt.Errorf("backup configuration no longer matches its pinned version: %w", err)
	}
	return source, nil
}

// Manifest, install, consistency and runtime requests must agree on the exact authorized input.
func taskServiceRevision(ctx context.Context, cfg *config.ControllerConfig, record task.Attempt, params task.Plan, requested string, previous bool) (repo.ServiceRevision, error) {
	dir, err := authorizedBundleServiceDir(record, params, requested)
	if err != nil {
		return repo.ServiceRevision{}, err
	}
	primary, _ := cleanBundleServiceDir(params.ServiceDir)
	pin := servicePin{record.RepoRevision, dir, record.ServiceName, params.Fingerprint}
	var targets []string
	rustic := dir != primary && record.Type != task.TypeCaddySync
	switch {
	case previous:
		switch {
		case dir != primary:
			return repo.ServiceRevision{}, connect.NewError(connect.CodePermissionDenied, "only the target has a previous configuration")
		case (record.Type == task.TypeMigrate || record.Type == task.TypeDeploy) && params.Migration != nil && record.NodeID == params.TargetNodeID && params.Migration.PreviousRevision != "":
			pin.commit, pin.fingerprint = params.Migration.PreviousRevision, params.Migration.PreviousFingerprint
		case record.Type == task.TypeRestore && params.Restore != nil && params.Restore.PreviousRevision != "":
			pin.commit, pin.fingerprint = params.Restore.PreviousRevision, params.Restore.PreviousFingerprint
		default:
			return repo.ServiceRevision{}, connect.NewError(connect.CodePermissionDenied, "no previous configuration for this task")
		}
	case rustic:
		pin = servicePin{params.RusticRevision, dir, "", params.RusticFingerprint}
	case dir != primary:
		pin.name = ""
	case params.Migration != nil:
		targets = params.Migration.FinalNodes
		if record.NodeID == params.TargetNodeID && len(targets) == 0 {
			return repo.ServiceRevision{}, connect.NewError(connect.CodeFailedPrecondition, "missing migration topology")
		}
	}
	if dir == primary && pin.name == "" {
		return repo.ServiceRevision{}, rpcError(connect.CodePermissionDenied, errServiceNameMismatch)
	}

	var version repo.ServiceRevision
	checkCurrent := record.Type == task.TypeCaddySync && params.Migration == nil
	if checkCurrent || record.Type == task.TypeRusticInit || record.Type == task.TypeRusticForget || record.Type == task.TypeRusticPrune {
		// These checks are authorized by a saved commit and directory, not an Applied fingerprint.
		version, err = pin.render(ctx, cfg, nil)
	} else {
		version, err = pin.resolve(ctx, cfg, targets)
	}
	if errors.Is(err, errServiceNameMismatch) {
		return repo.ServiceRevision{}, rpcError(connect.CodePermissionDenied, err)
	}
	if err == nil && rustic {
		err = validateRusticServiceTargetNode(version.Definition, record.NodeID)
	}
	if err != nil {
		return repo.ServiceRevision{}, rpcError(connect.CodeFailedPrecondition, err)
	}
	if checkCurrent {
		current, err := repo.CatalogAt(ctx, cfg.RepoDir, "HEAD")
		if err != nil {
			return repo.ServiceRevision{}, rpcError(connect.CodeInternal, err)
		}
		if current.Commit() != version.Commit {
			desired, err := current.Render(ctx, dir, serviceDecryptor(cfg))
			if err != nil || desired.Fingerprint != version.Fingerprint {
				return repo.ServiceRevision{}, connect.NewError(connect.CodeFailedPrecondition, "controller service files changed since this check was queued")
			}
		}
	}
	return version, nil
}
