//nolint:goconst
package controller

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1/controllerv1connect"
	"forgejo.alexma.top/alexma233/composia/internal/core/backup"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
)

func TestBackupQueryServiceListAndGetBackup(t *testing.T) {
	t.Parallel()

	db := openControllerTestDB(t)
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := syncDeclaredServicesForTests(ctx, db, "alpha", "bravo"); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	if _, err := seedAttempt(ctx, db, task.Attempt{TaskID: "task-1", Type: task.TypeBackup, Source: task.SourceCLI, ServiceName: "alpha", NodeID: "main", CreatedAt: time.Date(2026, 4, 4, 14, 0, 0, 0, time.UTC)}); err != nil {
		t.Fatalf("create task-1: %v", err)
	}
	if _, err := seedAttempt(ctx, db, task.Attempt{TaskID: "task-2", Type: task.TypeBackup, Source: task.SourceCLI, ServiceName: "bravo", NodeID: "main", CreatedAt: time.Date(2026, 4, 4, 14, 5, 0, 0, time.UTC)}); err != nil {
		t.Fatalf("create task-2: %v", err)
	}
	if err := db.UpsertBackupRecord(ctx, store.BackupDetail{BackupID: "backup-1", TaskID: "task-1", ServiceName: "alpha", DataName: "config", Status: "succeeded", StartedAt: "2026-04-04T14:00:00Z", FinishedAt: "2026-04-04T14:01:00Z", ArtifactRef: "snapshot-1"}); err != nil {
		t.Fatalf("insert backup-1: %v", err)
	}
	if err := db.UpsertBackupRecord(ctx, store.BackupDetail{BackupID: "backup-2", TaskID: "task-2", ServiceName: "bravo", DataName: "db", Status: "failed", StartedAt: "2026-04-04T14:05:00Z", FinishedAt: "2026-04-04T14:06:00Z"}); err != nil {
		t.Fatalf("insert backup-2: %v", err)
	}

	interceptor := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != testAccessToken {
			return "", assertError("unexpected token")
		}
		return "test-client", nil
	})
	rpcQueryServer := connect.NewServer(interceptor)
	controllerv1connect.RegisterBackupQueryServiceHandler(rpcQueryServer, &backupServer{db: db})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpcQueryServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	queryClient := controllerv1connect.NewBackupQueryServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken)))
	listResponse, err := queryClient.ListBackups(ctx, &controllerv1.ListBackupsRequest{ServiceName: []string{"alpha"}, ExcludeStatus: []string{"failed"}})
	if err != nil {
		t.Fatalf("list backups: %v", err)
	}
	if len(listResponse.GetBackups()) != 1 || listResponse.GetBackups()[0].GetBackupId() != "backup-1" || listResponse.GetBackups()[0].GetNodeId() != "main" {
		t.Fatalf("unexpected backup list response: %+v", listResponse.GetBackups())
	}

	getResponse, err := queryClient.GetBackup(ctx, &controllerv1.GetBackupRequest{BackupId: "backup-1"})
	if err != nil {
		t.Fatalf("get backup: %v", err)
	}
	if getResponse.GetArtifactRef() != "snapshot-1" || getResponse.GetServiceName() != "alpha" || getResponse.GetNodeId() != "main" {
		t.Fatalf("unexpected backup detail response: %+v", getResponse)
	}
}

func TestRestoreBackupPreparesNewRusticTarget(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	repoDir := filepath.Join(rootDir, "repo")
	createGitRepoWithContent(t, repoDir, map[string]string{
		"alpha/composia-meta.yaml":  "name: alpha\nnodes:\n  - main\ndata_protect:\n  data:\n    - name: config\n      backup:\n        strategy: files.copy\n        include:\n          - ./config\n      restore:\n        strategy: files.copy\n        include:\n          - ./config\nbackup:\n  data:\n    - name: config\n",
		"backup/composia-meta.yaml": "name: backup\nnodes: [main, edge]\ninfra:\n  rustic:\n    compose_service: rustic\n    data_protect_dir: /data-protect\n",
	})
	logDir := filepath.Join(rootDir, "logs")
	stateDir := filepath.Join(rootDir, "state")
	if err := os.MkdirAll(stateDir, 0o750); err != nil {
		t.Fatalf("create state dir: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(logDir, "tasks"), 0o750); err != nil {
		t.Fatalf("create log dir: %v", err)
	}

	db, err := store.Open(stateDir)
	if err != nil {
		t.Fatalf("open sqlite db: %v", err)
	}
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := db.SyncDeclaredServices(ctx, map[string][]string{"alpha": {"main"}, "backup": {"main", "edge"}}); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
	if err := db.SyncConfiguredNodes(ctx, []string{"main", "edge"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	if err := db.RecordHeartbeat(ctx, store.NodeHeartbeat{NodeID: "edge", HeartbeatAt: time.Date(2026, 4, 4, 13, 0, 0, 0, time.UTC)}); err != nil {
		t.Fatalf("record heartbeat: %v", err)
	}
	fp := seedAppliedService(t, db, repoDir, "alpha")
	seedAppliedService(t, db, repoDir, "backup")
	if _, err := seedAttempt(ctx, db, task.Attempt{TaskID: "task-backup", Type: task.TypeBackup, Source: task.SourceCLI, ServiceName: "alpha", NodeID: "main", Status: task.StatusSucceeded, CreatedAt: time.Date(2026, 4, 4, 14, 0, 0, 0, time.UTC)}); err != nil {
		t.Fatalf("create backup task: %v", err)
	}
	if err := db.UpsertBackupRecord(ctx, store.BackupDetail{BackupID: "backup-1", TaskID: "task-backup", SourceRevision: currentRevision(t, repoDir), SourceFingerprint: fp, SourceDir: "alpha", ServiceName: "alpha", DataName: "config", Status: string(task.StatusSucceeded), StartedAt: "2026-04-04T14:00:00Z", FinishedAt: "2026-04-04T14:01:00Z", ArtifactRef: "snapshot-1"}); err != nil {
		t.Fatalf("insert backup record: %v", err)
	}

	interceptor := rpcutil.NewServerBearerAuthInterceptor(func(token string) (string, error) {
		if token != testAccessToken {
			return "", assertError("unexpected token")
		}
		return "test-client", nil
	})
	rpcCommandServer := connect.NewServer(interceptor)
	controllerv1connect.RegisterBackupCommandServiceHandler(rpcCommandServer, &backupServer{db: db, cfg: &config.ControllerConfig{RepoDir: repoDir, LogDir: logDir, Nodes: []config.NodeConfig{{ID: "main"}, {ID: "edge"}}}, availableNodeIDs: map[string]struct{}{"main": {}, "edge": {}}, taskQueue: newTaskQueueNotifier()})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpcCommandServer, connecthttp.WithReadMaxBytes(0))
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()

	requestInterceptor, err := rpcutil.NewStaticHeadersInterceptor(map[string]string{"X-Composia-Source": "web"})
	if err != nil {
		t.Fatal(err)
	}
	client := controllerv1connect.NewBackupCommandServiceClient(connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL, connecthttp.WithReadMaxBytes(0)), rpcutil.NewStaticBearerAuthInterceptor(testAccessToken), requestInterceptor))

	response, err := client.RestoreBackup(ctx, &controllerv1.RestoreBackupRequest{BackupId: "backup-1", NodeId: "edge"})
	if err != nil {
		t.Fatalf("restore backup: %v", err)
	}
	if response.GetAttemptId() == "" {
		t.Fatalf("expected restore task ID")
	}
	detail, err := db.GetTask(ctx, response.GetAttemptId())
	if err != nil {
		t.Fatalf("get restore task: %v", err)
	}
	if detail.Record.Type != task.TypeRestore {
		t.Fatalf("expected restore task type, got %q", detail.Record.Type)
	}
	if detail.Record.Source != task.SourceWeb {
		t.Fatalf("expected restore task source web, got %q", detail.Record.Source)
	}
	params := mustTaskParams(t, detail.Record.ParamsJSON)
	if params.ServiceDir != "alpha" || params.Restore == nil || params.Restore.Mode != "backup_config" || params.Restore.PreviousRevision != "" || params.Fingerprint != fp {
		t.Fatalf("unexpected restore service_dir: %+v", params)
	}
	if len(params.RestoreItems) != 1 {
		t.Fatalf("expected one restore item, got %+v", params.RestoreItems)
	}
	if params.RestoreItems[0].DataName != "config" || params.RestoreItems[0].ArtifactRef != "snapshot-1" || params.RestoreItems[0].SourceTaskID != "task-backup" {
		t.Fatalf("unexpected restore item: %+v", params.RestoreItems[0])
	}
	if instance, err := db.GetServiceInstanceSnapshot(ctx, "alpha", "edge"); err != nil || instance.IsDeclared {
		t.Fatalf("expected undeclared restore target: %+v %v", instance, err)
	}
	if detail.Record.NodeID != "edge" {
		t.Fatalf("unexpected restore node_id: %q", detail.Record.NodeID)
	}
	cfg := &config.ControllerConfig{RepoDir: repoDir, LogDir: logDir, Nodes: []config.NodeConfig{{ID: "main"}, {ID: "edge"}}}
	commands := &serviceCommandServer{db: db, cfg: cfg, availableNodeIDs: configuredNodeIDs(cfg)}
	now := time.Now()
	restore := acceptNodeTask(t, ctx, db, "edge")
	for i, phase := range []string{backup.PhaseStaging, backup.PhaseCutover, backup.PhaseSwitched} {
		progress := backup.RestoreProgress{Sequence: uint32(i + 1), Phase: phase, Targets: map[string]string{"./config": []string{"pending", "staged", "switched"}[i]}}
		if err := db.RecordRestoreProgress(ctx, restore.TaskID, restore.ExecutionID, "edge", progress); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.CompleteTaskExecution(ctx, restore.TaskID, restore.ExecutionID, task.StatusSucceeded, now, ""); err != nil {
		t.Fatal(err)
	}
	if err := db.RecordHeartbeat(ctx, store.NodeHeartbeat{NodeID: "main", HeartbeatAt: now}); err != nil {
		t.Fatal(err)
	}
	instances := &serviceInstanceServer{db: db, cfg: cfg, availableNodeIDs: configuredNodeIDs(cfg)}
	target, err := instances.GetServiceInstance(ctx, &controllerv1.GetServiceInstanceRequest{ServiceName: "alpha", NodeId: "edge"})
	if err != nil || !target.Instance.Actions.Restart.Enabled || !target.Instance.Actions.Backup.Enabled || target.Instance.Actions.Update.Enabled || target.Instance.Actions.Migrate.Enabled {
		t.Fatalf("verification capabilities: %v %v", target, err)
	}
	all, err := commands.planServiceTasks(ctx, "alpha", nil, task.TypeRestart, nil, serviceTaskCreateOptions{})
	if err != nil || len(all) != 1 || all[0].NodeID != "main" {
		t.Fatalf("implicit recovery scope: %v %v", all, err)
	}
	for _, kind := range []task.Type{task.TypeRestart, task.TypeBackup, task.TypeStop, task.TypeDeploy} {
		r, err := commands.createServiceTaskWithOptions(ctx, "alpha", []string{"edge"}, kind, nil, serviceTaskCreateOptions{})
		if kind == task.TypeDeploy {
			if err == nil {
				t.Fatal("undeclared deploy allowed")
			}
			continue
		}
		if err != nil || r.NodeID != "edge" || r.RepoRevision != restore.RepoRevision {
			t.Fatalf("explicit %s: %+v %v", kind, r, err)
		}
		if err := db.CompleteTask(ctx, r.TaskID, task.StatusSucceeded, now, ""); err != nil {
			t.Fatal(err)
		}
	}
}
