package controller

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
)

func TestOperationRetryPreservesAttemptsAndRoundOutcomes(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := openControllerTestDB(t)
	defer func() { _ = db.Close() }()
	cfg := &config.ControllerConfig{RepoDir: t.TempDir(), LogDir: t.TempDir(), Nodes: []config.NodeConfig{{ID: "main"}, {ID: "edge"}, {ID: "west"}}}
	createGitRepoWithContent(t, cfg.RepoDir, map[string]string{"app/composia-meta.yaml": "name: app\nnodes: [main, edge, west]\n", "app/README.md": "original"})
	revision := mustCurrentRevision(t, cfg.RepoDir)
	if err := os.MkdirAll(filepath.Join(cfg.LogDir, "tasks"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := db.SyncControllerConfig(ctx, []string{"main", "edge", "west"}, map[string][]string{"app": {"main", "edge", "west"}}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for _, node := range cfg.Nodes {
		if err := db.RecordHeartbeat(ctx, store.NodeHeartbeat{NodeID: node.ID, HeartbeatAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	catalog := newCatalogWorkspace(db, cfg)
	commands := newServiceCommandServer(catalog, nil)
	api := &taskServer{db: db, cfg: cfg, availableNodeIDs: catalog.availableNodeIDs, catalog: catalog}
	action := &controllerv1.RunServiceActionRequest{ServiceName: "app", Action: controllerv1.ServiceAction_SERVICE_ACTION_DEPLOY}
	created, err := commands.RunServiceAction(ctx, action)
	if err != nil || len(created.GetAttempts()) != 3 {
		t.Fatalf("admission: %v", err)
	}
	id := created.Attempts[0].OperationId
	if id == "" {
		t.Fatal("missing operation id")
	}
	for i, r := range created.Attempts {
		if r.OperationId != id || r.AttemptId == id {
			t.Fatal("expected distinct executions under one operation")
		}
		status, reason := task.StatusSucceeded, ""
		if i == 1 {
			status, reason = task.StatusFailed, "pull failed"
		}
		if err := db.UpsertTaskStep(ctx, task.Step{TaskID: r.AttemptId, StepName: task.StepPull, Status: status}); err != nil {
			t.Fatal(err)
		}
		if err := db.CompleteTask(ctx, r.AttemptId, status, now, reason); err != nil {
			t.Fatal(err)
		}
	}
	// An unrelated, newer history item must not hide a failure on page one.
	if _, err := seedAttempt(ctx, db, task.Attempt{ServiceName: "app", NodeID: "main", Type: task.TypePrune, Status: task.StatusSucceeded, Source: task.SourceCLI, CreatedAt: now.Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	list := func(want uint32) {
		t.Helper()
		page, err := api.ListOperations(ctx, &controllerv1.ListOperationsRequest{ServiceName: []string{"app"}, PageSize: 1, ActionableOnly: true})
		if err != nil || page.TotalCount != want || (want > 0 && page.Operations[0].OperationId != id) {
			t.Fatalf("actionable count: %v, %v", page, err)
		}
	}
	list(1)
	page, err := api.ListOperations(ctx, &controllerv1.ListOperationsRequest{NodeId: []string{"west"}})
	if err != nil || page.TotalCount != 1 || page.Operations[0].SucceededCount != 2 || page.Operations[0].TotalCount != 3 || !page.Operations[0].Retry.GetEnabled() {
		t.Fatalf("filtered operation: %v %v", page, err)
	}
	reject := func(target string) {
		t.Helper()
		if _, err := api.RetryOperation(ctx, &controllerv1.RetryOperationRequest{OperationId: target}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Fatalf("expected blocked retry, got %v", err)
		}
	}
	reject(created.Attempts[1].AttemptId)
	edit := func(content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(cfg.RepoDir, "app", "README.md"), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		runGit(t, cfg.RepoDir, "commit", "-am", "edit")
	}
	edit("different")
	list(0)
	reject(id)
	edit("original")
	list(1)
	failedPage, failedCount, err := db.ListOperations(ctx, []string{"failed"}, nil, nil, nil, nil, nil, nil, nil, 1, 10)
	if err != nil || failedCount != 1 {
		t.Fatalf("failed snapshot: %v %v", failedPage, err)
	}
	retry, err := api.RetryOperation(ctx, &controllerv1.RetryOperationRequest{OperationId: id})
	if err != nil || retry.OperationId != id || retry.Status != protoTaskStatus(task.StatusRunning) {
		t.Fatalf("retry: %v %v", retry, err)
	}
	if _, err := api.operationPage(ctx, failedPage, failedCount, true); !errors.Is(err, store.ErrRetrySuperseded) {
		t.Fatalf("dropped operation instead of reapplying filters: %v", err)
	}
	list(1)
	if filtered, err := api.ListOperations(ctx, &controllerv1.ListOperationsRequest{ActionableOnly: true, Status: []controllerv1.TaskStatus{protoTaskStatus(task.StatusFailed)}}); err != nil || filtered.TotalCount != 0 || len(filtered.Operations) != 0 {
		t.Fatalf("retry did not respect status filter: %v %v", filtered, err)
	}
	reject(id)
	detail := func() *controllerv1.Operation {
		t.Helper()
		d, err := api.GetOperation(ctx, &controllerv1.GetOperationRequest{Id: id})
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	d := detail()
	if d.Status != protoTaskStatus(task.StatusRunning) || d.Round != 2 || d.SucceededCount != 2 || len(d.Attempts) != 4 || d.Attempts[1].Latest || !d.Attempts[3].Latest || len(d.Attempts[1].Steps) != 1 {
		t.Fatalf("retry detail: %v", d)
	}
	next := d.Attempts[3]
	if next.RepoRevision != revision || next.PreviousAttemptId != created.Attempts[1].AttemptId {
		t.Fatal("retry did not pin the failed execution")
	}
	if err := db.CompleteTask(ctx, next.AttemptId, task.StatusSucceeded, now, ""); err != nil {
		t.Fatal(err)
	}
	d = detail()
	if d.Status != protoTaskStatus(task.StatusSucceeded) || d.SucceededCount != 3 || d.TotalCount != 3 || d.Retry.GetEnabled() {
		t.Fatalf("unexpected recovery: %v", d)
	}
	list(0)
	reject(id)
	var outcomes, channels int
	executor := &controllerTaskExecutor{db: db}
	for range 4 {
		event, err := db.NextTaskOutboxEvent(ctx, now.Add(time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		if !event.NotificationDispatched {
			outcomes++
			exec, err := db.GetTask(ctx, event.TaskID)
			if err != nil {
				t.Fatal(err)
			}
			n, err := executor.outcomeNotification(ctx, exec.Record)
			if err != nil {
				t.Fatal(err)
			}
			if n.Task.TaskID != id || n.Task.TotalCount != 3 || (n.Task.Round == 1 && (n.Task.SucceededCount != 2 || !strings.Contains(n.Task.ErrorSummary, "edge: pull failed"))) || (n.Task.Round == 2 && n.Task.SucceededCount != 3) {
				t.Fatalf("wrong delayed outcome: %+v", n.Task)
			}
			for range 2 {
				if err := db.DeliverTaskNotification(ctx, event.EventID, "test", func() error { channels++; return nil }); err != nil {
					t.Fatal(err)
				}
			}
		}
		if err := db.CompleteTaskOutboxEvent(ctx, event.EventID, now); err != nil {
			t.Fatal(err)
		}
	}
	if outcomes != 2 || channels != 2 {
		t.Fatalf("got %d outcomes, %d sends", outcomes, channels)
	}
	action.NodeIds = []string{"edge"}
	single, err := commands.RunServiceAction(ctx, action)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.CompleteTask(ctx, single.Attempts[0].AttemptId, task.StatusFailed, now, "failed"); err != nil {
		t.Fatal(err)
	}
	singleID := single.Attempts[0].OperationId
	singleDetail, err := api.GetOperation(ctx, &controllerv1.GetOperationRequest{Id: singleID})
	if err != nil || len(singleDetail.Attempts) != 1 || !singleDetail.Retry.GetEnabled() {
		t.Fatalf("unexpected single-target detail: %v %v", singleDetail, err)
	}
	newer, err := commands.RunServiceAction(ctx, action)
	if err != nil || newer.Attempts[0].OperationId == singleID {
		t.Fatalf("new action: %v", err)
	}
	if err := db.CompleteTask(ctx, newer.Attempts[0].AttemptId, task.StatusSucceeded, now, ""); err != nil {
		t.Fatal(err)
	}
	reject(singleID)
	list(0)
}

func TestStopSupersedesFailedStartup(t *testing.T) {
	t.Parallel()
	db, cfg := newMigrateAdmissionFixture(t)
	ctx := t.Context()
	catalog := newCatalogWorkspace(db, cfg)
	cmd := newServiceCommands(catalog, nil)
	api := &taskServer{db: db, cfg: cfg, availableNodeIDs: catalog.availableNodeIDs, catalog: catalog}
	for _, kind := range []task.Type{task.TypeDeploy, task.TypeUpdate} {
		failed, err := cmd.createServiceTaskWithOptions(ctx, "app", nil, kind, nil, serviceTaskCreateOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if err := db.CompleteTask(ctx, failed.TaskID, task.StatusFailed, time.Now(), "publication failed"); err != nil {
			t.Fatal(err)
		}
		stop, err := cmd.createServiceTaskWithOptions(ctx, "app", nil, task.TypeStop, nil, serviceTaskCreateOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if err := db.CompleteTask(ctx, stop.TaskID, task.StatusSucceeded, time.Now(), ""); err != nil {
			t.Fatal(err)
		}
		if _, err := api.RetryOperation(ctx, &controllerv1.RetryOperationRequest{OperationId: failed.OperationID}); connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "superseded") {
			t.Fatalf("expected stop to supersede %s: %v", kind, err)
		}
	}
}
