package controller

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"reflect"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1/agentv1connect"
	appnotify "forgejo.alexma.top/alexma233/composia/internal/app/notify"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
)

// Requests and worker passes keep their snapshot until they finish.
type controllerGeneration struct {
	cfg          *config.ControllerConfig
	raw          []byte
	nodes        map[string]struct{}
	catalog      *catalogWorkspace
	executor     *controllerTaskExecutor
	handler      http.Handler
	credentials  map[controllerCredential]string
	web          *webSessions
	pullInterval time.Duration
	changed      chan struct{}
}

func (runtime *controllerRuntime) install(ctx context.Context, cfg *config.ControllerConfig, raw []byte, queuedEdit bool) error {
	generation, err := runtime.prepare(cfg, raw)
	if err != nil {
		return err
	}
	runtime.workspace.worktree.Lock()
	defer runtime.workspace.worktree.Unlock()
	if err := repo.ValidateWorkingTree(cfg.RepoDir); err != nil {
		return err
	}
	services, err := repo.DiscoverServices(cfg.RepoDir, generation.nodes)
	if err != nil {
		return err
	}
	// An editor must not replace its queued revision between the final check and publication.
	if queuedEdit {
		unlock, err := lockControllerConfig(runtime.configPath)
		if err != nil {
			return err
		}
		defer unlock()
	}
	latest, err := os.ReadFile(runtime.configPath) //nolint:gosec // The path is the configured controller config.
	if err != nil {
		return fmt.Errorf("read controller config before reload: %w", err)
	}
	if !bytes.Equal(latest, raw) {
		return errControllerConfigChanged
	}
	ids := make([]string, 0, len(cfg.Nodes))
	for _, node := range cfg.Nodes {
		ids = append(ids, node.ID)
	}
	// Commit both indexes only after all other fallible setup has completed.
	if err := runtime.db.SyncControllerConfig(ctx, ids, declaredServiceNodes(services)); err != nil {
		return err
	}
	// A fetch from the previous remote must never publish a commit accepted by its replacement.
	if old := runtime.current.Load(); old != nil {
		if reflect.DeepEqual(old.cfg.Git, cfg.Git) {
			generation.catalog.cancelGit()
			generation.catalog.gitCtx, generation.catalog.cancelGit = old.catalog.gitCtx, old.catalog.cancelGit
		} else {
			old.catalog.cancelGit()
		}
	}
	runtime.workspace.nodes = generation.nodes
	runtime.publish(generation)
	log.Printf("composia controller parsed %d declared services", len(services))
	return nil
}

func (runtime *controllerRuntime) prepare(cfg *config.ControllerConfig, raw []byte) (*controllerGeneration, error) {
	var interval time.Duration
	if cfg.Git != nil && strings.TrimSpace(cfg.Git.RemoteURL) != "" {
		var err error
		interval, err = time.ParseDuration(strings.TrimSpace(cfg.Git.PullInterval))
		if err != nil || interval <= 0 {
			return nil, fmt.Errorf("controller.git.pull_interval must be a positive duration, got %q", cfg.Git.PullInterval)
		}
	}
	notifier, err := appnotify.New(cfg.Notifications)
	if err != nil {
		return nil, fmt.Errorf("initialize notifications: %w", err)
	}
	catalog := newCatalogWorkspace(runtime.db, cfg)
	catalog.workspaceState = &runtime.workspace
	nodes := catalog.availableNodeIDs
	executor := &controllerTaskExecutor{
		db: runtime.db, cfg: cfg, availableNodeIDs: nodes, taskQueue: runtime.taskQueue,
		notifier: notifier, dnsProviders: defaultDNSProviderFactory{}, catalog: catalog, networkMu: &runtime.networkMu,
	}
	report := &agentReportServer{
		db: runtime.db, cfg: cfg, availableNodeIDs: nodes,
		taskQueue: runtime.taskQueue,
		notifier:  notifier,
	}
	mux := http.NewServeMux()
	generation := &controllerGeneration{
		cfg: cfg, raw: raw, nodes: nodes, catalog: catalog, executor: executor,
		handler: mux, web: prepareWebSessions(cfg, runtime.webStore),
		credentials: make(map[controllerCredential]string), pullInterval: interval, changed: make(chan struct{}),
	}
	accessTokens := cfg.EnabledAccessTokenMap()
	for token, node := range cfg.NodeTokenMap() {
		generation.credentials[controllerCredential{agentCredential, sha256.Sum256([]byte(token))}] = node
	}
	for token, name := range accessTokens {
		generation.credentials[controllerCredential{accessCredential, sha256.Sum256([]byte(token))}] = name
	}
	for digest, name := range generation.web.keys {
		generation.credentials[controllerCredential{webCredential, digest}] = name
	}

	registerAgentHandlers(mux, report, runtime.links, runtime.auth(generation, agentCredential))
	accessMux := http.NewServeMux()
	registerAccessHandlers(accessMux, runtime, catalog, runtime.auth(generation, accessCredential))
	mux.Handle(rpcutil.ControllerAPIBasePath+"/", generation.web.authenticateRPC(accessMux))
	mux.HandleFunc(webSessionPath, generation.web.serveHTTP)
	registerMetricsHandler(mux, runtime.db, accessTokens, runtime.startedAt)
	registerAlertmanagerHandler(mux, cfg.Notifications, notifier)
	mux.HandleFunc(rpcutil.ControllerExecWSPath, runtime.execManager.handleWebsocket)
	registerWebUI(mux)
	return generation, nil
}

const (
	agentCredential  = "agent"
	accessCredential = "access"
	webCredential    = "web"
)

// Names are not unique; web sessions and bearer access can also be revoked independently.
type controllerCredential struct {
	kind   string
	digest [32]byte
}

type controllerCallKey struct{}

type controllerCall struct {
	credential controllerCredential
	subject    string
	cancel     context.CancelFunc
	response   *http.ResponseController
	longLived  bool
}

func (runtime *controllerRuntime) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	runtime.mu.Lock()
	if runtime.stopping {
		runtime.mu.Unlock()
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	runtime.requests.Add(1)
	generation := runtime.current.Load()
	runtime.mu.Unlock()
	defer runtime.requests.Done()

	ctx, cancel := context.WithCancel(r.Context())
	call := &controllerCall{cancel: cancel, response: http.NewResponseController(w)}
	defer func() {
		runtime.mu.Lock()
		delete(runtime.calls, call)
		runtime.mu.Unlock()
		cancel()
	}()
	generation.handler.ServeHTTP(w, r.WithContext(context.WithValue(ctx, controllerCallKey{}, call)))
}

func (runtime *controllerRuntime) auth(generation *controllerGeneration, kind string) connect.ServerInterceptor {
	return rpcutil.NewServerAuthInterceptor(func(ctx context.Context, authorization string) (string, error) {
		var credential controllerCredential
		if key, ok := ctx.Value(webSessionDigestKey{}).([32]byte); ok && kind == accessCredential {
			credential = controllerCredential{webCredential, key}
		} else {
			token, err := rpcutil.BearerToken(authorization)
			if err != nil {
				return "", err
			}
			credential = controllerCredential{kind, sha256.Sum256([]byte(token))}
		}
		subject := generation.credentials[credential]
		// Admission and revocation share the lock even for requests accepted before publication.
		runtime.mu.Lock()
		defer runtime.mu.Unlock()
		if runtime.stopping || subject == "" || runtime.current.Load().credentials[credential] != subject {
			return "", errors.New("invalid " + kind + " token")
		}
		call, ok := ctx.Value(controllerCallKey{}).(*controllerCall)
		if !ok {
			return "", errors.New("missing controller call")
		}
		call.credential, call.subject = credential, subject
		info, _ := connect.CallInfoForServerContext(ctx)
		call.longLived = info.Spec.StreamType != connect.StreamTypeUnary ||
			info.Spec.Procedure == agentv1connect.AgentExecutionServicePullNextExecutionProcedure ||
			info.Spec.Procedure == agentv1connect.NodeLinkServicePollLinkProcedure
		runtime.calls[call] = struct{}{}
		return subject, nil
	})
}

func (call *controllerCall) revoke() {
	call.cancel()
	// Connect can be blocked inside a transport read or send, not waiting on ctx.Done().
	now := time.Now()
	_ = call.response.SetReadDeadline(now)
	_ = call.response.SetWriteDeadline(now)
}

func (runtime *controllerRuntime) publish(next *controllerGeneration) {
	runtime.mu.Lock()
	defer runtime.mu.Unlock()
	previous := runtime.current.Load()
	for call := range runtime.calls {
		if next.credentials[call.credential] != call.subject {
			call.revoke()
		}
	}
	if previous != nil {
		for key, node := range previous.credentials {
			if key.kind == agentCredential && next.credentials[key] != node {
				runtime.links.revoke(node)
			}
		}
		runtime.execManager.revokeSessions(next.credentials)
	}
	next.web.activate()
	runtime.current.Store(next)
	if previous != nil {
		close(previous.changed)
	}
}

func (runtime *controllerRuntime) stop() {
	runtime.mu.Lock()
	defer runtime.mu.Unlock()
	runtime.stopping = true
	// Ordinary requests can finish within the HTTP shutdown grace period.
	for call := range runtime.calls {
		if call.longLived {
			call.revoke()
		}
	}
	runtime.execManager.revokeSessions(nil)
}
