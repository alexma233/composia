package controller

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
)

func TestServiceTaskFailsWhenTunnelPublicationFails(t *testing.T) {
	t.Parallel()
	for _, kind := range []task.Type{task.TypeDeploy, task.TypeUpdate, task.TypeStop} {
		t.Run(string(kind), func(t *testing.T) {
			t.Parallel()
			testServicePublicationFailure(t, kind)
		})
	}
}

func testServicePublicationFailure(t *testing.T, kind task.Type) {
	t.Helper()
	ctx := context.Background()
	db := openControllerTestDB(t)
	defer func() { _ = db.Close() }()
	cfg := &config.ControllerConfig{RepoDir: t.TempDir(), LogDir: t.TempDir(), Nodes: []config.NodeConfig{{ID: "main"}}}
	createGitRepoWithContent(t, cfg.RepoDir, map[string]string{
		"demo/composia-meta.yaml": "name: demo\nnodes: [main]\nnetwork:\n  cloudflare_tunnel:\n    hostname: demo.example.com\n    service: http://demo:8080\n",
	})
	if err := os.MkdirAll(filepath.Join(cfg.LogDir, "tasks"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatal(err)
	}
	if err := syncDeclaredServicesForTests(ctx, db, "demo"); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if err := db.RecordHeartbeat(ctx, store.NodeHeartbeat{NodeID: "main", HeartbeatAt: now}); err != nil {
		t.Fatal(err)
	}
	seedAppliedService(t, db, cfg.RepoDir, "demo")
	nodes := configuredNodeIDs(cfg)
	deploy, err := createServiceTaskWithOptions(ctx, db, cfg, nodes, "demo", nil, kind, nil, serviceTaskCreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	params, err := taskParams(deploy.ParamsJSON)
	if err != nil || !params.PublishService {
		t.Fatalf("expected deploy publication params, got %+v, %v", params, err)
	}
	offer, err := db.ClaimNextPendingTaskForNode(ctx, "main", now, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AcknowledgeTaskExecution(ctx, deploy.TaskID, offer.ExecutionID, now, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if kind != task.TypeStop {
		if err := db.BeginServiceInstall(ctx, offer.TaskID, offer.ExecutionID, "main"); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.CompleteServiceExecution(ctx, deploy.TaskID, offer.ExecutionID, task.StatusSucceeded, now, ""); err != nil {
		t.Fatal(err)
	}
	event, err := db.NextTaskOutboxEvent(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	server := &agentReportServer{db: db, executor: &controllerTaskExecutor{db: db, cfg: cfg, availableNodeIDs: nodes}}
	if err := server.processTaskOutboxEvent(ctx, event); err != nil {
		t.Fatal(err)
	}
	if err := db.CompleteServiceExecution(ctx, deploy.TaskID, offer.ExecutionID, task.StatusSucceeded, now, ""); err != nil {
		t.Fatalf("replay successful agent completion after publication failed: %v", err)
	}
	detail, err := db.GetTask(ctx, deploy.TaskID)
	if err != nil || detail.Record.Status != task.StatusFailed || !strings.Contains(detail.Record.ErrorSummary, "cloudflare_tunnel is not configured") {
		t.Fatalf("expected a failed deploy with tunnel error, got %+v, %v", detail.Record, err)
	}
	if len(detail.Steps) != 1 || detail.Steps[0].StepName != task.StepCloudflareTunnelSync || detail.Steps[0].Status != task.StatusFailed {
		t.Fatalf("expected only the failed tunnel step, got %+v", detail.Steps)
	}
	instance, err := db.GetServiceInstanceSnapshot(ctx, "demo", "main")
	if err != nil || instance.AppliedRevision != deploy.RepoRevision || instance.AppliedFingerprint == "" {
		t.Fatal("publication failure lost trusted application")
	}
	snapshot, err := db.GetServiceSnapshot(ctx, "demo")
	runtimeStatus := store.ServiceRuntimeRunning
	if kind == task.TypeStop {
		runtimeStatus = store.ServiceRuntimeStopped
	}
	if err != nil || snapshot.RuntimeStatus != runtimeStatus {
		t.Fatalf("publication failure must preserve actual runtime status %s, got %+v, %v", runtimeStatus, snapshot, err)
	}
}
