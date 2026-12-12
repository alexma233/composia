package controller

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
)

const updateTestImages = `update:
  digest_pin: false
  check_schedule: "0 2 * * *"
  images:
    api:
      image: ghcr.io/example/api
      current:
        env: {file: .env, key: API_VERSION}
      discovery:
        sources:
          - type: auto
      filter: {type: semver}
`

func TestUpdateAdmissionPrecedesCommit(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := openControllerTestDB(t)
	defer func() { _ = db.Close() }()
	cfg := &config.ControllerConfig{RepoDir: t.TempDir(), LogDir: t.TempDir(), Nodes: []config.NodeConfig{{ID: "main"}, {ID: "edge"}}}
	createGitRepoWithContent(t, cfg.RepoDir, map[string]string{
		"app/composia-meta.yaml": "name: app\nnodes: [main, edge]\n" + updateTestImages,
		"app/.env":               "API_VERSION=1.0.0\n",
	})
	if err := db.SyncConfiguredNodes(ctx, []string{"main", "edge"}); err != nil {
		t.Fatal(err)
	}
	if err := db.SyncDeclaredServices(ctx, map[string][]string{"app": {"main", "edge"}}); err != nil {
		t.Fatal(err)
	}
	if err := db.RecordHeartbeat(ctx, store.NodeHeartbeat{NodeID: "main", HeartbeatAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	server := &serviceCommandServer{db: db, cfg: cfg, availableNodeIDs: configuredNodeIDs(cfg)}
	base := mustCurrentRevision(t, cfg.RepoDir)
	request := &controllerv1.RunServiceActionRequest{
		ServiceName: "app", Action: controllerv1.ServiceAction_SERVICE_ACTION_UPDATE,
		NodeIds: []string{"main"}, BackupBeforeUpdate: boolPtr(true), BaseRevision: base, CommitMessage: "upgrade",
	}
	for _, step := range []string{"force", "force with selection", "offline target"} {
		switch step {
		case "force with selection":
			request.ImageUpdates = []*controllerv1.ImageUpdateSelection{{ImageName: "api", TargetTag: "1.1.0"}}
		case "offline target":
			request.BackupBeforeUpdate = boolPtr(false)
			request.NodeIds = nil
		}
		if _, err := server.RunServiceAction(ctx, request); connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Fatalf("%s: %v", step, err)
		}
		if mustCurrentRevision(t, cfg.RepoDir) != base {
			t.Fatalf("%s changed HEAD", step)
		}
	}
	if _, count, err := db.ListTasks(ctx, nil, nil, nil, nil, nil, nil, nil, nil, 1, 10); err != nil || count != 0 {
		t.Fatalf("unexpected tasks: %d, %v", count, err)
	}
}

func TestAutoUpdateOwnsRequiredBackupAndNotifiesOnce(t *testing.T) {
	t.Parallel()
	for _, outcome := range []task.Status{task.StatusSucceeded, task.StatusFailed} {
		t.Run(string(outcome), func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			db := openControllerTestDB(t)
			defer func() { _ = db.Close() }()
			cfg := &config.ControllerConfig{RepoDir: t.TempDir(), LogDir: t.TempDir(), Nodes: []config.NodeConfig{{ID: "main"}}}
			createGitRepoWithContent(t, cfg.RepoDir, map[string]string{
				"app/.env":                  "API_VERSION=1.0.0\n",
				"app/composia-meta.yaml":    "name: app\nnodes: [main]\ndata_protect:\n  data:\n    - name: db\n      backup:\n        strategy: files.copy\n        include: [./db]\nbackup:\n  data:\n    - name: db\n" + updateTestImages,
				"rustic/composia-meta.yaml": "name: rustic\nnodes: [main]\ninfra:\n  rustic:\n    compose_service: rustic\n",
			})
			if err := os.MkdirAll(filepath.Join(cfg.LogDir, "tasks"), 0o750); err != nil {
				t.Fatal(err)
			}
			if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
				t.Fatal(err)
			}
			if err := syncDeclaredServicesForTests(ctx, db, "app", "rustic"); err != nil {
				t.Fatal(err)
			}
			if err := db.RecordHeartbeat(ctx, store.NodeHeartbeat{NodeID: "main", HeartbeatAt: time.Now().UTC()}); err != nil {
				t.Fatal(err)
			}
			nodes := configuredNodeIDs(cfg)
			cfg.Updates = &config.ControllerUpdatesConfig{AutoApply: boolPtr(true), BackupBeforeUpdate: boolPtr(true)}
			base := mustCurrentRevision(t, cfg.RepoDir)
			now := time.Now().UTC().Truncate(time.Second)
			check, err := db.CreateTask(ctx, task.Record{
				Type: task.TypeImageCheck, ServiceName: "app", NodeID: "main", Source: task.SourceSchedule,
				Status: task.StatusSucceeded, CreatedAt: now, FinishedAt: &now, RepoRevision: base,
				ParamsJSON: `{"service_dir":"app","image_check_batch_id":"auto","image_names":["api"]}`,
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := db.UpsertServiceImageUpdateChecks(ctx, []store.ServiceImageUpdateCheck{{
				ServiceName: "app", NodeID: "main", ImageName: "api", ImageRef: "ghcr.io/example/api", PolicyType: "semver",
				CurrentTag: "1.0.0", CandidateTag: "1.1.0", UpdateAvailable: true, CheckStatus: store.ImageCheckStatusOK, CheckedAt: now,
			}}); err != nil {
				t.Fatal(err)
			}
			if err := db.EnqueueTaskOutboxEvent(ctx, check.TaskID, "task_completed", now); err != nil {
				t.Fatal(err)
			}
			event, err := db.NextTaskOutboxEvent(ctx, now)
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan struct{})
			server := &agentReportServer{db: db, cfg: cfg, availableNodeIDs: nodes, taskQueue: newTaskQueueNotifier(), taskResults: newTaskResultNotifier(), startUpdatePreparation: func(run func(context.Context)) {
				go func() {
					defer close(done)
					run(ctx)
				}()
			}}
			requestCtx, cancelRequest := context.WithCancel(ctx)
			err = server.processTaskOutboxEvent(requestCtx, event)
			cancelRequest()
			if !errors.Is(err, errImageCheckBatchIncomplete) {
				t.Fatalf("expected outbox retry while preparing: %v", err)
			}
			defer func() { cancel(); <-done }()

			var backup task.Record
			for {
				backup, err = db.ClaimNextPendingTask(ctx, time.Now().UTC())
				if err == nil {
					break
				}
				if !errors.Is(err, store.ErrNoPendingTask) {
					t.Fatal(err)
				}
				select {
				case <-done:
					t.Fatal("update finished without a backup")
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				case <-time.After(10 * time.Millisecond):
				}
			}
			parent, err := db.GetTask(ctx, backup.ParentTaskID)
			if err != nil || backup.Type != task.TypeBackup || parent.Record.Status != task.StatusRunning || parent.Record.Type != task.TypeUpdate {
				t.Fatalf("expected an update reserved for its linked backup: backup=%+v update=%+v err=%v", backup, parent.Record, err)
			}
			if _, err := db.ClaimNextPendingTask(ctx, time.Now().UTC()); !errors.Is(err, store.ErrNoPendingTask) {
				t.Fatalf("update was offered before backup completed: %v", err)
			}
			if err := db.UpsertTaskStep(ctx, task.StepRecord{TaskID: backup.TaskID, StepName: task.StepBackup, Status: outcome}); err != nil {
				t.Fatal(err)
			}
			if err := db.CompleteTask(ctx, backup.TaskID, outcome, time.Now().UTC(), ""); err != nil {
				t.Fatal(err)
			}
			notifyTaskResult(server.taskResults, backup.TaskID)
			<-done
			want := task.StatusPending
			if outcome == task.StatusFailed {
				want = task.StatusFailed
			}
			head := mustCurrentRevision(t, cfg.RepoDir)
			applied := head != base
			result, err := db.GetTask(ctx, parent.Record.TaskID)
			if err != nil || result.Record.Status != want || applied != (outcome == task.StatusSucceeded) || (applied && (result.Record.ResultRevision != head || result.Record.RepoRevision != result.Record.ResultRevision)) {
				t.Fatalf("update=%+v err=%v repo edit=%t", result.Record, err, applied)
			}
			api := &taskServer{db: db}
			page, err := api.GetTask(ctx, &controllerv1.GetTaskRequest{TaskId: parent.Record.TaskID})
			if err != nil || len(page.GetSteps()) == 0 || len(page.GetSteps()[0].GetSteps()) != 1 || page.GetSteps()[0].GetSteps()[0].GetStatus() != protoTaskStatus(outcome) {
				t.Fatalf("backup missing from update details: %+v, %v", page, err)
			}
			for range 2 {
				if err := server.processTaskOutboxEvent(ctx, event); err != nil {
					t.Fatal(err)
				}
			}
			var notifications int
			if err := db.SQL().QueryRowContext(ctx, `SELECT count(*) FROM task_outbox WHERE task_id = ? AND event_type = 'image_update_applied'`, check.TaskID).Scan(&notifications); err != nil {
				t.Fatal(err)
			}
			if (applied && notifications != 1) || (!applied && notifications != 0) {
				t.Fatalf("commit applied=%v, notifications=%d", applied, notifications)
			}
			if applied {
				update, names, err := server.persistedImageUpdateApplied(ctx, check)
				if err != nil || update.TaskID != parent.Record.TaskID || len(names) != 1 || names[0] != "api" {
					t.Fatalf("unexpected notification payload: %s, %v, %v", update.TaskID, names, err)
				}
			}
			list, err := api.ListTasks(ctx, nil)
			if err != nil || list.GetTotalCount() != 2 {
				t.Fatalf("backup showed up as a separate task: %+v, %v", list, err)
			}
		})
	}
}
