package controller

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
)

func seedAppliedService(t *testing.T, db *store.DB, repoDir, name string) string {
	t.Helper()
	return seedAppliedRevision(t, db, &config.ControllerConfig{RepoDir: repoDir}, name, mustCurrentRevision(t, repoDir))
}

func seedAppliedRevision(t *testing.T, db *store.DB, cfg *config.ControllerConfig, name, revision string) string {
	t.Helper()
	fingerprint, err := serviceFingerprint(t.Context(), cfg, revision, name)
	if err != nil {
		t.Fatal(err)
	}
	service, err := repo.FindServiceAtRevision(cfg.RepoDir, revision, name, map[string]struct{}{"main": {}, "edge": {}})
	if err != nil {
		t.Fatal(err)
	}
	result, err := db.SQL().ExecContext(t.Context(), `UPDATE service_instances SET applied_revision=?, applied_fingerprint=?, applied_service_dir=?,applied_rustic=?,application_unknown=0 WHERE service_name=? AND is_declared=1`, revision, fingerprint, name, service.Meta.Infra != nil && service.Meta.Infra.Rustic != nil, name)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		t.Fatal("no declared instances")
	}
	return fingerprint
}

func TestAppliedServiceVersion(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := openControllerTestDB(t)
	defer func() { _ = db.Close() }()
	cfg := &config.ControllerConfig{RepoDir: t.TempDir(), LogDir: t.TempDir(), Nodes: []config.NodeConfig{{ID: "main"}, {ID: "edge"}}}
	createGitRepoWithContent(t, cfg.RepoDir, map[string]string{"app/composia-meta.yaml": "name: app\nnodes: [main, edge]\n" + updateTestImages, "app/README.md": "v1"})
	if err := os.MkdirAll(filepath.Join(cfg.LogDir, "tasks"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := db.SyncDeclaredServices(ctx, map[string][]string{"app": {"main", "edge"}}); err != nil {
		t.Fatal(err)
	}
	for _, node := range []string{"main", "edge"} {
		if err := db.RecordHeartbeat(ctx, store.NodeHeartbeat{NodeID: node, HeartbeatAt: time.Now().UTC()}); err != nil {
			t.Fatal(err)
		}
	}
	server := &serviceCommandServer{db: db, cfg: cfg, availableNodeIDs: configuredNodeIDs(cfg)}
	query := &serviceInstanceServer{db: db, cfg: cfg, availableNodeIDs: configuredNodeIDs(cfg)}
	check := func(want, rev string) {
		t.Helper()
		response, err := query.GetServiceInstance(ctx, &controllerv1.GetServiceInstanceRequest{ServiceName: "app", NodeId: "main"})
		if err != nil {
			t.Fatal(err)
		}
		v := response.Instance.Version
		if v.Status != want || v.AppliedRevision != rev || response.Instance.Actions.Update.Enabled != (want == versionCurrent) {
			t.Fatalf("want %s at %s, got %v", want, rev, v)
		}
	}
	commit := func(body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(cfg.RepoDir, "app/README.md"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		runGit(t, cfg.RepoDir, "commit", "-am", body)
	}
	check(versionNotDeployed, "")
	v1 := mustCurrentRevision(t, cfg.RepoDir)
	if _, err := server.createServiceTaskWithOptions(ctx, "app", []string{"main"}, task.TypeDeploy, nil, serviceTaskCreateOptions{}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	offer, err := db.ClaimNextPendingTaskForNode(ctx, "main", now, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AcknowledgeTaskExecution(ctx, offer.TaskID, offer.ExecutionID, now, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := db.BeginServiceInstall(ctx, offer.TaskID, offer.ExecutionID, "main"); err != nil {
		t.Fatal(err)
	}
	check(versionUnknown, "")
	commit("v2")
	if err := db.CompleteTaskExecution(ctx, offer.TaskID, offer.ExecutionID, task.StatusSucceeded, now, ""); err != nil {
		t.Fatal(err)
	}
	check(versionPending, v1)
	event, err := db.NextTaskOutboxEvent(ctx, now)
	if err != nil || event.EventType != store.ServicePublicationEvent {
		t.Fatalf("missing publication after agent completion: %+v, %v", event, err)
	}
	reports := &agentReportServer{db: db, executor: &controllerTaskExecutor{db: db, cfg: cfg}}
	if err := reports.processTaskOutboxEvent(ctx, event); err != nil {
		t.Fatal(err)
	}
	if err := db.CompleteTaskOutboxEvent(ctx, event.EventID, now); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []task.Type{task.TypeRestart, task.TypeImageCheck} {
		record, err := server.createServiceTaskWithOptions(ctx, "app", []string{"main"}, kind, nil, serviceTaskCreateOptions{})
		if err != nil || record.RepoRevision != v1 {
			t.Fatalf("%s did not use Applied: %v", kind, err)
		}
		if err := db.CompleteTask(ctx, record.TaskID, task.StatusSucceeded, now, ""); err != nil {
			t.Fatal(err)
		}
	}
	commit("v1")
	check(versionCurrent, v1)
	if _, err := server.RunServiceAction(ctx, &controllerv1.RunServiceActionRequest{ServiceName: "app", Action: controllerv1.ServiceAction_SERVICE_ACTION_UPDATE}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("update must reject entire target set: %v", err)
	}
	if active, err := db.HasActiveServiceInstanceTask(ctx, "app", "main"); err != nil || active {
		t.Fatal("partially admitted update")
	}
	runGit(t, cfg.RepoDir, "mv", "app", "renamed")
	runGit(t, cfg.RepoDir, "commit", "-m", "move service without changing its manifest")
	check(versionPending, v1)
	if _, err := server.RunServiceAction(ctx, &controllerv1.RunServiceActionRequest{ServiceName: "app", NodeIds: []string{"main"}, Action: controllerv1.ServiceAction_SERVICE_ACTION_UPDATE}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("update allowed a directory switch: %v", err)
	}
	if err := os.WriteFile(filepath.Join(cfg.RepoDir, "renamed/composia-meta.yaml"), []byte("name: app\nnodes: [main]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, cfg.RepoDir, "commit", "-am", "retire edge")
	cfg.Nodes = cfg.Nodes[:1]
	server.availableNodeIDs = configuredNodeIDs(cfg)
	for _, kind := range []task.Type{task.TypeRestart, task.TypeImageCheck} {
		planned, err := server.planServiceTasks(ctx, "app", nil, kind, nil, serviceTaskCreateOptions{})
		if err != nil || len(planned) != 1 || planned[0].NodeID != "main" || planned[0].RepoRevision != v1 || mustTaskParams(t, planned[0].ParamsJSON).ServiceDir != "app" {
			t.Fatalf("retiring edge invalidated the applied configuration for %s: %v %v", kind, planned, err)
		}
	}
}
