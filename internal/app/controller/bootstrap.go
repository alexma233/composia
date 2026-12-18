package controller

import (
	"context"
	"fmt"
	"net/http"
	"os"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"

	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1/agentv1connect"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1/controllerv1connect"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
)

func Run(ctx context.Context, configPath string) error {
	raw, err := os.ReadFile(configPath) //nolint:gosec // The path is the configured controller config.
	if err != nil {
		return fmt.Errorf("read controller config: %w", err)
	}
	cfg, err := config.ParseController(configPath, raw)
	if err != nil {
		return err
	}
	return runControllerRuntime(ctx, configPath, cfg, raw)
}

func registerAgentHandlers(mux *http.ServeMux, reportServer *agentReportServer, links *nodeLinks, interceptor connect.ServerInterceptor) {
	rpcServer := connect.NewServer(interceptor)
	agentv1connect.RegisterAgentReportServiceHandler(rpcServer, reportServer)
	agentv1connect.RegisterAgentExecutionServiceHandler(rpcServer, &agentTaskServer{db: reportServer.db})
	agentv1connect.RegisterNodeLinkServiceHandler(rpcServer, &nodeLinkServer{nodeLinks: links, reports: reportServer})
	agentv1connect.RegisterBundleServiceHandler(rpcServer, &bundleServer{db: reportServer.db, cfg: reportServer.cfg})
	connecthttp.Mount(prefixedRPCMux{mux, rpcutil.AgentAPIBasePath}, rpcServer, connecthttp.WithReadMaxBytes(0))
}

func registerAccessHandlers(mux *http.ServeMux, runtime *controllerRuntime, catalog *catalogWorkspace, interceptor connect.ServerInterceptor) {
	db, cfg, availableNodeIDs := runtime.db, catalog.cfg, catalog.availableNodeIDs
	taskQueue, links := runtime.taskQueue, runtime.links
	reload := func(ctx context.Context) error { return requestControllerReload(ctx, runtime.reloadRequests) }
	reloadRevision := func(ctx context.Context, revision string) error {
		return requestControllerReloadRevision(ctx, runtime.reloadRequests, revision)
	}
	rpcServer := connect.NewServer(interceptor)
	repoAPI := &repoServer{catalog: catalog}
	controllerv1connect.RegisterSystemServiceHandler(rpcServer, &systemServer{db: db, cfg: cfg, availableNodeIDs: availableNodeIDs, reload: reload})
	controllerv1connect.RegisterControllerConfigServiceHandler(rpcServer, &controllerConfigEditor{configPath: runtime.configPath, cfg: cfg, reload: reload, reloadRevision: reloadRevision})
	controllerv1connect.RegisterRepoQueryServiceHandler(rpcServer, repoAPI)
	controllerv1connect.RegisterRepoCommandServiceHandler(rpcServer, repoAPI)

	backupSvc := &backupServer{db: db, cfg: cfg, availableNodeIDs: availableNodeIDs, taskQueue: taskQueue}
	controllerv1connect.RegisterBackupQueryServiceHandler(rpcServer, backupSvc)
	controllerv1connect.RegisterBackupCommandServiceHandler(rpcServer, backupSvc)
	operations := &taskServer{db: db, cfg: cfg, availableNodeIDs: availableNodeIDs, taskQueue: taskQueue, catalog: catalog}
	controllerv1connect.RegisterServiceQueryServiceHandler(rpcServer, &serviceQueryServer{db: db, cfg: cfg, availableNodeIDs: availableNodeIDs, links: links, catalog: catalog, operations: operations, backups: backupSvc})
	controllerv1connect.RegisterServiceCommandServiceHandler(rpcServer, newServiceCommandServer(catalog, taskQueue))
	controllerv1connect.RegisterServiceInstanceServiceHandler(rpcServer, &serviceInstanceServer{db: db, cfg: cfg, availableNodeIDs: availableNodeIDs, links: links})
	controllerv1connect.RegisterNodeQueryServiceHandler(rpcServer, &nodeQueryServer{db: db, cfg: cfg})
	controllerv1connect.RegisterNodeMaintenanceServiceHandler(rpcServer, &nodeMaintenanceServer{db: db, cfg: cfg, taskQueue: taskQueue})
	controllerv1connect.RegisterDockerQueryServiceHandler(rpcServer, &dockerQueryServer{db: db, cfg: cfg, links: links})
	controllerv1connect.RegisterDockerCommandServiceHandler(rpcServer, &dockerCommandServer{db: db, cfg: cfg, taskQueue: taskQueue, links: links, execManager: runtime.execManager, admission: &runtime.admission})
	controllerv1connect.RegisterOperationServiceHandler(rpcServer, operations)
	connecthttp.Mount(prefixedRPCMux{mux, rpcutil.ControllerAPIBasePath}, rpcServer, connecthttp.WithReadMaxBytes(0))
}

type prefixedRPCMux struct {
	mux      *http.ServeMux
	basePath string
}

func (m prefixedRPCMux) Handle(path string, handler http.Handler) {
	m.mux.Handle(rpcutil.PrefixRPCPath(m.basePath, path), http.StripPrefix(m.basePath, handler))
}
