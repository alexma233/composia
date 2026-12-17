package controller

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	corenotify "forgejo.alexma.top/alexma233/composia/internal/core/notify"
	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
)

type controllerRuntime struct {
	db             *store.DB
	configPath     string
	reloadRequests chan reloadRequest
	startedAt      time.Time
	current        atomic.Pointer[controllerGeneration]

	workspace   workspaceState
	networkMu   sync.Mutex
	admission   containerAdmission
	taskQueue   *taskQueueNotifier
	links       *nodeLinks
	execManager *execTunnelManager

	webStore *webSessionStore

	mu       sync.Mutex
	calls    map[*controllerCall]struct{}
	stopping bool
	requests sync.WaitGroup
}

func newControllerRuntime(db *store.DB, configPath string) *controllerRuntime {
	return &controllerRuntime{
		db:             db,
		configPath:     configPath,
		startedAt:      time.Now().UTC(),
		reloadRequests: make(chan reloadRequest, 1),
		taskQueue:      newTaskQueueNotifier(),
		links:          &nodeLinks{},
		execManager:    newExecTunnelManager(),
		webStore:       &webSessionStore{sessions: make(map[string]webSession)},
		calls:          make(map[*controllerCall]struct{}),
	}
}

func runControllerRuntime(ctx context.Context, configPath string, cfg *config.ControllerConfig, raw []byte) error {
	if err := os.MkdirAll(cfg.StateDir, 0o750); err != nil { //nolint:gosec // Only the startup config can select the state directory.
		return fmt.Errorf("create controller state_dir %q: %w", cfg.StateDir, err)
	}
	taskLogs := filepath.Join(cfg.LogDir, "tasks")
	if err := os.MkdirAll(taskLogs, 0o750); err != nil { //nolint:gosec // Only the startup config can select the log directory.
		return fmt.Errorf("create controller task log_dir %q: %w", taskLogs, err)
	}
	db, err := store.Open(cfg.StateDir)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	runtime := newControllerRuntime(db, configPath)
	if err := runtime.install(ctx, cfg, raw, false); err != nil {
		return err
	}
	if err := db.MarkOfflineNodesBefore(ctx, time.Now().Add(-heartbeatOfflineAfter)); err != nil {
		return err
	}
	if _, _, err := db.SweepExpiredTaskExecutions(ctx, time.Now().UTC()); err != nil {
		return err
	}
	if err := db.RecoverControllerAttempts(ctx, time.Now().UTC()); err != nil {
		return err
	}

	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", cfg.ListenAddr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.ListenAddr, err)
	}
	return runtime.serve(ctx, listener)
}

func (runtime *controllerRuntime) serve(ctx context.Context, listener net.Listener) error {
	ctx, cancel := context.WithCancel(ctx)
	stopReloadSignals := watchControllerReloadSignals(ctx, runtime.reloadRequests)
	defer stopReloadSignals()

	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	protocols.SetUnencryptedHTTP2(true)
	server := &http.Server{
		Handler: runtime, Protocols: protocols, ReadHeaderTimeout: 5 * time.Second,
	}

	var background sync.WaitGroup
	background.Go(func() { runtime.runReloads(ctx) })
	background.Go(func() { runtime.execManager.runSessionSweeper(ctx, execSessionSweepInterval) })
	background.Go(func() { runTaskOutbox(ctx, runtime) })
	background.Go(func() {
		runControllerTasks(ctx, func() *controllerTaskExecutor { return runtime.current.Load().executor })
	})
	background.Go(func() { sweepOfflineNodes(ctx, runtime) })
	background.Go(func() { sweepTaskExecutionLeases(ctx, runtime.db, runtime.taskQueue) })
	background.Go(func() { autoPullRepo(ctx, runtime) })
	background.Go(func() { runScheduledTasks(ctx, runtime) })
	background.Go(func() {
		<-ctx.Done()
		runtime.stop()
		shutdownCtx, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if server.Shutdown(shutdownCtx) != nil {
			_ = server.Close()
		}
	})

	log.Printf("composia controller listening on %s", listener.Addr())
	err := server.Serve(listener)
	cancel()
	background.Wait()
	runtime.requests.Wait()
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("run controller server: %w", err)
	}
	return nil
}

func sweepTaskExecutionLeases(ctx context.Context, db *store.DB, taskQueue *taskQueueNotifier) {
	ticker := time.NewTicker(offlineSweepInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			requeued, lost, err := db.SweepExpiredTaskExecutions(ctx, time.Now().UTC())
			if err != nil {
				log.Printf("task execution sweep failed: %v", err)
				continue
			}
			if requeued > 0 {
				taskQueue.Notify()
			}
			if lost > 0 {
				log.Printf("task execution leases lost: count=%d", lost)
			}
		}
	}
}

func sweepOfflineNodes(ctx context.Context, runtime *controllerRuntime) {
	db := runtime.db
	ticker := time.NewTicker(offlineSweepInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			notifier := runtime.current.Load().executor.notifier
			before, err := buildNodeSnapshotMap(ctx, db)
			if err != nil {
				log.Printf("offline sweep snapshot failed: %v", err)
				continue
			}
			if err := db.MarkOfflineNodesBefore(ctx, time.Now().Add(-heartbeatOfflineAfter)); err != nil {
				log.Printf("offline sweep failed: %v", err)
				continue
			}
			after, err := buildNodeSnapshotMap(ctx, db)
			if err != nil {
				log.Printf("offline sweep snapshot refresh failed: %v", err)
				continue
			}
			for nodeID, previous := range before {
				current, ok := after[nodeID]
				if !ok || !previous.IsOnline || current.IsOnline {
					continue
				}
				dispatchNodeNotification(notifier, corenotify.EventNodeOffline, current)
			}
		}
	}
}

func autoPullRepo(ctx context.Context, runtime *controllerRuntime) {
	var ticker *time.Ticker
	var tick <-chan time.Time
	var interval time.Duration
	defer func() {
		if ticker != nil {
			ticker.Stop()
		}
	}()

	for ctx.Err() == nil {
		generation := runtime.current.Load()
		// Unrelated changes must not keep postponing the next pull.
		if interval != generation.pullInterval {
			if ticker != nil {
				ticker.Stop()
				tick = nil
			}
			interval = generation.pullInterval
			if interval > 0 {
				ticker = time.NewTicker(interval)
				tick = ticker.C
			}
		}
		select {
		case <-ctx.Done():
			return

		case <-generation.changed:
		case <-tick:
			if generation == runtime.current.Load() {
				previous, next, err := generation.catalog.autoPull(ctx)
				if err != nil {
					log.Printf("repo sync failed: %v", err)
				}
				if next != "" && previous != "" && previous != next {
					log.Printf("auto-pull: repo updated from %s to %s", shortRevision(previous), shortRevision(next))
					handleAutoDeploy(ctx, runtime.current.Load().catalog, previous, next, runtime.taskQueue)
				}
			}
		}
	}
}

func handleAutoDeploy(ctx context.Context, catalog *catalogWorkspace, oldRevision, newRevision string, taskQueue *taskQueueNotifier) {
	release := catalog.beginRead()
	defer release()
	cfg, db, availableNodeIDs := catalog.cfg, catalog.db, catalog.availableNodeIDs

	changedFiles, err := repo.DiffChangedFiles(cfg.RepoDir, oldRevision, newRevision)
	if err != nil {
		log.Printf("auto-deploy: diff changed files failed: %v", err)
		return
	}
	if len(changedFiles) == 0 {
		return
	}
	affectedNames, err := repo.AffectedServicesFromChangedFiles(cfg.RepoDir, changedFiles)
	if err != nil {
		log.Printf("auto-deploy: find affected services failed: %v", err)
		return
	}
	if len(affectedNames) == 0 {
		return
	}
	log.Printf("auto-deploy: detected %d affected services: %s", len(affectedNames), strings.Join(affectedNames, ", "))

	for _, serviceName := range affectedNames {
		service, err := savedService(cfg, availableNodeIDs, serviceName, newRevision)
		if err != nil {
			log.Printf("auto-deploy: lookup service %q failed: %v", serviceName, err)
			continue
		}
		isInfra := service.Meta.IsInfra()
		shouldAutoDeploy := shouldAutoDeployService(cfg, service, isInfra)

		if shouldAutoDeploy {
			dir := mustRelativeServiceDir(cfg.RepoDir, service.Directory)
			desired, err := serviceFingerprint(ctx, cfg, newRevision, dir)
			if err != nil {
				log.Printf("auto-deploy: render %q: %v", serviceName, err)
				continue
			}
			if previous, err := serviceFingerprint(ctx, cfg, oldRevision, dir); err == nil && previous == desired {
				continue
			}
			var targets []string
			for _, node := range service.TargetNodes {
				if _, err := requireCurrentVersion(ctx, db, serviceName, node, desiredVersion{dir, desired}); err != nil {
					targets = append(targets, node)
				}
			}
			if len(targets) == 0 {
				continue
			}
			log.Printf("auto-deploy: triggering deploy for %q", serviceName)
			server := newServiceCommands(catalog, taskQueue)
			if _, err := server.createServiceTasksWithOptions(ctx, serviceName, targets, task.TypeDeploy, nil, serviceTaskCreateOptions{Source: task.SourceAutoDeploy, BaseRevision: newRevision}); err != nil {
				log.Printf("auto-deploy: create deploy task for %q failed: %v", serviceName, err)
			}
		}
	}
}

func shouldAutoDeployService(cfg *config.ControllerConfig, service repo.Service, isInfra bool) bool {
	if !service.Enabled || !service.Meta.AutoDeployEnabled() {
		return false
	}
	if cfg.AutoDeploy == nil {
		return false
	}
	if isInfra {
		return cfg.AutoDeploy.Infra
	}
	return cfg.AutoDeploy.Services
}

func refreshDeclaredServices(ctx context.Context, db *store.DB, cfg *config.ControllerConfig, availableNodeIDs map[string]struct{}) error {
	services, err := repo.DiscoverServices(cfg.RepoDir, availableNodeIDs)
	if err != nil {
		return err
	}
	return db.SyncDeclaredServices(ctx, declaredServiceNodes(services))
}

func declaredServiceNodes(services []repo.Service) map[string][]string {
	declaredServices := make(map[string][]string, len(services))
	for _, service := range services {
		declaredServices[service.Name] = append([]string(nil), service.TargetNodes...)
	}
	return declaredServices
}

func shortRevision(revision string) string {
	if len(revision) <= 8 {
		return revision
	}
	return revision[:8]
}
