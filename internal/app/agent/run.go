package agent

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	agentv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1/agentv1connect"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
	"forgejo.alexma.top/alexma233/composia/internal/version"
)

const (
	heartbeatInterval    = 15 * time.Second
	heartbeatTimeout     = 10 * time.Second
	taskReportTimeout    = 10 * time.Second
	taskExecutionTimeout = 6 * time.Hour
	taskRetryDelay       = 1 * time.Second
	composeRecreateAuto  = "auto"
	composeRecreateNo    = "no_recreate"
	composeRecreateForce = "force_recreate"
)

func Run(ctx context.Context, configPath string) error {
	cfg, err := config.LoadAgent(configPath)
	if err != nil {
		return err
	}
	reloadRequests := make(chan agentReloadRequest)
	stopReloadSignals := watchAgentReloadSignals(ctx, reloadRequests)
	defer stopReloadSignals()

	for {
		runtimeCtx, cancelRuntime := context.WithCancel(ctx)
		runtimeDone := make(chan error, 1)
		go func() {
			runtimeDone <- runAgentRuntime(ctx, runtimeCtx, cfg)
		}()

		reloadAccepted := false
		for !reloadAccepted {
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
				nextCfg, err := loadReloadAgentConfig(configPath, cfg)
				request.respond(err)
				if err != nil {
					log.Printf("agent config reload rejected: %v", err)
					continue
				}
				cancelRuntime()
				if err := <-runtimeDone; err != nil {
					return err
				}
				cfg = nextCfg
				reloadAccepted = true
				log.Printf("agent config reloaded")
			}
		}
	}
}

type agentReloadRequest struct {
	reply chan error
}

func (request agentReloadRequest) respond(err error) {
	if request.reply == nil {
		return
	}
	request.reply <- err
}

func requestAgentReload(ctx context.Context, requests chan<- agentReloadRequest) error {
	reply := make(chan error, 1)
	request := agentReloadRequest{reply: reply}
	select {
	case requests <- request:
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case err := <-reply:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func loadReloadAgentConfig(configPath string, current *config.AgentConfig) (*config.AgentConfig, error) {
	next, err := config.LoadAgent(configPath)
	if err != nil {
		return nil, err
	}
	if err := validateAgentReload(current, next); err != nil {
		return nil, err
	}
	if err := ensureAgentDirs(next); err != nil {
		return nil, err
	}
	return next, nil
}

func validateAgentReload(current, next *config.AgentConfig) error {
	if current == nil || next == nil {
		return errors.New("agent config is missing")
	}
	immutable := []struct {
		name  string
		left  string
		right string
		path  bool
	}{
		{name: "agent.node_id", left: current.NodeID, right: next.NodeID},
		{name: "agent.repo_dir", left: current.RepoDir, right: next.RepoDir, path: true},
		{name: "agent.state_dir", left: current.StateDir, right: next.StateDir, path: true},
	}
	for _, field := range immutable {
		left := field.left
		right := field.right
		if field.path {
			left = filepath.Clean(left)
			right = filepath.Clean(right)
		}
		if left != right {
			return fmt.Errorf("%s changed and requires process restart", field.name)
		}
	}
	return nil
}

func runAgentRuntime(processCtx, runtimeCtx context.Context, cfg *config.AgentConfig) error {
	if err := ensureAgentDirs(cfg); err != nil {
		return err
	}
	if strings.HasPrefix(strings.ToLower(cfg.ControllerAddr), "http://") {
		log.Printf("warning: agent.controller_addr uses plain HTTP (%s); only use this behind a trusted reverse proxy or on a trusted local network", cfg.ControllerAddr)
	}

	client, err := newControllerRPCClient(cfg)
	if err != nil {
		return err
	}
	reportClient := agentv1connect.NewAgentReportServiceClient(client)
	taskClient := agentv1connect.NewAgentExecutionServiceClient(client)
	bundleClient := agentv1connect.NewBundleServiceClient(client)

	log.Printf("composia agent loops started: node_id=%s controller=%s", cfg.NodeID, cfg.ControllerAddr)
	control := &nodeControl{
		ready:   make(chan struct{}),
		offers:  make(chan *agentv1.ExecutionOffer),
		reports: make(chan *agentv1.OpenLinkRequest),
	}
	startPeriodicTask(runtimeCtx, 5*time.Minute, "initial docker stats report", "docker stats report", func() error {
		stats, err := collectDockerStats(runtimeCtx)
		if err != nil {
			return err
		}
		return control.report(runtimeCtx, &agentv1.OpenLinkRequest{Frame: &agentv1.OpenLinkRequest_DockerStats{DockerStats: stats}})
	})

	taskLoopDone := make(chan struct{})
	go func() {
		defer close(taskLoopDone)
		for {
			if runtimeCtx.Err() != nil {
				return
			}
			if err := control.waitAndRunTask(runtimeCtx, processCtx, taskClient, bundleClient, reportClient, cfg); err != nil {
				if runtimeCtx.Err() != nil {
					return
				}
				log.Printf("task loop failed: %v", err)
				if !sleepWithContext(runtimeCtx, taskRetryDelay) {
					return
				}
			}
		}
	}()

	control.runNodeLink(runtimeCtx, agentv1connect.NewNodeLinkServiceClient(client), cfg)
	<-taskLoopDone
	return nil
}

func newControllerRPCClient(cfg *config.AgentConfig) (*connect.Client, error) {
	customHeaders, err := rpcutil.NewStaticHeadersInterceptor(agentControllerHeaders(cfg.ControllerHeaders))
	if err != nil {
		return nil, err
	}
	options := []connecthttp.Option{connecthttp.WithReadMaxBytes(0)}
	if cfg.ControllerGRPC {
		options = append(options, connecthttp.WithGRPC())
	}
	return connect.NewClient(connecthttp.NewTransport(controllerHTTPClient(cfg.ControllerAddr), rpcutil.JoinBaseURL(cfg.ControllerAddr, rpcutil.AgentAPIBasePath), options...), rpcutil.NewStaticBearerAuthInterceptor(cfg.Token), customHeaders), nil
}

func agentControllerHeaders(headers []config.AgentControllerHeaderConfig) map[string]string {
	result := make(map[string]string, len(headers))
	for _, header := range headers {
		result[header.Name] = header.Value
	}
	return result
}

func ensureAgentDirs(cfg *config.AgentConfig) error {
	if err := os.MkdirAll(cfg.StateDir, 0o750); err != nil {
		return fmt.Errorf("create agent state_dir %q: %w", cfg.StateDir, err)
	}
	if err := os.MkdirAll(dataProtectStageRoot(cfg.StateDir), 0o750); err != nil {
		return fmt.Errorf("create agent data-protect dir %q: %w", dataProtectStageRoot(cfg.StateDir), err)
	}
	if err := os.MkdirAll(cfg.RepoDir, 0o750); err != nil {
		return fmt.Errorf("create agent repo_dir %q: %w", cfg.RepoDir, err)
	}
	if err := os.MkdirAll(cfg.CaddyGeneratedDir(), 0o750); err != nil {
		return fmt.Errorf("create agent caddy.generated_dir %q: %w", cfg.CaddyGeneratedDir(), err)
	}
	return nil
}

func (control *nodeControl) sendHeartbeat(ctx context.Context, cfg *config.AgentConfig) error {
	summary, err := collectRuntimeSummary(cfg.StateDir)
	if err != nil {
		return err
	}
	return control.report(ctx, &agentv1.OpenLinkRequest{Frame: &agentv1.OpenLinkRequest_Heartbeat{
		Heartbeat: &agentv1.NodeHeartbeat{AgentVersion: version.Value, Runtime: summary},
	}})
}

func startPeriodicTask(ctx context.Context, interval time.Duration, initialLabel, repeatLabel string, run func() error) {
	go func() {
		if err := run(); err != nil {
			log.Printf("%s failed: %v", initialLabel, err)
		}

		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := run(); err != nil {
					log.Printf("%s failed: %v", repeatLabel, err)
				}
			}
		}
	}()
}

func (control *nodeControl) waitAndRunTask(runtimeCtx, taskCtx context.Context, taskClient agentv1connect.AgentExecutionServiceClient, bundleClient agentv1connect.BundleServiceClient, reportClient agentv1connect.AgentReportServiceClient, cfg *config.AgentConfig) error {
	if err := recoverTaskExecution(runtimeCtx, cfg, taskClient, reportClient); err != nil {
		return err
	}
	select {
	case control.ready <- struct{}{}:
	case <-runtimeCtx.Done():
		return runtimeCtx.Err()
	}
	var pulledTask *agentv1.ExecutionOffer
	select {
	case pulledTask = <-control.offers:
	case <-runtimeCtx.Done():
		return runtimeCtx.Err()
	}
	if pulledTask.GetExecutionId() == "" || pulledTask.GetAttemptId() == "" || pulledTask.GetOperationId() == "" || pulledTask.GetRound() == 0 || pulledTask.GetNodeId() != cfg.NodeID {
		return errors.New("controller returned an invalid execution offer")
	}
	statePath := taskExecutionStatePath(cfg.StateDir)
	state := persistedTaskExecution{TaskID: pulledTask.GetAttemptId(), ExecutionID: pulledTask.GetExecutionId()}
	if err := persistTaskExecution(statePath, state); err != nil {
		return err
	}
	if err := acknowledgeTaskExecution(runtimeCtx, taskClient, state.TaskID, state.ExecutionID); err != nil {
		if isRejectedTaskExecution(err) {
			if removeErr := removeTaskExecutionState(statePath); removeErr != nil {
				return fmt.Errorf("discard rejected task execution: %w", removeErr)
			}
		}
		return err
	}
	state.Acknowledged = true
	if err := persistTaskExecution(statePath, state); err != nil {
		return err
	}
	runtime := &taskExecutionRuntime{path: statePath, state: state}
	executionCtx, cancelExecution := context.WithCancel(withTaskExecution(taskCtx, runtime))
	defer cancelExecution()
	go renewTaskLease(executionCtx, taskClient, state.TaskID, state.ExecutionID)
	startedAt := time.Now()
	log.Printf("agent accepted task: task_id=%s type=%s service=%s node=%s repo_revision=%s", pulledTask.GetAttemptId(), pulledTask.GetType(), pulledTask.GetServiceName(), pulledTask.GetNodeId(), pulledTask.GetRepoRevision())
	err := executePulledTaskWithTimeout(executionCtx, bundleClient, reportClient, cfg, pulledTask, taskExecutionTimeout)
	duration := time.Since(startedAt).Round(time.Millisecond)
	if err != nil {
		log.Printf("agent task failed: task_id=%s type=%s service=%s node=%s duration=%s error=%v", pulledTask.GetAttemptId(), pulledTask.GetType(), pulledTask.GetServiceName(), pulledTask.GetNodeId(), duration, err)
		return err
	}
	log.Printf("agent task finished: task_id=%s type=%s service=%s node=%s duration=%s", pulledTask.GetAttemptId(), pulledTask.GetType(), pulledTask.GetServiceName(), pulledTask.GetNodeId(), duration)
	return nil
}

func sleepWithContext(ctx context.Context, duration time.Duration) bool {
	timer := time.NewTimer(duration)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func controllerHTTPClient(controllerAddr string) *http.Client {
	if strings.HasPrefix(strings.ToLower(controllerAddr), "http://") {
		// The controller serves cleartext HTTP/2, so plain addresses need h2c with prior
		// knowledge. Leaving HTTP/1 out of Protocols is what selects prior knowledge.
		protocols := new(http.Protocols)
		protocols.SetUnencryptedHTTP2(true)
		return &http.Client{Transport: &http.Transport{Protocols: protocols}}
	}
	return &http.Client{}
}
