package controller

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"sync"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"

	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1/agentv1connect"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1/controllerv1connect"
	appnotify "forgejo.alexma.top/alexma233/composia/internal/app/notify"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
)

func Run(ctx context.Context, configPath string) error {
	cfg, err := config.LoadController(configPath)
	if err != nil {
		return err
	}
	activeRaw, err := os.ReadFile(configPath) //nolint:gosec // The path is the configured controller config.
	if err != nil {
		return fmt.Errorf("read controller config: %w", err)
	}
	reloadRequests := make(chan reloadRequest, 1)
	stopReloadSignals := watchControllerReloadSignals(ctx, reloadRequests)
	defer stopReloadSignals()
	webSessionStore := &webSessionStore{sessions: make(map[string]webSession)}

	for {
		runtimeCtx, cancelRuntime := context.WithCancel(ctx)
		runtimeDone := make(chan error, 1)
		runtimeReady := make(chan error, 1)
		go func() {
			runtimeDone <- runControllerRuntime(runtimeCtx, cfg, configPath, func(reloadCtx context.Context) error {
				return requestControllerReload(reloadCtx, reloadRequests)
			}, func(reloadCtx context.Context, revision string) error {
				return requestControllerReloadRevision(reloadCtx, reloadRequests, revision)
			}, runtimeReady, webSessionStore)
		}()
		if err, done := waitControllerRuntimeReady(ctx, runtimeReady, runtimeDone); err != nil {
			cancelRuntime()
			if !done {
				return errors.Join(err, <-runtimeDone)
			}
			return err
		}

		runtimeActive := true
		for runtimeActive {
			select {
			case <-ctx.Done():
				cancelRuntime()
				if err := <-runtimeDone; err != nil {
					return err
				}
				return nil
			case err := <-runtimeDone:
				cancelRuntime()
				return err
			case request := <-reloadRequests:
				currentRaw, readErr := os.ReadFile(configPath) //nolint:gosec // The path is the configured controller config.
				if readErr != nil {
					err := fmt.Errorf("read controller config: %w", readErr)
					if request.expectedRevision != "" {
						cancelRuntime()
						return errors.Join(err, <-runtimeDone)
					}
					request.respond(err)
					continue
				}
				if request.expectedRevision != "" && configRevision(currentRaw) != request.expectedRevision {
					err := errors.New("controller config changed before reload")
					request.respond(err)
					log.Printf("controller config reload skipped: %v", err)
					continue
				}
				nextCfg, err := loadReloadControllerConfig(configPath, cfg)
				if err != nil {
					if rollbackErr := rollbackQueuedControllerConfig(configPath, request, currentRaw, activeRaw, err); rollbackErr != nil {
						cancelRuntime()
						return errors.Join(rollbackErr, <-runtimeDone)
					}
					continue
				}
				latestRaw, readErr := os.ReadFile(configPath) //nolint:gosec // The path is the configured controller config.
				if readErr != nil {
					err := fmt.Errorf("read controller config before reload: %w", readErr)
					if rollbackErr := rollbackQueuedControllerConfig(configPath, request, currentRaw, activeRaw, err); rollbackErr != nil {
						cancelRuntime()
						return errors.Join(rollbackErr, <-runtimeDone)
					}
					continue
				}
				if configRevision(latestRaw) != configRevision(currentRaw) {
					err := errors.New("controller config changed while reload was being prepared")
					request.respond(err)
					log.Printf("controller config reload skipped: %v", err)
					continue
				}
				currentRaw = latestRaw
				cancelRuntime()
				if err := <-runtimeDone; err != nil {
					request.respond(err)
					return err
				}

				nextCtx, cancelNext := context.WithCancel(ctx)
				nextDone := make(chan error, 1)
				nextReady := make(chan error, 1)
				go func() {
					nextDone <- runControllerRuntime(nextCtx, nextCfg, configPath, func(reloadCtx context.Context) error {
						return requestControllerReload(reloadCtx, reloadRequests)
					}, func(reloadCtx context.Context, revision string) error {
						return requestControllerReloadRevision(reloadCtx, reloadRequests, revision)
					}, nextReady, webSessionStore)
				}()
				if readyErr, done := waitControllerRuntimeReady(ctx, nextReady, nextDone); readyErr != nil {
					cancelNext()
					if !done {
						readyErr = errors.Join(readyErr, <-nextDone)
					}
					restoreErr := restoreControllerConfigIfCurrent(configPath, configRevision(currentRaw), activeRaw)
					if restoreErr != nil {
						request.respond(fmt.Errorf("new controller runtime failed: %w; restore failed: %w", readyErr, restoreErr))
						return fmt.Errorf("new controller runtime failed: %w; restore failed: %w", readyErr, restoreErr)
					}
					log.Printf("controller config reload rejected: %v", readyErr)
					request.respond(readyErr)
					runtimeActive = false
					break
				}
				cfg = nextCfg
				activeRaw = currentRaw
				cancelRuntime = cancelNext
				runtimeDone = nextDone
				runtimeActive = true
				log.Printf("controller config reloaded")
				request.respond(nil)
			}
		}
	}
}

func rollbackQueuedControllerConfig(configPath string, request reloadRequest, candidateRaw, activeRaw []byte, cause error) error {
	if request.expectedRevision == "" {
		request.respond(cause)
		log.Printf("controller config reload rejected: %v", cause)
		return nil
	}
	if err := restoreControllerConfigIfCurrent(configPath, configRevision(candidateRaw), activeRaw); err != nil {
		request.respond(fmt.Errorf("controller config reload rejected: %w; restore failed: %w", cause, err))
		return fmt.Errorf("controller config reload rejected: %w; restore failed: %w", cause, err)
	}
	request.respond(cause)
	log.Printf("controller config reload rejected and previous config restored: %v", cause)
	return nil
}

func waitControllerRuntimeReady(ctx context.Context, ready <-chan error, done <-chan error) (error, bool) {
	select {
	case err := <-ready:
		return err, false
	case err := <-done:
		if err == nil {
			return errors.New("controller runtime stopped before becoming ready"), true
		}
		return err, true
	case <-ctx.Done():
		return ctx.Err(), false
	}
}

func registerAgentHandlers(mux *http.ServeMux, cfg *config.ControllerConfig, db *store.DB, interceptor connect.ServerInterceptor, taskQueue *taskQueueNotifier, taskResults *taskResultNotifier, dockerQueries *dockerQueryBroker, execManager *execTunnelManager, logManager *containerLogTunnelManager, repoMu *sync.Mutex, notifier *appnotify.Notifier) {
	rpcServer := connect.NewServer(interceptor)
	agentv1connect.RegisterAgentReportServiceHandler(rpcServer, &agentReportServer{db: db, cfg: cfg, availableNodeIDs: configuredNodeIDs(cfg), logState: &taskLogAckState{confirmedBy: make(map[string]uint64)}, taskQueue: taskQueue, taskResults: taskResults, dockerQueries: dockerQueries, execManager: execManager, logManager: logManager, repoMu: repoMu, notifier: notifier})
	agentv1connect.RegisterAgentTaskServiceHandler(rpcServer, &agentTaskServer{db: db, taskQueue: taskQueue, dockerQueries: dockerQueries})
	agentv1connect.RegisterBundleServiceHandler(rpcServer, &bundleServer{db: db, cfg: cfg})
	connecthttp.Mount(prefixedRPCMux{mux, rpcutil.AgentAPIBasePath}, rpcServer, connecthttp.WithReadMaxBytes(0))
}

func registerAccessHandlers(mux *http.ServeMux, cfg *config.ControllerConfig, configPath string, db *store.DB, interceptor connect.ServerInterceptor, availableNodeIDs map[string]struct{}, taskQueue *taskQueueNotifier, taskResults *taskResultNotifier, dockerQueries *dockerQueryBroker, execManager *execTunnelManager, logManager *containerLogTunnelManager, repoCommands *repoCommandServer, reload func(context.Context) error, reloadRevision func(context.Context, string) error, notifier *appnotify.Notifier) {
	rpcServer := connect.NewServer(interceptor)
	repoMu := repoCommands.repoLock()
	controllerv1connect.RegisterSystemServiceHandler(rpcServer, &systemServer{db: db, cfg: cfg, availableNodeIDs: availableNodeIDs, reload: reload})
	controllerv1connect.RegisterControllerConfigServiceHandler(rpcServer, &controllerConfigEditor{configPath: configPath, cfg: cfg, reload: reload, reloadRevision: reloadRevision})
	controllerv1connect.RegisterRepoQueryServiceHandler(rpcServer, &repoQueryServer{db: db, cfg: cfg, availableNodeIDs: availableNodeIDs, repoMu: repoMu})
	controllerv1connect.RegisterRepoCommandServiceHandler(rpcServer, repoCommands)

	backupSvc := &backupServer{db: db, cfg: cfg, availableNodeIDs: availableNodeIDs, taskQueue: taskQueue}
	controllerv1connect.RegisterBackupQueryServiceHandler(rpcServer, backupSvc)
	controllerv1connect.RegisterBackupCommandServiceHandler(rpcServer, backupSvc)
	controllerv1connect.RegisterServiceQueryServiceHandler(rpcServer, &serviceQueryServer{db: db, cfg: cfg, availableNodeIDs: availableNodeIDs, taskQueue: taskQueue, taskResults: taskResults, dockerQueries: dockerQueries, repoMu: repoMu})
	controllerv1connect.RegisterServiceCommandServiceHandler(rpcServer, &serviceCommandServer{db: db, cfg: cfg, availableNodeIDs: availableNodeIDs, taskQueue: taskQueue, taskResults: taskResults, repoMu: repoMu})
	controllerv1connect.RegisterServiceInstanceServiceHandler(rpcServer, &serviceInstanceServer{db: db, cfg: cfg, availableNodeIDs: availableNodeIDs, taskQueue: taskQueue, taskResults: taskResults, dockerQueries: dockerQueries})
	controllerv1connect.RegisterNodeQueryServiceHandler(rpcServer, &nodeQueryServer{db: db, cfg: cfg, taskQueue: taskQueue, taskResults: taskResults})
	controllerv1connect.RegisterNodeMaintenanceServiceHandler(rpcServer, &nodeMaintenanceServer{db: db, cfg: cfg, taskQueue: taskQueue, taskResults: taskResults})
	controllerv1connect.RegisterDockerQueryServiceHandler(rpcServer, &dockerQueryServer{db: db, cfg: cfg, dockerQueries: dockerQueries})
	controllerv1connect.RegisterDockerCommandServiceHandler(rpcServer, &dockerCommandServer{db: db, cfg: cfg, taskQueue: taskQueue, taskResults: taskResults, dockerQueries: dockerQueries, execManager: execManager, logManager: logManager})
	controllerv1connect.RegisterTaskServiceHandler(rpcServer, &taskServer{db: db, cfg: cfg, availableNodeIDs: availableNodeIDs, taskQueue: taskQueue, taskResults: taskResults, notifier: notifier})
	connecthttp.Mount(prefixedRPCMux{mux, rpcutil.ControllerAPIBasePath}, rpcServer, connecthttp.WithReadMaxBytes(0))
}

type prefixedRPCMux struct {
	mux      *http.ServeMux
	basePath string
}

func (m prefixedRPCMux) Handle(path string, handler http.Handler) {
	m.mux.Handle(rpcutil.PrefixRPCPath(m.basePath, path), http.StripPrefix(m.basePath, handler))
}
