package controller

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect/v2"

	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/internal/core/backup"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
)

func TestServiceActionConformance(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		state   string
		allowed []task.Type
	}{
		{"current", []task.Type{task.TypeUpdate, task.TypeRestart, task.TypeBackup, task.TypeImageCheck}},
		{"pending", []task.Type{task.TypeRestart, task.TypeBackup, task.TypeImageCheck}},
		{"missing rustic", []task.Type{task.TypeUpdate, task.TypeRestart, task.TypeImageCheck}},
		{"guarded", []task.Type{task.TypeBackup, task.TypeImageCheck}},
		{backup.PhaseSwitched, []task.Type{task.TypeRestart, task.TypeBackup, task.TypeImageCheck}},
		{backup.PhaseCutover, []task.Type{task.TypeImageCheck}},
		{"busy", nil},
		{"disabled", nil},
		{"offline", nil},
		{"unknown", nil},
	} {
		t.Run(tc.state, func(t *testing.T) {
			ctx := t.Context()
			rpc, _ := newUpdateFixture(t)
			db, cfg := rpc.db, rpc.cfg
			exec := func(sql string) {
				t.Helper()
				if _, err := db.SQL().ExecContext(ctx, sql); err != nil {
					t.Fatal(err)
				}
			}
			switch tc.state {
			case "disabled":
				cfg.Nodes[1].Enabled = boolPtr(false)
			case "offline":
				exec("UPDATE nodes SET is_online=0 WHERE node_id='edge'")
			case "unknown":
				exec("UPDATE service_instances SET application_unknown=1 WHERE service_name='app' AND node_id='edge'")
			case "pending":
				if err := os.WriteFile(filepath.Join(cfg.RepoDir, "app/.env"), []byte("API_VERSION=2.0.0\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				runGit(t, cfg.RepoDir, "commit", "-am", "change desired image")
			case "missing rustic":
				exec("UPDATE service_instances SET applied_rustic=0 WHERE node_id='edge'")
			case "guarded":
				exec("INSERT INTO migration_guards(service_name,operation_id,source_node,target_node,project,service_dir) VALUES('app','migrate','edge','west','app','app')")
			case "busy":
				if _, err := seedAttempt(ctx, db, task.Attempt{ServiceName: "app", NodeID: "edge", Type: task.TypeDeploy, Source: task.SourceCLI}); err != nil {
					t.Fatal(err)
				}
			case backup.PhaseSwitched, backup.PhaseCutover:
				edge, err := db.GetServiceInstanceSnapshot(ctx, "app", "edge")
				if err != nil {
					t.Fatal(err)
				}
				params := task.Plan{
					AppliedRevision: edge.AppliedRevision, AppliedFingerprint: edge.AppliedFingerprint,
					Restore: &backup.RestorePlan{Progress: backup.RestoreProgress{Phase: tc.state}},
				}
				if _, err := seedAttempt(ctx, db, task.Attempt{ServiceName: "app", NodeID: "edge", Type: task.TypeRestore, Source: task.SourceCLI, Status: task.StatusAwaitingConfirmation, Plan: params}); err != nil {
					t.Fatal(err)
				}
			}
			query := &serviceQueryServer{db: db, cfg: cfg, availableNodeIDs: rpc.availableNodeIDs}
			service, err := query.GetService(ctx, &controllerv1.GetServiceRequest{ServiceName: "app"})
			if err != nil {
				t.Fatal(err)
			}
			actions := service.Actions
			for _, action := range []struct {
				kind       task.Type
				request    controllerv1.ServiceAction
				capability *controllerv1.Capability
			}{
				{task.TypeRestart, controllerv1.ServiceAction_SERVICE_ACTION_RESTART, actions.Restart},
				{task.TypeBackup, controllerv1.ServiceAction_SERVICE_ACTION_BACKUP, actions.Backup},
				{task.TypeImageCheck, controllerv1.ServiceAction_SERVICE_ACTION_IMAGE_CHECK, actions.ImageCheck},
				{task.TypeUpdate, controllerv1.ServiceAction_SERVICE_ACTION_UPDATE, actions.Update},
			} {
				want := slices.Contains(tc.allowed, action.kind)
				result, err := rpc.RunServiceAction(ctx, &controllerv1.RunServiceActionRequest{ServiceName: "app", Action: action.request})
				if action.capability.Enabled != want || (err == nil) != want || !want && connect.CodeOf(err) != connect.CodeFailedPrecondition {
					t.Fatalf("%s: want allowed=%t, capability=%v, admission=%v", action.kind, want, action.capability, err)
				}
				for _, a := range result.GetAttempts() {
					if err := db.CompleteTask(ctx, a.AttemptId, task.StatusSucceeded, time.Now(), ""); err != nil {
						t.Fatal(err)
					}
				}
			}
		})
	}
}

func TestNetworkActionsUseDesiredConfiguration(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db, cfg := newMigrateAdmissionFixture(t)
	meta := "name: app\nnodes: [main]\nnetwork:\n  dns: {provider: cloudflare, hostname: example.com}\n  cloudflare_tunnel: {hostname: example.com, service: 'http://app'}\n"
	if err := os.WriteFile(filepath.Join(cfg.RepoDir, "app/composia-meta.yaml"), []byte(meta), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, cfg.RepoDir, "commit", "-am", "declare network")
	if _, err := db.SQL().ExecContext(ctx, "UPDATE nodes SET is_online=0"); err != nil {
		t.Fatal(err)
	}
	rpc := &serviceCommandServer{db: db, cfg: cfg, availableNodeIDs: configuredNodeIDs(cfg)}
	query := &serviceQueryServer{db: db, cfg: cfg, availableNodeIDs: rpc.availableNodeIDs}
	cfg.DNS = &config.ControllerDNSConfig{}
	cfg.CloudflareTunnel = &config.ControllerCloudflareTunnelConfig{}
	for _, enabled := range []bool{false, true} {
		if enabled {
			cfg.DNS.Cloudflare = &config.CloudflareDNSConfig{APIToken: "token"}
			cfg.CloudflareTunnel = &config.ControllerCloudflareTunnelConfig{AccountID: "account", APIToken: "token", Tunnels: map[string]config.ControllerCloudflareTunnel{"main": {TunnelID: "main"}}}
		}
		service, err := query.GetService(ctx, &controllerv1.GetServiceRequest{ServiceName: "app"})
		if err != nil {
			t.Fatal(err)
		}
		for _, actions := range []*controllerv1.ServiceActionCapabilities{service.Actions, service.Instances[0].Actions} {
			if actions.DnsUpdate.Enabled != enabled || actions.CloudflareTunnelSync.Enabled != enabled {
				t.Fatalf("want enabled=%t, got %v", enabled, actions)
			}
		}
		for _, action := range []controllerv1.ServiceAction{controllerv1.ServiceAction_SERVICE_ACTION_DNS_UPDATE, controllerv1.ServiceAction_SERVICE_ACTION_CLOUDFLARE_TUNNEL_SYNC} {
			result, err := rpc.RunServiceAction(ctx, &controllerv1.RunServiceActionRequest{ServiceName: "app", Action: action})
			if (err == nil) != enabled || !enabled && connect.CodeOf(err) != connect.CodeFailedPrecondition {
				t.Fatalf("%s: want enabled=%t, admission=%v", action, enabled, err)
			}
			if enabled {
				busy, err := query.GetService(ctx, &controllerv1.GetServiceRequest{ServiceName: "app"})
				if err != nil || busy.Actions.CloudflareTunnelSync.Enabled {
					t.Fatalf("busy service advertised tunnel sync: %v %v", busy, err)
				}
				if err := db.CompleteTask(ctx, result.Attempts[0].AttemptId, task.StatusSucceeded, time.Now(), ""); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
}

func TestAutoDeployRespectsGuardAndRechecksAdmission(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db, cfg := newMigrateAdmissionFixture(t)
	cfg.AutoDeploy = &config.ControllerAutoDeployConfig{Services: true}

	previous := mustCurrentRevision(t, cfg.RepoDir)
	if err := os.WriteFile(filepath.Join(cfg.RepoDir, "app/composia-meta.yaml"), []byte("name: app\nnodes: [main]\nauto_deploy: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, cfg.RepoDir, "commit", "-am", "enable automatic deploy")
	head := mustCurrentRevision(t, cfg.RepoDir)
	commands := newServiceCommands(newCatalogWorkspace(db, cfg), nil)
	plans, err := commands.planServiceTasks(ctx, "app", nil, task.TypeDeploy, nil, serviceTaskCreateOptions{Source: task.SourceAutoDeploy, BaseRevision: head})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL().ExecContext(ctx, "INSERT INTO migration_guards(service_name,operation_id,source_node,target_node,project,service_dir) VALUES('app','migrate','main','edge','app','app')"); err != nil {
		t.Fatal(err)
	}
	op := task.Operation{Type: task.TypeDeploy, ServiceName: "app"}
	if _, err := commands.admitServiceTasks(ctx, op, plans, ""); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("admitted stale plan after source guard: %v", err)
	}
	handleAutoDeploy(ctx, commands.catalog, previous, head, nil)
	if logs, err := os.ReadDir(filepath.Join(cfg.LogDir, "tasks")); err != nil || len(logs) != 0 {
		t.Fatalf("blocked deployment left logs: %v %v", logs, err)
	}
	if _, err := db.SQL().ExecContext(ctx, "DELETE FROM migration_guards"); err != nil {
		t.Fatal(err)
	}
	handleAutoDeploy(ctx, commands.catalog, previous, head, nil)
	now := time.Now()
	deploy, err := db.ClaimNextPendingTaskForNode(ctx, "main", now, now.Add(time.Minute))
	if err != nil || deploy.Type != task.TypeDeploy || deploy.Source != task.SourceAutoDeploy || deploy.RepoRevision != head {
		t.Fatalf("automatic deployment: %+v %v", deploy, err)
	}
}

func TestImageCheckPreviewAndRetryNeverDiscover(t *testing.T) {
	t.Parallel()
	var requests atomic.Int32
	forge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte(`[{"tag_name":"1.2.3"}]`))
	}))
	defer forge.Close()
	ctx := t.Context()
	rpc, _ := newUpdateFixture(t)
	cfg, db := rpc.cfg, rpc.db
	cfg.Updates = &config.ControllerUpdatesConfig{ForgeAuth: &config.ControllerUpdatesForgeAuth{GitHub: config.ForgeAuthConfigs{{URL: "https://github.com", APIURL: forge.URL}}}}
	meta := strings.Replace(updateAppMeta, "type: auto", "type: auto\n            repo_url: https://github.com/example/api", 1)
	if err := os.WriteFile(filepath.Join(cfg.RepoDir, "app/composia-meta.yaml"), []byte(meta), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, cfg.RepoDir, "commit", "-am", "enable release discovery")
	seedAppliedService(t, db, cfg.RepoDir, "app")
	rpc.taskQueue = newTaskQueueNotifier()
	queue := rpc.taskQueue.Subscribe()
	defer rpc.taskQueue.Unsubscribe(queue)
	api := &taskServer{db: db, cfg: cfg, availableNodeIDs: rpc.availableNodeIDs, taskQueue: rpc.taskQueue, catalog: rpc.catalog}
	wantNotification := func() {
		t.Helper()
		select {
		case <-queue:
		default:
			t.Fatal("admission did not notify the queue")
		}
	}
	checkEffects := func(wantLogs int, wantRequests int32) {
		t.Helper()
		logs, err := os.ReadDir(filepath.Join(cfg.LogDir, "tasks"))
		if err != nil || len(logs) != wantLogs || requests.Load() != wantRequests || len(queue) != 0 {
			t.Fatalf("logs=%d, requests=%d, notifications=%d, err=%v", len(logs), requests.Load(), len(queue), err)
		}
	}
	plans, err := api.serviceCommands().planServiceTasks(ctx, "app", nil, task.TypeImageCheck, nil, serviceTaskCreateOptions{})
	if err != nil || len(plans) != 2 || plans[0].TaskID != "" || plans[0].Plan.ImageCheckBatchID != "" || plans[0].LogPath != "" {
		t.Fatalf("unexpected preview: %v %v", plans, err)
	}
	req := &controllerv1.RunServiceActionRequest{ServiceName: "app", Action: controllerv1.ServiceAction_SERVICE_ACTION_IMAGE_CHECK}
	cfg.Nodes[1].Enabled = boolPtr(false)
	if _, err := rpc.RunServiceAction(ctx, req); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("last target should block discovery: %v", err)
	}
	checkEffects(0, 0)
	cfg.Nodes[1].Enabled = nil
	result, err := rpc.RunServiceAction(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	wantNotification()
	for _, a := range result.Attempts {
		if err := db.CompleteTask(ctx, a.AttemptId, task.StatusFailed, time.Now(), "failed"); err != nil {
			t.Fatal(err)
		}
	}
	id := result.Attempts[0].OperationId
	retry := &controllerv1.RetryOperationRequest{OperationId: id}
	for _, enabled := range []bool{false, true} {
		cfg.Nodes[1].Enabled = boolPtr(enabled)
		detail, err := api.GetOperation(ctx, &controllerv1.GetOperationRequest{Id: id})
		if err != nil || detail.Retry.Enabled != enabled || detail.Round != 1 {
			t.Fatalf("retry preview: %v %v", detail, err)
		}
		checkEffects(2, 1)
		_, err = api.RetryOperation(ctx, retry)
		if (err == nil) != enabled {
			t.Fatalf("retry admission: %v", err)
		}
	}
	wantNotification()
	checkEffects(4, 1)
	op, err := db.GetOperation(ctx, id)
	if err != nil || op.Round != 2 || len(op.Attempts) != 4 {
		t.Fatalf("retry operation: %v %v", op, err)
	}
	for i, a := range op.Latest {
		if !reflect.DeepEqual(a.Plan, op.Attempts[i].Plan) || !strings.Contains(fmt.Sprint(a.Plan.ForgeCandidates, a.Plan.ForgeCandidateSources), "1.2.3") {
			t.Fatalf("changed discovery on retry: %+v", a.Plan)
		}
	}
}
