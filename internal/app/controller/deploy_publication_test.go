package controller

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
	"github.com/libdns/libdns"
)

func TestPublicationWaitsForActiveMigration(t *testing.T) {
	t.Parallel()
	ctx, db := t.Context(), openControllerTestDB(t)
	defer func() { _ = db.Close() }()
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatal(err)
	}
	migration, err := seedAttempt(ctx, db, task.Attempt{Type: task.TypeMigrate, Source: task.SourceCLI, Status: task.StatusRunning})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.DelegateStep(ctx, task.Attempt{Type: task.TypeMigrate, NodeID: "main", ParentTaskID: migration.TaskID, ParentStep: task.StepInit}); err != nil {
		t.Fatal(err)
	}
	if _, err := seedAttempt(ctx, db, task.Attempt{TaskID: "stop", Type: task.TypeStop, Source: task.SourceCLI, Status: task.StatusRunning, Phase: task.PhasePublishing}); err != nil {
		t.Fatal(err)
	}
	executor := &controllerTaskExecutor{db: db, cfg: &config.ControllerConfig{RepoDir: t.TempDir()}}
	if err := executor.advance(ctx); err != nil {
		t.Fatal(err)
	}
	if id, attempts, err := db.NextPublication(ctx, time.Now()); err != nil || id != "stop" || attempts != 0 {
		t.Fatalf("publication overtook a migration: %s %d %v", id, attempts, err)
	}
}

func TestPublicationRetryDoesNotReplayNetworkWrites(t *testing.T) {
	for _, tc := range []struct {
		name    string
		trigger string
		want    task.Status
	}{
		{"checkpoint lost", `BEFORE UPDATE ON task_steps WHEN NEW.status='succeeded'`, task.StatusFailed},
		{"completion rolled back", `BEFORE INSERT ON task_outbox`, task.StatusSucceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx, db := t.Context(), openControllerTestDB(t)
			defer func() { _ = db.Close() }()
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			cfg := &config.ControllerConfig{RepoDir: t.TempDir(), Nodes: []config.NodeConfig{{ID: "main", PublicIPv4: "203.0.113.10"}}}
			createGitRepoWithContent(t, cfg.RepoDir, map[string]string{
				"demo/composia-meta.yaml": "name: demo\nnodes: [main]\nnetwork:\n  dns:\n    provider: cloudflare\n    hostname: demo.example.com\n    record_type: A\n",
			})
			must(syncDeclaredServicesForTests(ctx, db, "demo"))
			_, err := seedAttempt(ctx, db, task.Attempt{
				TaskID: "publish", Type: task.TypeDeploy, ServiceName: "demo", NodeID: "main", Source: task.SourceCLI,
				RepoRevision: currentRevision(t, cfg.RepoDir), Plan: task.Plan{ServiceDir: "demo"},
				Status: task.StatusRunning, Phase: task.PhasePublishing,
			})
			must(err)
			dns := &fakeDNSClient{zones: []libdns.Zone{{Name: "example.com."}}}
			executor := &controllerTaskExecutor{db: db, cfg: cfg, dnsProviders: fakeDNSProviderFactory{client: dns}}
			_, err = db.SQL().ExecContext(ctx, `CREATE TRIGGER fail_write `+tc.trigger+` BEGIN SELECT RAISE(ABORT,'write failed'); END`)
			must(err)
			before := time.Now().UTC()
			if err := executor.advance(ctx); err == nil || !strings.Contains(err.Error(), "write failed") {
				t.Fatalf("expected write failure: %v", err)
			}
			writes := len(dns.operations)
			if writes == 0 {
				t.Fatal("DNS was not updated")
			}
			if _, _, err := db.NextPublication(ctx, before.Add(time.Second)); !errors.Is(err, store.ErrNoPendingTask) {
				t.Fatalf("missing backoff: %v", err)
			}
			if id, attempts, err := db.NextPublication(ctx, time.Now().Add(time.Minute)); err != nil || id != "publish" || attempts != 1 {
				t.Fatalf("lost publication: %s %d %v", id, attempts, err)
			}
			if event, err := db.NextTaskOutboxEvent(ctx, time.Now()); !errors.Is(err, store.ErrNoOutboxEvent) {
				t.Fatalf("premature completion: %+v %v", event, err)
			}
			_, err = db.SQL().ExecContext(ctx, `DROP TRIGGER fail_write; UPDATE operation_actions SET next_attempt_at=created_at WHERE kind='publish'`)
			must(err)
			must(db.RecoverControllerAttempts(ctx, time.Now()))
			must(executor.advance(ctx))
			detail, err := db.GetTask(ctx, "publish")
			must(err)
			if detail.Record.Status != tc.want || len(dns.operations) != writes || !hasTaskStepStatus(detail.Steps, task.StepDNSUpdate, tc.want) {
				t.Fatalf("retried side effect or lost outcome: %+v %v", detail, dns.operations)
			}
			if tc.want == task.StatusFailed && !strings.Contains(detail.Record.ErrorSummary, "uncertain") {
				t.Fatal(detail.Record.ErrorSummary)
			}
			if _, _, err := db.NextPublication(ctx, time.Now().Add(time.Minute)); !errors.Is(err, store.ErrNoPendingTask) {
				t.Fatalf("publication action survived completion: %v", err)
			}
			if event, err := db.NextTaskOutboxEvent(ctx, time.Now()); err != nil || event.EventType != "task_completed" || event.TaskID != "publish" {
				t.Fatalf("missing completion: %+v %v", event, err)
			}
		})
	}
}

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
	commands := &serviceCommands{db: db, cfg: cfg, availableNodeIDs: nodes}
	deploy, err := commands.createServiceTaskWithOptions(ctx, "demo", nil, kind, nil, serviceTaskCreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !deploy.PublishesService() {
		t.Fatal("missing controller publication")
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
	if err := db.CompleteTaskExecution(ctx, deploy.TaskID, offer.ExecutionID, task.StatusSucceeded, now, ""); err != nil {
		t.Fatal(err)
	}
	executor := &controllerTaskExecutor{db: db, cfg: cfg, availableNodeIDs: nodes}
	if err := executor.advance(ctx); err != nil {
		t.Fatal(err)
	}
	if err := db.CompleteTaskExecution(ctx, deploy.TaskID, offer.ExecutionID, task.StatusSucceeded, now, ""); err != nil {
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
