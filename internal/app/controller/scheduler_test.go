package controller

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
)

func TestRunScheduledTasksPassCreatesBackupTasksFromDefaultOverrideAndNone(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	repoDir := filepath.Join(rootDir, "repo")
	logDir := filepath.Join(rootDir, "logs")
	createGitRepoWithContent(t, repoDir, map[string]string{
		"app/composia-meta.yaml":    "name: app\nnodes:\n  - main\ndata_protect:\n  data:\n    - name: inherit\n      backup:\n        strategy: files.copy\n        include:\n          - ./inherit\n    - name: override\n      backup:\n        strategy: files.copy\n        include:\n          - ./override\n    - name: disabled\n      backup:\n        strategy: files.copy\n        include:\n          - ./disabled\nbackup:\n  data:\n    - name: inherit\n    - name: override\n      schedule: \"5 2 * * *\"\n    - name: disabled\n      schedule: none\n",
		"rustic/composia-meta.yaml": "name: rustic\nnodes:\n  - main\ninfra:\n  rustic:\n    compose_service: rustic\n",
	})
	if err := os.MkdirAll(filepath.Join(logDir, "tasks"), 0o750); err != nil {
		t.Fatalf("create task log dir: %v", err)
	}

	db := openControllerTestDB(t)
	defer func() { _ = db.Close() }()
	ctx := context.Background()
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	if err := syncDeclaredServicesForTests(ctx, db, "app", "rustic"); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
	if err := db.RecordHeartbeat(ctx, store.NodeHeartbeat{NodeID: "main", HeartbeatAt: time.Date(2026, 4, 9, 2, 5, 0, 0, time.UTC)}); err != nil {
		t.Fatalf("record heartbeat: %v", err)
	}

	cfg := &config.ControllerConfig{
		RepoDir: repoDir,
		LogDir:  logDir,
		Nodes:   []config.NodeConfig{{ID: "main"}},
		Backup:  &config.ControllerBackupConfig{DefaultSchedule: "5 2 * * *"},
	}
	seedAppliedService(t, db, cfg.RepoDir, "rustic")
	seedAppliedService(t, db, cfg.RepoDir, "app")
	applied := mustCurrentRevision(t, repoDir)
	if err := os.WriteFile(filepath.Join(repoDir, "app", "composia-meta.yaml"), []byte("name: app\nnodes: [main]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, repoDir, "commit", "-am", "remove backup from desired configuration")
	if err := runScheduledTasksPass(ctx, db, cfg, configuredNodeIDs(cfg), newTaskQueueNotifier(), time.Date(2026, 4, 9, 2, 5, 20, 0, time.UTC)); err != nil {
		t.Fatalf("run scheduled pass: %v", err)
	}
	if err := runScheduledTasksPass(ctx, db, cfg, configuredNodeIDs(cfg), newTaskQueueNotifier(), time.Date(2026, 4, 9, 2, 5, 40, 0, time.UTC)); err != nil {
		t.Fatalf("rerun scheduled pass: %v", err)
	}

	tasks, totalCount, err := db.ListOperations(ctx, nil, []string{"app"}, nil, []string{string(task.TypeBackup)}, nil, nil, nil, nil, 1, 10)
	if err != nil {
		t.Fatalf("list backup tasks: %v", err)
	}
	if totalCount != 1 || len(tasks) != 1 {
		t.Fatalf("expected 1 scheduled backup task, got total=%d len=%d", totalCount, len(tasks))
	}
	attempts, err := db.OperationAttempts(ctx, tasks[0].OperationID, 0)
	if err != nil || len(attempts) != 1 {
		t.Fatalf("expected a single attempt: %v", err)
	}
	detail, err := db.GetTask(ctx, attempts[0].TaskID)
	if err != nil {
		t.Fatalf("get task %s: %v", tasks[0].OperationID, err)
	}
	if detail.Record.Source != task.SourceSchedule || detail.Record.RepoRevision != applied {
		t.Fatalf("expected schedule source, got %+v", detail.Record)
	}
	params := mustTaskParams(t, detail.Record.ParamsJSON)
	if len(params.DataNames) != 2 {
		t.Fatalf("expected two scheduled data names, got %+v", params)
	}
	if params.DataNames[0] != "inherit" || params.DataNames[1] != "override" {
		t.Fatalf("unexpected scheduled data names: %+v", params.DataNames)
	}
}

func TestBusySchedulesSurviveRestartAndCoalesce(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	state := t.TempDir()
	cfg := &config.ControllerConfig{RepoDir: t.TempDir(), LogDir: t.TempDir(), Nodes: []config.NodeConfig{{ID: "main"}}}
	createGitRepoWithContent(t, cfg.RepoDir, map[string]string{
		"app/composia-meta.yaml": `name: app
nodes: [main]
data_protect:
  data:
    - name: uploads
      backup: {strategy: files.copy, include: [app-uploads]}
backup:
  data:
    - name: uploads
      schedule: "0,1 2 * * *"
` + updateTestImages,
		"disabled/composia-meta.yaml": "name: disabled\nenabled: false\nnodes: [main]\n" + updateTestImages,
		"rustic/composia-meta.yaml":   "name: rustic\nnodes: [main]\ninfra:\n  rustic: {compose_service: rustic}\n",
	})
	if err := os.MkdirAll(filepath.Join(cfg.LogDir, "tasks"), 0o750); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(state)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatal(err)
	}
	if err := syncDeclaredServicesForTests(ctx, db, "app", "rustic", "disabled"); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 4, 9, 2, 0, 0, 0, time.UTC)
	if err := db.RecordHeartbeat(ctx, store.NodeHeartbeat{NodeID: "main", HeartbeatAt: start}); err != nil {
		t.Fatal(err)
	}
	seedAppliedService(t, db, cfg.RepoDir, "rustic")
	seedAppliedService(t, db, cfg.RepoDir, "app")
	busy, err := seedAttempt(ctx, db, task.Attempt{ServiceName: "app", NodeID: "main", Type: task.TypeDeploy, Source: task.SourceCLI, CreatedAt: start})
	if err != nil {
		t.Fatal(err)
	}
	pass := func(minutes int) {
		t.Helper()
		if err := runScheduledTasksPass(ctx, db, cfg, configuredNodeIDs(cfg), newTaskQueueNotifier(), start.Add(time.Duration(minutes)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	pass(0)
	pass(1)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = store.Open(state)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if err := db.CompleteTask(ctx, busy.TaskID, task.StatusSucceeded, start.Add(2*time.Minute), ""); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []task.Type{task.TypeBackup, task.TypeImageCheck} {
		pass(2)
		next, err := db.ClaimNextPendingTaskForNode(ctx, "main", start.Add(2*time.Minute), start.Add(3*time.Minute))
		if err != nil || next.Type != kind || next.ServiceName != "app" {
			t.Fatalf("want %s, got %+v %v", kind, next, err)
		}
		if err := db.CompleteTask(ctx, next.TaskID, task.StatusSucceeded, start.Add(2*time.Minute), ""); err != nil {
			t.Fatal(err)
		}
	}
	pass(2)
	if _, count, err := db.ListOperations(ctx, nil, nil, nil, nil, nil, nil, nil, nil, 1, 10); err != nil || count != 3 {
		t.Fatalf("expected busy task and two coalesced jobs, got %d: %v", count, err)
	}
}

func TestScheduledChecksIsolateFailedForgeAndRetryOnlyItsImage(t *testing.T) {
	t.Parallel()
	var ready atomic.Bool
	forge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if !ready.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte(`[{"tag_name":"1.1.0"}]`))
	}))
	defer forge.Close()
	ctx := t.Context()
	db := openControllerTestDB(t)
	defer func() { _ = db.Close() }()
	cfg := &config.ControllerConfig{
		RepoDir: t.TempDir(), LogDir: t.TempDir(), Nodes: []config.NodeConfig{{ID: "main"}, {ID: "edge"}},
		Updates: &config.ControllerUpdatesConfig{ForgeAuth: &config.ControllerUpdatesForgeAuth{
			GitHub: config.ForgeAuthConfigs{{URL: "https://github.com", APIURL: forge.URL}},
		}},
	}
	createGitRepoWithContent(t, cfg.RepoDir, map[string]string{"app/composia-meta.yaml": `name: app
nodes: [main, edge]
update:
  images:
    api:
      image: ghcr.io/example/api
      check_schedule: "0 2 * * *"
      current: {env: {file: .env, key: API_VERSION}}
      discovery: {sources: [{type: auto, repo_url: https://github.com/example/api}]}
      filter: {type: semver}
    web:
      image: ghcr.io/example/web
      check_schedule: "1 2 * * *"
      current: {env: {file: .env, key: WEB_VERSION}}
      discovery: {sources: [{type: auto}]}
      filter: {type: semver}
`})
	if err := os.MkdirAll(filepath.Join(cfg.LogDir, "tasks"), 0o750); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 4, 9, 2, 0, 0, 0, time.UTC)
	nodes := []string{"main", "edge"}
	if err := db.SyncConfiguredNodes(ctx, nodes); err != nil {
		t.Fatal(err)
	}
	if err := db.SyncDeclaredServices(ctx, map[string][]string{"app": nodes}); err != nil {
		t.Fatal(err)
	}
	for _, node := range nodes {
		if err := db.RecordHeartbeat(ctx, store.NodeHeartbeat{NodeID: node, HeartbeatAt: start}); err != nil {
			t.Fatal(err)
		}
	}
	seedAppliedService(t, db, cfg.RepoDir, "app")
	for minute, want := range []string{"", "web", "api", ""} {
		if minute == 2 {
			if err := os.WriteFile(filepath.Join(cfg.RepoDir, "app/README.md"), []byte("new configuration"), 0o600); err != nil {
				t.Fatal(err)
			}
			runGit(t, cfg.RepoDir, "add", "app/README.md")
			runGit(t, cfg.RepoDir, "commit", "-m", "change one instance while api discovery is deferred")
			revision := mustCurrentRevision(t, cfg.RepoDir)
			fp, err := serviceFingerprint(ctx, cfg, revision, "app")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.SQL().ExecContext(ctx, `UPDATE service_instances SET applied_revision=?, applied_fingerprint=? WHERE service_name='app' AND node_id='edge'`, revision, fp); err != nil {
				t.Fatal(err)
			}
		}
		ready.Store(minute >= 2)
		now := start.Add(time.Duration(minute) * time.Minute)
		if err := runScheduledTasksPass(ctx, db, cfg, configuredNodeIDs(cfg), newTaskQueueNotifier(), now); err != nil {
			t.Fatal(err)
		}
		var batchID string
		for _, node := range nodes {
			record, err := db.ClaimNextPendingTaskForNode(ctx, node, now, now.Add(time.Minute))
			if want == "" && errors.Is(err, store.ErrNoPendingTask) {
				continue
			}
			if err != nil || want == "" {
				t.Fatalf("minute %d on %s: want %q, got %s: %v", minute, node, want, record.ParamsJSON, err)
			}
			params := mustTaskParams(t, record.ParamsJSON)
			group := nodes
			if minute == 2 {
				group = []string{node}
			}
			if !slices.Equal(params.DiscoveryNodes, group) || !slices.Equal(params.ImageNames, []string{want}) || params.ImageCheckBatchID == "" || (batchID != "" && (batchID == params.ImageCheckBatchID) != (len(group) > 1)) {
				t.Fatalf("minute %d: unexpected batch %+v", minute, params)
			}
			batchID = params.ImageCheckBatchID
			if err := db.CompleteTask(ctx, record.TaskID, task.StatusSucceeded, now, ""); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestRunScheduledTasksPassCreatesRepoWideRusticMaintenanceTasks(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	repoDir := filepath.Join(rootDir, "repo")
	logDir := filepath.Join(rootDir, "logs")
	createGitRepoWithContent(t, repoDir, map[string]string{
		"rustic/composia-meta.yaml": "name: rustic\nnodes:\n  - main\ninfra:\n  rustic:\n    compose_service: rustic\n",
	})
	if err := os.MkdirAll(filepath.Join(logDir, "tasks"), 0o750); err != nil {
		t.Fatalf("create task log dir: %v", err)
	}

	db := openControllerTestDB(t)
	defer func() { _ = db.Close() }()
	ctx := context.Background()
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	if err := syncDeclaredServicesForTests(ctx, db, "rustic"); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
	if err := db.RecordHeartbeat(ctx, store.NodeHeartbeat{NodeID: "main", HeartbeatAt: time.Date(2026, 4, 9, 3, 15, 0, 0, time.UTC)}); err != nil {
		t.Fatalf("record heartbeat: %v", err)
	}

	cfg := &config.ControllerConfig{
		RepoDir: repoDir,
		LogDir:  logDir,
		Nodes:   []config.NodeConfig{{ID: "main"}},
		Rustic: &config.ControllerRusticConfig{
			MainNodes: []string{"main"},
			Maintenance: &config.ControllerRusticMaintenanceConfig{
				ForgetSchedule: "15 3 * * *",
				PruneSchedule:  "15 3 * * *",
			},
		},
	}
	if err := runScheduledTasksPass(ctx, db, cfg, configuredNodeIDs(cfg), newTaskQueueNotifier(), time.Date(2026, 4, 9, 3, 15, 30, 0, time.UTC)); err != nil {
		t.Fatalf("run scheduled pass: %v", err)
	}
	if err := runScheduledTasksPass(ctx, db, cfg, configuredNodeIDs(cfg), newTaskQueueNotifier(), time.Date(2026, 4, 9, 3, 15, 50, 0, time.UTC)); err != nil {
		t.Fatalf("rerun scheduled pass: %v", err)
	}

	forgetTasks, forgetCount, err := db.ListOperations(ctx, nil, []string{"rustic"}, nil, []string{string(task.TypeRusticForget)}, nil, nil, nil, nil, 1, 10)
	if err != nil {
		t.Fatalf("list forget tasks: %v", err)
	}
	if forgetCount != 1 || len(forgetTasks) != 1 {
		t.Fatalf("expected 1 scheduled forget task, got total=%d len=%d", forgetCount, len(forgetTasks))
	}
	pruneTasks, pruneCount, err := db.ListOperations(ctx, nil, []string{"rustic"}, nil, []string{string(task.TypeRusticPrune)}, nil, nil, nil, nil, 1, 10)
	if err != nil {
		t.Fatalf("list prune tasks: %v", err)
	}
	if pruneCount != 1 || len(pruneTasks) != 1 {
		t.Fatalf("expected 1 scheduled prune task, got total=%d len=%d", pruneCount, len(pruneTasks))
	}
	for _, taskID := range []string{forgetTasks[0].OperationID, pruneTasks[0].OperationID} {
		detail, err := db.GetTask(ctx, taskID)
		if err != nil {
			t.Fatalf("get maintenance task %s: %v", taskID, err)
		}
		if detail.Record.Source != task.SourceSchedule {
			t.Fatalf("expected schedule source, got %+v", detail.Record)
		}
		if detail.Record.NodeID != "main" {
			t.Fatalf("expected maintenance on main, got %+v", detail.Record)
		}
		if detail.Record.RepoRevision == "" {
			t.Fatalf("expected repo revision on maintenance task, got %+v", detail.Record)
		}
		if detail.Record.ParamsJSON != `{"service_dir":"rustic","repo_wide":true}` {
			t.Fatalf("expected repo-wide params, got %q", detail.Record.ParamsJSON)
		}
	}
}

func TestRunScheduledTasksPassCreatesImageCheckForDueImages(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	repoDir := filepath.Join(rootDir, "repo")
	logDir := filepath.Join(rootDir, "logs")
	createGitRepoWithContent(t, repoDir, map[string]string{
		"app/composia-meta.yaml": "name: app\nnodes:\n  - main\nupdate:\n  check_schedule: none\n  images:\n    api:\n      image: ghcr.io/example/api\n      check_schedule: \"5 4 * * *\"\n      current:\n        env:\n          file: .env\n          key: API_VERSION\n      discovery:\n        sources:\n          - type: auto\n      filter:\n        type: semver\n    worker:\n      image: ghcr.io/example/worker\n      check_schedule: \"10 4 * * *\"\n      current:\n        env:\n          file: .env\n          key: WORKER_VERSION\n      discovery:\n        sources:\n          - type: auto\n      filter:\n        type: semver\n",
	})
	if err := os.MkdirAll(filepath.Join(logDir, "tasks"), 0o750); err != nil {
		t.Fatalf("create task log dir: %v", err)
	}

	db := openControllerTestDB(t)
	defer func() { _ = db.Close() }()
	ctx := context.Background()
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	if err := syncDeclaredServicesForTests(ctx, db, "app"); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
	if err := db.RecordHeartbeat(ctx, store.NodeHeartbeat{NodeID: "main", HeartbeatAt: time.Date(2026, 4, 9, 4, 5, 0, 0, time.UTC)}); err != nil {
		t.Fatalf("record heartbeat: %v", err)
	}

	cfg := &config.ControllerConfig{RepoDir: repoDir, LogDir: logDir, Nodes: []config.NodeConfig{{ID: "main"}}}
	seedAppliedService(t, db, cfg.RepoDir, "app")
	if err := runScheduledTasksPass(ctx, db, cfg, configuredNodeIDs(cfg), newTaskQueueNotifier(), time.Date(2026, 4, 9, 4, 5, 20, 0, time.UTC)); err != nil {
		t.Fatalf("run scheduled pass: %v", err)
	}

	tasks, totalCount, err := db.ListOperations(ctx, nil, []string{"app"}, nil, []string{string(task.TypeImageCheck)}, nil, nil, nil, nil, 1, 10)
	if err != nil {
		t.Fatalf("list image check tasks: %v", err)
	}
	if totalCount != 1 || len(tasks) != 1 {
		t.Fatalf("expected 1 scheduled image check task, got total=%d len=%d", totalCount, len(tasks))
	}
	attempts, err := db.OperationAttempts(ctx, tasks[0].OperationID, 0)
	if err != nil || len(attempts) != 1 {
		t.Fatalf("expected a single attempt: %v", err)
	}
	detail, err := db.GetTask(ctx, attempts[0].TaskID)
	if err != nil {
		t.Fatalf("get image check task: %v", err)
	}
	params := mustTaskParams(t, detail.Record.ParamsJSON)
	if len(params.ImageNames) != 1 || params.ImageNames[0] != "api" {
		t.Fatalf("expected due image api, got %+v", params.ImageNames)
	}
}

func TestRunScheduledTasksPassUsesControllerUpdatesDefaultCheckSchedule(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	repoDir := filepath.Join(rootDir, "repo")
	logDir := filepath.Join(rootDir, "logs")
	createGitRepoWithContent(t, repoDir, map[string]string{
		"app/composia-meta.yaml": "name: app\nnodes:\n  - main\nupdate:\n  images:\n    api:\n      image: ghcr.io/example/api\n      current:\n        env:\n          file: .env\n          key: API_VERSION\n      discovery:\n        sources:\n          - type: auto\n      filter:\n        type: semver\n",
	})
	if err := os.MkdirAll(filepath.Join(logDir, "tasks"), 0o750); err != nil {
		t.Fatalf("create task log dir: %v", err)
	}

	db := openControllerTestDB(t)
	defer func() { _ = db.Close() }()
	ctx := context.Background()
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	if err := syncDeclaredServicesForTests(ctx, db, "app"); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
	if err := db.RecordHeartbeat(ctx, store.NodeHeartbeat{NodeID: "main", HeartbeatAt: time.Date(2026, 4, 9, 4, 5, 0, 0, time.UTC)}); err != nil {
		t.Fatalf("record heartbeat: %v", err)
	}

	cfg := &config.ControllerConfig{RepoDir: repoDir, LogDir: logDir, Nodes: []config.NodeConfig{{ID: "main"}}, Updates: &config.ControllerUpdatesConfig{DefaultCheckSchedule: "5 4 * * *"}}
	seedAppliedService(t, db, repoDir, "app")
	if err := runScheduledTasksPass(ctx, db, cfg, configuredNodeIDs(cfg), newTaskQueueNotifier(), time.Date(2026, 4, 9, 4, 5, 20, 0, time.UTC)); err != nil {
		t.Fatalf("run scheduled pass: %v", err)
	}

	_, totalCount, err := db.ListOperations(ctx, nil, []string{"app"}, nil, []string{string(task.TypeImageCheck)}, nil, nil, nil, nil, 1, 10)
	if err != nil {
		t.Fatalf("list image check tasks: %v", err)
	}
	if totalCount != 1 {
		t.Fatalf("expected 1 scheduled image check task, got %d", totalCount)
	}
}
