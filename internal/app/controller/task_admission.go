package controller

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"time"

	"connectrpc.com/connect/v2"

	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
	"github.com/google/uuid"
)

func startOperation(ctx context.Context, db *store.DB, op task.Operation, target task.Attempt, c store.TaskAdmissionConstraints) (task.Attempt, error) {
	created, err := admitOperation(ctx, db, op, []task.Attempt{target}, c)
	if err != nil {
		return task.Attempt{}, err
	}
	return created[0], nil
}

// Workers can claim immediately after commit, so never create or truncate a log after admission.
func admitOperation(ctx context.Context, db *store.DB, op task.Operation, targets []task.Attempt, c store.TaskAdmissionConstraints) ([]task.Attempt, error) {
	var logs []string
	cleanup := func() {
		for _, path := range logs {
			_ = os.Remove(path)
		}
	}
	for _, target := range targets {
		if target.Phase == task.PhasePreparing {
			continue
		}
		f, err := os.OpenFile(target.LogPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			cleanup()
			return nil, fmt.Errorf("create task log: %w", err)
		}
		logs = append(logs, target.LogPath)
		if err := f.Close(); err != nil {
			cleanup()
			return nil, err
		}
	}
	created, err := db.AdmitOperation(ctx, op, targets, c)
	if err != nil {
		cleanup()
	}
	return created, err
}

func createNodeCaddyReloadTask(ctx context.Context, db *store.DB, cfg *config.ControllerConfig, availableNodeIDs map[string]struct{}, nodeID string, source task.Source) (task.Attempt, error) {
	if nodeID == "" {
		return task.Attempt{}, connect.NewError(connect.CodeInvalidArgument, "node_id is required")
	}
	if err := validateTaskTargetNode(ctx, db, cfg, nodeID, task.TypeCaddyReload); err != nil {
		return task.Attempt{}, err
	}
	service, err := repo.FindCaddyInfraService(cfg.RepoDir, availableNodeIDs)
	if err != nil {
		return task.Attempt{}, rpcError(connect.CodeFailedPrecondition, err)
	}
	serviceDir, err := filepath.Rel(cfg.RepoDir, service.Directory)
	if err != nil {
		return task.Attempt{}, rpcError(connect.CodeInternal, fmt.Errorf("resolve caddy service directory: %w", err))
	}
	params := task.Plan{ServiceDir: serviceDir}
	triggeredBy, _ := rpcutil.BearerSubject(ctx)
	taskID := uuid.NewString()
	op := task.Operation{OperationID: taskID, Type: task.TypeCaddyReload, ServiceName: service.Name, Source: source, TriggeredBy: triggeredBy}
	createdTask, err := startOperation(ctx, db, op, task.Attempt{
		TaskID: taskID, NodeID: nodeID, Plan: params, LogPath: filepath.Join(cfg.LogDir, "tasks", taskID+".log"),
	}, store.TaskAdmissionConstraints{})
	if err != nil {
		return task.Attempt{}, connectTaskAdmissionError(err)
	}
	return createdTask, nil
}

func createNodeCaddySyncTask(ctx context.Context, db *store.DB, cfg *config.ControllerConfig, availableNodeIDs map[string]struct{}, nodeID, serviceName string, fullRebuild bool, source task.Source) (task.Attempt, error) {
	if nodeID == "" {
		return task.Attempt{}, connect.NewError(connect.CodeInvalidArgument, "node_id is required")
	}
	if err := validateTaskTargetNode(ctx, db, cfg, nodeID, task.TypeCaddySync); err != nil {
		return task.Attempt{}, err
	}
	catalog, err := repo.CatalogAt(ctx, cfg.RepoDir, "HEAD")
	if err != nil {
		return task.Attempt{}, rpcError(connect.CodeFailedPrecondition, fmt.Errorf("resolve repo revision: %w", err))
	}
	var (
		serviceDirs []string
		matchedName string
		serviceDir  string
	)
	if fullRebuild {
		for _, service := range catalog.Services(availableNodeIDs) {
			if !repo.CaddyManaged(service) {
				continue
			}
			for _, targetNodeID := range service.TargetNodes {
				if targetNodeID != nodeID {
					continue
				}
				relativeDir, err := filepath.Rel(cfg.RepoDir, service.Directory)
				if err != nil {
					return task.Attempt{}, rpcError(connect.CodeInternal, fmt.Errorf("resolve service directory: %w", err))
				}
				serviceDirs = append(serviceDirs, relativeDir)
				break
			}
		}
		slices.Sort(serviceDirs)
		matchedName = ""
	} else {
		if serviceName == "" {
			return task.Attempt{}, connect.NewError(connect.CodeInvalidArgument, "service_name is required when full_rebuild is false")
		}
		service, err := catalog.Find(serviceName, availableNodeIDs)
		if err != nil {
			return task.Attempt{}, rpcError(connect.CodeNotFound, err)
		}
		if d := serviceDefinitionDecision(cfg, service, task.TypeCaddySync); d.err != nil {
			return task.Attempt{}, rpcError(connect.CodeFailedPrecondition, d.err)
		}
		if _, err := resolveTargetNodeIDs(service, []string{nodeID}); err != nil {
			return task.Attempt{}, rpcError(connect.CodeFailedPrecondition, err)
		}
		relativeDir, err := filepath.Rel(cfg.RepoDir, service.Directory)
		if err != nil {
			return task.Attempt{}, rpcError(connect.CodeInternal, fmt.Errorf("resolve service directory: %w", err))
		}
		serviceDirs = []string{relativeDir}
		serviceDir = relativeDir
		matchedName = service.Name
	}
	params := task.Plan{ServiceDir: serviceDir, ServiceDirs: serviceDirs, FullRebuild: fullRebuild}
	taskID := uuid.NewString()
	op := task.Operation{OperationID: taskID, Type: task.TypeCaddySync, ServiceName: matchedName, Source: source}
	createdTask, err := startOperation(ctx, db, op, task.Attempt{TaskID: taskID, NodeID: nodeID, Plan: params, RepoRevision: catalog.Commit(), LogPath: filepath.Join(cfg.LogDir, "tasks", taskID+".log")}, store.TaskAdmissionConstraints{})
	if err != nil {
		return task.Attempt{}, connectTaskAdmissionError(err)
	}
	return createdTask, nil
}

func (server *serviceCommands) syncCloudflareTunnel(ctx context.Context, name string, source task.Source) (task.Attempt, error) {
	service, _, err := server.currentService(ctx, name, "")
	if err != nil {
		return task.Attempt{}, err
	}
	if d := cloudflareTunnelDecision(ctx, server.db, server.cfg, service); d.err != nil {
		return task.Attempt{}, rpcError(connect.CodeFailedPrecondition, d.err)
	}
	cfg := server.cfg
	serviceDir, err := filepath.Rel(cfg.RepoDir, service.Directory)
	if err != nil {
		return task.Attempt{}, rpcError(connect.CodeInternal, fmt.Errorf("resolve service directory: %w", err))
	}
	params := task.Plan{ServiceDir: serviceDir}
	triggeredBy, _ := rpcutil.BearerSubject(ctx)
	taskID := uuid.NewString()
	op := task.Operation{OperationID: taskID, Type: task.TypeCloudflareTunnelSync, ServiceName: service.Name, Source: source, TriggeredBy: triggeredBy}
	createdTask, err := startOperation(ctx, server.db, op, task.Attempt{
		TaskID: taskID, Plan: params, RepoRevision: service.Commit, LogPath: filepath.Join(cfg.LogDir, "tasks", taskID+".log"),
	}, store.TaskAdmissionConstraints{})
	if err != nil {
		return task.Attempt{}, connectTaskAdmissionError(err)
	}
	server.taskQueue.Notify()
	return createdTask, nil
}

func chooseRusticMainNode(ctx context.Context, db *store.DB, cfg *config.ControllerConfig, availableNodeIDs map[string]struct{}, taskType task.Type) (string, error) {
	rusticService, err := repo.FindRusticInfraService(cfg.RepoDir, availableNodeIDs)
	if err != nil {
		return "", err
	}
	candidates := rusticMainNodes(cfg, rusticService)
	if len(candidates) == 0 {
		return "", errors.New("rustic infra service does not have any eligible main nodes")
	}
	online := make([]string, 0, len(candidates))
	for _, nodeID := range candidates {
		if err := validateTaskTargetNode(ctx, db, cfg, nodeID, taskType); err == nil {
			online = append(online, nodeID)
		}
	}
	if len(online) == 0 {
		return "", errors.New("no eligible online rustic main node is available")
	}
	return online[rand.Intn(len(online))], nil
}

func createNodeRusticMaintenanceTask(ctx context.Context, db *store.DB, cfg *config.ControllerConfig, availableNodeIDs map[string]struct{}, nodeID string, taskType task.Type, scope task.RusticScope, source task.Source, createdAt *time.Time) (task.Attempt, error) {
	if err := validateTaskTargetNode(ctx, db, cfg, nodeID, taskType); err != nil {
		return task.Attempt{}, err
	}
	rusticService, err := repo.FindRusticInfraService(cfg.RepoDir, availableNodeIDs)
	if err != nil {
		return task.Attempt{}, rpcError(connect.CodeFailedPrecondition, err)
	}
	if err := validateRusticServiceTargetNode(rusticService, nodeID); err != nil {
		return task.Attempt{}, rpcError(connect.CodeFailedPrecondition, err)
	}
	serviceDir, err := filepath.Rel(cfg.RepoDir, rusticService.Directory)
	if err != nil {
		return task.Attempt{}, rpcError(connect.CodeInternal, fmt.Errorf("resolve rustic service directory: %w", err))
	}
	params := task.Plan{ServiceDir: serviceDir, RusticScope: scope}
	triggeredBy, _ := rpcutil.BearerSubject(ctx)
	taskID := uuid.NewString()
	op := task.Operation{OperationID: taskID, Type: taskType, ServiceName: rusticService.Name, Source: source, TriggeredBy: triggeredBy, CreatedAt: derefTime(createdAt)}
	createdTask, err := startOperation(ctx, db, op, task.Attempt{
		TaskID: taskID, NodeID: nodeID, Plan: params, RepoRevision: rusticService.Commit,
		CreatedAt: op.CreatedAt, LogPath: filepath.Join(cfg.LogDir, "tasks", taskID+".log"),
	}, store.TaskAdmissionConstraints{})
	if err != nil {
		return task.Attempt{}, rpcError(connect.CodeInternal, err)
	}
	return createdTask, nil
}

func validateRusticServiceTargetNode(rusticService repo.Service, nodeID string) error {
	if rusticService.Meta.Infra == nil || rusticService.Meta.Infra.Rustic == nil {
		return fmt.Errorf("%s is not a rustic infra service", rusticService.Name)
	}
	if !slices.Contains(rusticService.TargetNodes, nodeID) {
		return fmt.Errorf("rustic infra service is not declared on node %q", nodeID)
	}
	return nil
}

func connectTaskAdmissionError(err error) error {
	if errors.Is(err, store.ErrNodeRetired) || errors.Is(err, store.ErrMigrationGuarded) || errors.Is(err, store.ErrAppliedVersionChanged) || errors.Is(err, store.ErrRetrySuperseded) {
		return rpcError(connect.CodeFailedPrecondition, err)
	}
	var activeServiceErr store.ActiveServiceTaskError
	if errors.As(err, &activeServiceErr) {
		return rpcError(connect.CodeFailedPrecondition, err)
	}
	var activeServiceInstanceErr store.ActiveServiceInstanceTaskError
	if errors.As(err, &activeServiceInstanceErr) {
		return rpcError(connect.CodeFailedPrecondition, err)
	}
	return rpcError(connect.CodeInternal, err)
}

func resolveTargetNodeIDs(service repo.Service, requested []string) ([]string, error) {
	nodes := requestedServiceNodes(service, requested)
	for _, node := range nodes {
		if !slices.Contains(service.TargetNodes, node) {
			return nil, fmt.Errorf("service %q is not declared on node %q", service.Name, node)
		}
	}
	return nodes, nil
}

func requestedServiceNodes(service repo.Service, requested []string) []string {
	if len(requested) == 0 {
		return service.TargetNodes
	}
	resolved := make([]string, 0, len(requested))
	seen := make(map[string]bool, len(requested))
	for _, nodeID := range requested {
		if !seen[nodeID] {
			resolved = append(resolved, nodeID)
			seen[nodeID] = true
		}
	}
	return resolved
}

func validateTaskTargetNode(ctx context.Context, db *store.DB, cfg *config.ControllerConfig, nodeID string, taskType task.Type) error {
	var snapshot store.NodeSnapshot
	var err error
	if task.RequiresOnlineNode(taskType) {
		snapshot, err = db.GetNodeSnapshot(ctx, nodeID)
	}
	d := taskNodeDecision(cfg, nodeID, taskType, snapshot.IsOnline)
	if err != nil && d.reason == reasonNodeOffline {
		return rpcError(connect.CodeFailedPrecondition, err)
	}
	if d.err != nil {
		return rpcError(connect.CodeFailedPrecondition, d.err)
	}
	return nil
}
