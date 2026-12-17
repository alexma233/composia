package controller

import (
	"context"
	"slices"

	"connectrpc.com/connect/v2"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
)

// An implicit request never expands to include recovery targets.
func readServiceTarget(ctx context.Context, db *store.DB, service, node string, declared bool) (serviceTarget, error) {
	t := serviceTarget{service: service, node: node, declared: declared}
	if !declared {
		owner, err := db.RecoveryTarget(ctx, service, node)
		if err != nil {
			return t, err
		}
		t.recovery = owner
	}
	guard, err := db.MigrationGuard(ctx, service, node)
	if err != nil {
		return t, err
	}
	t.guarded = guard != ""
	t.busy, err = db.HasActiveServiceInstanceTask(ctx, service, node)
	return t, err
}

// Use the store's restore exceptions for both previews and commands. Admission rechecks under the write lock.
func (t serviceTarget) check(ctx context.Context, db *store.DB, kind task.Type) actionDecision {
	var err error
	if kind == task.TypeMigrate {
		t.busy, err = db.MigrationBlocked(ctx, t.service)
	} else if t.busy {
		t.busy, err = db.HasConflictingServiceInstanceTask(ctx, t.service, t.node, kind)
	}
	if err != nil {
		return actionDecision{"", err}
	}
	return t.decision(kind)
}

func cloudflareTunnelDecision(ctx context.Context, db *store.DB, cfg *config.ControllerConfig, service repo.Service) actionDecision {
	if d := serviceDefinitionDecision(cfg, service, task.TypeCloudflareTunnelSync); d.err != nil {
		return d
	}
	// Unlike a repository edit, a service-wide operation also conflicts with a waiting restore.
	busy, err := db.HasActiveServiceTask(ctx, service.Name)
	if err == nil && !busy {
		busy, err = db.WaitingRestore(ctx, service.Name, "")
	}
	if err != nil {
		return actionDecision{"", err}
	}
	if busy {
		return actionDecision{"", store.ActiveServiceTaskError{ServiceName: service.Name}}
	}
	return actionDecision{}
}

func (server *serviceCommands) currentService(ctx context.Context, name, base string) (repo.Service, *repo.Catalog, error) {
	if name == "" {
		return repo.Service{}, nil, connect.NewError(connect.CodeInvalidArgument, "service_name is required")
	}
	catalog, err := repo.CatalogAt(ctx, server.cfg.RepoDir, "HEAD")
	if err != nil {
		return repo.Service{}, nil, rpcError(connect.CodeFailedPrecondition, err)
	}
	if base != "" && base != catalog.Commit() {
		return repo.Service{}, nil, staleRevision(base, catalog.Commit())
	}
	service, err := catalog.Find(name, server.availableNodeIDs)
	if err != nil {
		return repo.Service{}, nil, rpcError(connect.CodeNotFound, err)
	}
	return service, catalog, nil
}

// A preview has no execution identity, timestamps, log, or remote discovery results.
type serviceTaskPlan struct {
	task.Attempt
	discovery *repo.Service
}

func (server *serviceCommands) planServiceTasks(ctx context.Context, serviceName string, nodeIDs []string, kind task.Type, dataNames []string, options serviceTaskCreateOptions) ([]serviceTaskPlan, error) {
	service, catalog, err := server.currentService(ctx, serviceName, options.BaseRevision)
	if err != nil {
		return nil, err
	}
	if kind == task.TypeDNSUpdate || kind == task.TypeCaddySync {
		if d := serviceDefinitionDecision(server.cfg, service, kind); d.err != nil {
			return nil, rpcError(connect.CodeFailedPrecondition, d.err)
		}
	}
	revision := service.Commit
	nodes := requestedServiceNodes(service, nodeIDs)
	if len(nodes) == 0 {
		return nil, connect.Errorf(connect.CodeFailedPrecondition, "service %q does not have any target nodes", serviceName)
	}
	params := task.Plan{
		ServiceDir: mustRelativeServiceDir(server.cfg.RepoDir, service.Directory),
		DataNames:  dataNames, ImageNames: options.ImageNames, ImageCheckBatchID: options.ImageCheckBatchID,
		ComposeRecreateMode: options.ComposeRecreateMode, Preparation: options.Preparation,
	}
	if kind == task.TypeImageCheck {
		if sameNodeSet(nodes, service.TargetNodes) {
			nodes = service.TargetNodes
		}
		params.SemverAllow = effectiveControllerSemverAllow(server.cfg)
	}
	if plan := params.Preparation; plan != nil {
		params.UpdateBackup = len(plan.BackupData) > 0
		params.UpdateRepoEdit = len(plan.Images) > 0
	}
	if kind == task.TypeDeploy || kind == task.TypeUpdate {
		params.CaddyReloadDir, err = caddyReloadDir(server.cfg, server.availableNodeIDs, service)
		if err != nil {
			return nil, err
		}
		params.StopProject = repo.ComposeProjectName(service.Meta.ProjectName, service.Name)
		params.RusticInfra = service.Meta.Infra != nil && service.Meta.Infra.Rustic != nil
		desired, err := catalog.Render(ctx, params.ServiceDir, serviceDecryptor(server.cfg))
		if err != nil {
			return nil, rpcError(connect.CodeFailedPrecondition, err)
		}
		params.Fingerprint = desired.Fingerprint
		if options.RetryRevision != "" {
			if options.RetryFingerprint != params.Fingerprint || options.RetryServiceDir != params.ServiceDir {
				return nil, connect.NewError(connect.CodeFailedPrecondition, "service configuration changed; start a new action")
			}
			revision = options.RetryRevision
		}
	}
	if options.Source == "" {
		options.Source = task.SourceCLI
	}
	plans := make([]serviceTaskPlan, 0, len(nodes))
	groups := make(map[string][]string)
	for _, node := range nodes {
		plan := serviceTaskPlan{
			Attempt: task.Attempt{
				Plan: params, Type: kind, Source: options.Source, ServiceName: serviceName, NodeID: node, RepoRevision: revision,
				AttemptOfTaskID: options.AttemptOfTaskID, CreatedAt: derefTime(options.CreatedAt),
				DedupeKey: dedupeTaskKey(options.DedupeKey, node),
			},
		}
		if err := server.planServiceTarget(ctx, service, &plan, options); err != nil {
			return nil, err
		}
		if plan.discovery != nil {
			groups[plan.Plan.Fingerprint] = append(groups[plan.Plan.Fingerprint], node)
		}
		plans = append(plans, plan)
	}
	for i := range plans {
		plans[i].Plan.DiscoveryNodes = groups[plans[i].Plan.Fingerprint]
	}
	return plans, nil
}

func (server *serviceCommands) planServiceTarget(ctx context.Context, service repo.Service, plan *serviceTaskPlan, options serviceTaskCreateOptions) error {
	node, kind, params := plan.NodeID, plan.Type, &plan.Plan
	target, err := readServiceTarget(ctx, server.db, service.Name, node, slices.Contains(service.TargetNodes, node))
	if err != nil {
		return rpcError(connect.CodeInternal, err)
	}
	var instance store.ServiceInstanceSnapshot
	useApplied := kind == task.TypeBackup || kind == task.TypeRestart || kind == task.TypeImageCheck
	if useApplied || kind == task.TypeUpdate || kind == task.TypeStop {
		instance, err = server.db.GetServiceInstanceSnapshot(ctx, service.Name, node)
		if err != nil {
			return rpcError(connect.CodeFailedPrecondition, err)
		}
		if instance.AppliedRevision != "" {
			params.AppliedRevision, params.AppliedFingerprint = instance.AppliedRevision, instance.AppliedFingerprint
		}
		if kind == task.TypeUpdate {
			target.current = serviceVersion(instance, desiredVersion{params.ServiceDir, params.Fingerprint}).Status == versionCurrent
		}
	}
	if d := target.check(ctx, server.db, kind); d.err != nil {
		return rpcError(connect.CodeFailedPrecondition, d.err)
	}
	if err := validateTaskTargetNode(ctx, server.db, server.cfg, node, kind); err != nil {
		return err
	}
	if options.RetryRevision != "" && instance.Consistency != nil && instance.Consistency.RepoRevision == instance.AppliedRevision {
		check := instance.Consistency
		checkFiles := kind == task.TypeRestart || kind == task.TypeBackup || kind == task.TypeImageCheck || params.UpdateBackup
		if (checkFiles && check.Files.Status == store.ConsistencyDrifted) || (kind == task.TypeImageCheck && check.Compose.Status == store.ConsistencyDrifted) {
			return connect.Errorf(connect.CodeFailedPrecondition, "service %q has drifted on node %q", service.Name, node)
		}
	}
	if kind == task.TypeStop {
		return server.planStop(ctx, service, instance, target.recovery, plan)
	}
	if useApplied {
		version, err := appliedRevision(ctx, server.cfg, instance)
		if err != nil {
			return rpcError(connect.CodeFailedPrecondition, err)
		}
		local := version.Definition
		plan.RepoRevision, params.ServiceDir, params.Fingerprint = version.Commit, version.Directory, version.Fingerprint
		if options.RetryRevision != "" && (options.RetryFingerprint != instance.AppliedFingerprint || options.RetryServiceDir != instance.AppliedServiceDir) {
			return connect.NewError(connect.CodeFailedPrecondition, "applied configuration changed; start a new action")
		}
		if d := serviceDefinitionDecision(server.cfg, local, kind); d.err != nil {
			if kind == task.TypeRestart {
				return editError(rpcError(connect.CodeFailedPrecondition, d.err), "RESTART_CONFIG_ONLY_SERVICE")
			}
			return rpcError(connect.CodeFailedPrecondition, d.err)
		}
		switch {
		case kind == task.TypeRestart:
			params.StopProject = repo.ComposeProjectName(local.Meta.ProjectName, local.Name)
		case kind == task.TypeBackup:
			params.DataNames, err = repo.ValidateRequestedBackupDataNames(local, params.DataNames)
			if err != nil {
				return rpcError(connect.CodeFailedPrecondition, err)
			}
		case kind == task.TypeImageCheck && options.RetryRevision == "":
			plan.discovery = &local
		}
	}
	if kind == task.TypeBackup || params.UpdateBackup {
		if err := pinAppliedRustic(ctx, server.db, server.cfg, node, params); err != nil {
			return rpcError(connect.CodeFailedPrecondition, err)
		}
	}
	return nil
}

func (server *serviceCommands) planStop(ctx context.Context, service repo.Service, instance store.ServiceInstanceSnapshot, owner task.Attempt, plan *serviceTaskPlan) error {
	params := &plan.Plan
	// A failed startup can leave a switched project without trusted Applied, even on a declared node.
	if instance.ApplicationUnknown && owner.TaskID == "" {
		var err error
		owner, err = server.db.RecoveryTarget(ctx, service.Name, plan.NodeID)
		if err != nil {
			return rpcError(connect.CodeInternal, err)
		}
	}
	if owner.TaskID != "" {
		pinned := owner.Plan
		plan.RepoRevision = owner.RepoRevision
		params.ServiceDir, params.StopProject, params.CaddyReloadDir = pinned.ServiceDir, pinned.StopProject, pinned.CaddyReloadDir
		params.Fingerprint = pinned.Fingerprint
		if owner.Type == task.TypeMigrate {
			params.Fingerprint = pinned.AppliedFingerprint
		}
		return nil
	}
	if instance.AppliedRevision != "" && !instance.ApplicationUnknown {
		local, err := appliedDefinition(ctx, server.cfg, instance)
		if err != nil {
			return rpcError(connect.CodeFailedPrecondition, err)
		}
		service = local
		params.ServiceDir, plan.RepoRevision = instance.AppliedServiceDir, instance.AppliedRevision
	}
	params.Fingerprint = instance.AppliedFingerprint
	if params.Fingerprint == "" {
		// Failure to render must not prevent stopping a known project.
		params.Fingerprint, _ = serviceFingerprint(ctx, server.cfg, plan.RepoRevision, params.ServiceDir)
	}
	params.StopProject = repo.ComposeProjectName(service.Meta.ProjectName, service.Name)
	dir, err := caddyReloadDir(server.cfg, server.availableNodeIDs, service)
	params.CaddyReloadDir = dir
	return err
}
