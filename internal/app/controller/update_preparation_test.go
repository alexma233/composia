package controller

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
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
	if err := db.SyncControllerConfig(ctx, []string{"main", "edge"}, map[string][]string{"app": {"main", "edge"}}); err != nil {
		t.Fatal(err)
	}
	if err := db.RecordHeartbeat(ctx, store.NodeHeartbeat{NodeID: "main", HeartbeatAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	seedAppliedService(t, db, cfg.RepoDir, "app")
	server := newServiceCommandServer(newCatalogWorkspace(db, cfg), nil)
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
	if _, count, err := db.ListOperations(ctx, nil, nil, nil, nil, nil, nil, nil, nil, 1, 10); err != nil || count != 0 {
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
			seedAppliedService(t, db, cfg.RepoDir, "rustic")
			fingerprint := seedAppliedService(t, db, cfg.RepoDir, "app")
			check, err := seedAttempt(ctx, db, task.Attempt{
				Type: task.TypeImageCheck, ServiceName: "app", NodeID: "main", Source: task.SourceSchedule,
				Status: task.StatusSucceeded, CreatedAt: now, FinishedAt: &now, RepoRevision: base,
				Plan: mustTaskParams(t, `{"service_dir":"app","fingerprint":"`+fingerprint+`","image_check_batch_id":"auto","image_names":["api"]}`),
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
			executor := &controllerTaskExecutor{db: db, cfg: cfg, availableNodeIDs: nodes, taskQueue: newTaskQueueNotifier(), catalog: newCatalogWorkspace(db, cfg)}
			requestCtx, cancelRequest := context.WithCancel(ctx)
			err = executor.processTaskOutboxEvent(requestCtx, event)
			cancelRequest()
			if err != nil {
				t.Fatalf("automatic update admission: %v", err)
			}
			if err := executor.advanceUpdatePreparations(ctx); err != nil {
				t.Fatal(err)
			}
			backup, err := db.ClaimNextPendingTaskForNode(ctx, "main", time.Now().UTC(), time.Now().Add(time.Minute))
			if err != nil {
				t.Fatal(err)
			}
			if err := executor.advanceUpdatePreparations(ctx); err != nil {
				t.Fatal(err)
			}
			parent, err := db.GetTask(ctx, backup.ParentTaskID)
			if err != nil || backup.Type != task.TypeBackup || parent.Record.Status != task.StatusRunning || parent.Record.Type != task.TypeUpdate {
				t.Fatalf("expected an update reserved for its linked backup: backup=%+v update=%+v err=%v", backup, parent.Record, err)
			}
			if _, err := db.ClaimNextPendingTaskForNode(ctx, "main", time.Now().UTC(), time.Now().Add(time.Minute)); !errors.Is(err, store.ErrNoPendingTask) {
				t.Fatalf("update was offered before backup completed: %v", err)
			}
			if err := db.UpsertTaskStep(ctx, task.Step{TaskID: backup.TaskID, StepName: task.StepBackup, Status: outcome}); err != nil {
				t.Fatal(err)
			}
			if err := db.CompleteTask(ctx, backup.TaskID, outcome, time.Now().UTC(), ""); err != nil {
				t.Fatal(err)
			}
			if err := executor.advanceUpdatePreparations(ctx); err != nil {
				t.Fatal(err)
			}
			want := task.StatusPending
			if outcome == task.StatusFailed {
				want = task.StatusFailed
			}
			head := mustCurrentRevision(t, cfg.RepoDir)
			applied := head != base
			result, err := db.GetTask(ctx, parent.Record.TaskID)
			if err != nil || result.Record.OriginalRevision != base || result.Record.Status != want || applied != (outcome == task.StatusSucceeded) || (applied && (result.Record.ResultRevision != head || result.Record.RepoRevision != result.Record.ResultRevision)) {
				t.Fatalf("update=%+v err=%v repo edit=%t", result.Record, err, applied)
			}
			api := &taskServer{db: db}
			page, err := api.GetOperation(ctx, &controllerv1.GetOperationRequest{Id: parent.Record.TaskID})
			if err != nil || len(page.Attempts[0].GetSteps()) == 0 || len(page.Attempts[0].GetSteps()[0].GetDelegated().GetSteps()) != 1 || page.Attempts[0].GetSteps()[0].GetDelegated().GetSteps()[0].GetStatus() != protoTaskStatus(outcome) {
				t.Fatalf("backup missing from update details: %+v, %v", page, err)
			}
			var notifications int
			if err := db.SQL().QueryRowContext(ctx, `SELECT count(*) FROM task_outbox WHERE task_id = ? AND event_type = 'image_update_applied'`, check.TaskID).Scan(&notifications); err != nil {
				t.Fatal(err)
			}
			if (applied && notifications != 1) || (!applied && notifications != 0) {
				t.Fatalf("commit applied=%v, notifications=%d", applied, notifications)
			}
			for range 2 {
				if err := executor.processTaskOutboxEvent(ctx, event); err != nil {
					t.Fatal(err)
				}
			}
			if applied {
				update, names, err := executor.persistedImageUpdateApplied(ctx, check)
				if err != nil || update.TaskID != parent.Record.TaskID || len(names) != 1 || names[0] != "api" {
					t.Fatalf("unexpected notification payload: %s, %v, %v", update.TaskID, names, err)
				}
			}
			list, err := api.ListOperations(ctx, nil)
			if err != nil || list.GetTotalCount() != 2 {
				t.Fatalf("backup showed up as a separate task: %+v, %v", list, err)
			}
		})
	}
}

const updateAppMeta = "name: app\nnodes: [main, edge]\ndata_protect:\n  data:\n    - name: db\n      backup: {strategy: files.copy, include: [./db]}\nbackup:\n  data:\n    - name: db\n      schedule: '0 2 * * *'\n" + updateTestImages

func newUpdateFixture(t *testing.T) (*serviceCommandServer, *controllerTaskExecutor) {
	t.Helper()
	ctx := t.Context()
	db := openControllerTestDB(t)
	t.Cleanup(func() { _ = db.Close() })
	cfg := &config.ControllerConfig{RepoDir: t.TempDir(), LogDir: t.TempDir(), Nodes: []config.NodeConfig{{ID: "main"}, {ID: "edge"}}}
	createGitRepoWithContent(t, cfg.RepoDir, map[string]string{
		"app/composia-meta.yaml":    updateAppMeta,
		"app/.env":                  "API_VERSION=1.0.0\n",
		"rustic/composia-meta.yaml": "name: rustic\nnodes: [main, edge]\ninfra:\n  rustic: {compose_service: rustic}\n",
	})
	if err := os.MkdirAll(filepath.Join(cfg.LogDir, "tasks"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := db.SyncControllerConfig(ctx, []string{"main", "edge"}, map[string][]string{"app": {"main", "edge"}, "rustic": {"main", "edge"}}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for _, node := range cfg.Nodes {
		if err := db.RecordHeartbeat(ctx, store.NodeHeartbeat{NodeID: node.ID, HeartbeatAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	seedAppliedService(t, db, cfg.RepoDir, "app")
	seedAppliedService(t, db, cfg.RepoDir, "rustic")
	commands := newServiceCommandServer(newCatalogWorkspace(db, cfg), nil)
	executor := &controllerTaskExecutor{db: db, cfg: cfg, availableNodeIDs: commands.availableNodeIDs, catalog: commands.catalog}
	return commands, executor
}

func TestCatalogSerializesImageAndFileEditsAtSameRevision(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	commands, executor := newUpdateFixture(t)
	api := &repoServer{catalog: commands.catalog}
	base := mustCurrentRevision(t, commands.cfg.RepoDir)
	service, err := repo.FindServiceAtRevision(commands.cfg.RepoDir, base, "app", commands.availableNodeIDs)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := executor.catalog.applyPlannedServiceImageUpdates(ctx, service, []task.ImageUpdate{{ImageName: "api", Tag: "1.2.3"}}, base, "upgrade", false)
		done <- err
	}()
	_, fileErr := api.UpdateRepoFile(ctx, &controllerv1.UpdateRepoFileRequest{BaseRevision: base, Path: "README", Content: "manual edit"})
	imageErr := <-done
	if (imageErr == nil) == (fileErr == nil) {
		t.Fatalf("expected one commit: image=%v, file=%v", imageErr, fileErr)
	}
	if err := errors.Join(imageErr, fileErr); connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "base_revision") {
		t.Fatalf("second edit did not recheck HEAD: %v", err)
	}
	head, err := api.GetRepoHead(ctx, nil)
	if err != nil || !head.GetCleanWorktree() || head.GetHeadRevision() == base {
		t.Fatalf("unexpected worktree after concurrent edits: %+v, %v", head, err)
	}
}

func TestUpdateWorkflowSharedEdit(t *testing.T) {
	t.Parallel()
	for _, outcome := range []string{"success", "failure", "restart", "timeout", "timeout while waiting", "late success"} {
		t.Run(outcome, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			commands, executor := newUpdateFixture(t)
			db := commands.db
			base := mustCurrentRevision(t, commands.cfg.RepoDir)
			result, err := commands.RunServiceAction(ctx, &controllerv1.RunServiceActionRequest{
				ServiceName: "app", Action: controllerv1.ServiceAction_SERVICE_ACTION_UPDATE, BackupBeforeUpdate: boolPtr(true),
				BaseRevision: base, CommitMessage: "upgrade both", ImageUpdates: []*controllerv1.ImageUpdateSelection{{ImageName: "api", TargetTag: "1.1.0"}},
			})
			if err != nil || len(result.GetAttempts()) != 2 || result.GetRepoWrite() != nil {
				t.Fatalf("admit update: %v, %v", result, err)
			}
			advance := func() {
				t.Helper()
				if err := executor.advanceUpdatePreparations(ctx); err != nil {
					t.Fatal(err)
				}
			}
			advance()
			advance()
			first := acceptNodeTask(t, ctx, db, "main")
			if first.Type != task.TypeBackup || first.ParentTaskID != result.Attempts[0].AttemptId {
				t.Fatalf("expected linked backup: %+v", first)
			}
			second, err := db.GetTaskChild(ctx, result.Attempts[1].AttemptId, task.TypeBackup)
			if err != nil || second.Status != task.StatusPending {
				t.Fatalf("second backup: %+v, %v", second, err)
			}
			expire := func(id string) {
				t.Helper()
				if _, err := db.SQL().ExecContext(ctx, "UPDATE tasks SET created_at=? WHERE task_id=?", time.Now().Add(-11*time.Minute).UTC().Format(time.RFC3339), id); err != nil {
					t.Fatal(err)
				}
			}
			if outcome == "timeout while waiting" || outcome == "late success" {
				expire(first.TaskID)
				if outcome == "timeout while waiting" {
					second = acceptNodeTask(t, ctx, db, "edge")
					advance()
					parent, err := db.GetTask(ctx, first.ParentTaskID)
					if err != nil || parent.Record.Status != task.StatusFailed {
						t.Fatalf("lost timeout while waiting for a peer: %+v, %v", parent.Record, err)
					}
				}
			}
			if err := db.CompleteTaskExecution(ctx, first.TaskID, first.ExecutionID, task.StatusSucceeded, time.Now(), ""); err != nil {
				t.Fatal(err)
			}
			advance()
			if got := mustCurrentRevision(t, commands.cfg.RepoDir); got != base {
				t.Fatal("edited Git before the last backup")
			}
			if _, err := db.ClaimNextPendingTaskForNode(ctx, "main", time.Now(), time.Now().Add(time.Minute)); !errors.Is(err, store.ErrNoPendingTask) {
				t.Fatalf("update offered too early: %v", err)
			}
			switch outcome {
			case "timeout while waiting":
				if err := db.CompleteTaskExecution(ctx, second.TaskID, second.ExecutionID, task.StatusSucceeded, time.Now(), ""); err != nil {
					t.Fatal(err)
				}
			case "late success":
				// The unclaimed peer must be canceled even if the worker missed the exact deadline.
			case "restart":
				if err := db.RecoverControllerAttempts(ctx, time.Now()); err != nil {
					t.Fatal(err)
				}
			case "timeout":
				expire(second.TaskID)
			default:
				second = acceptNodeTask(t, ctx, db, "edge")
				status := task.StatusSucceeded
				if outcome == "failure" {
					status = task.StatusFailed
				}
				if err := db.CompleteTaskExecution(ctx, second.TaskID, second.ExecutionID, status, time.Now(), ""); err != nil {
					t.Fatal(err)
				}
			}
			advance()
			advance()
			head := mustCurrentRevision(t, commands.cfg.RepoDir)
			if (head != base) != (outcome == "success") {
				t.Fatalf("unexpected Git change: %s -> %s", base, head)
			}
			if outcome == "success" {
				api := &repoServer{catalog: commands.catalog}
				_, err := api.UpdateRepoFile(ctx, &controllerv1.UpdateRepoFileRequest{BaseRevision: head, Path: "app/.env", Content: "API_VERSION=2.0.0\n"})
				if connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "active task") {
					t.Fatalf("update task exemption leaked into the next edit: %v", err)
				}
			}
			for _, queued := range result.Attempts {
				detail, err := db.GetTask(ctx, queued.AttemptId)
				if err != nil {
					t.Fatal(err)
				}
				r := detail.Record
				if outcome == "success" {
					if r.Status != task.StatusPending || r.ResultRevision != head || r.RepoRevision != head || r.Plan.Preparation != nil || !hasTaskStepStatus(detail.Steps, task.StepPersistRepo, task.StatusSucceeded) {
						t.Fatalf("missing shared commit or leaked plan: %+v", detail)
					}
				} else if r.Status != task.StatusFailed {
					t.Fatalf("unsafe update: %+v", r)
				}
			}
			if outcome == "restart" || outcome == "timeout" || outcome == "late success" {
				if child, err := db.GetTask(ctx, second.TaskID); err != nil || child.Record.Status != task.StatusCancelled {
					t.Fatalf("unstarted backup was not cancelled: %+v, %v", child, err)
				}
			}
		})
	}
}

func TestDigestLookupDoesNotBlockMigration(t *testing.T) {
	commands, executor := newUpdateFixture(t)
	commands.taskQueue = newTaskQueueNotifier()
	executor.taskQueue = commands.taskQueue
	db, cfg := commands.db, commands.cfg
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	meta := strings.Replace(updateAppMeta, "digest_pin: false", "digest_pin: true", 1)
	must(os.WriteFile(filepath.Join(cfg.RepoDir, "app", "composia-meta.yaml"), []byte(meta), 0o600))
	must(os.Mkdir(filepath.Join(cfg.RepoDir, "site"), 0o700))
	must(os.WriteFile(filepath.Join(cfg.RepoDir, "site", "composia-meta.yaml"), []byte("name: site\nnodes: [main]\n"), 0o600))
	runGit(t, cfg.RepoDir, "add", ".")
	runGit(t, cfg.RepoDir, "commit", "-m", "enable digest pinning and add site")
	must(refreshDeclaredServices(ctx, db, cfg, commands.availableNodeIDs))
	seedAppliedService(t, db, cfg.RepoDir, "site")
	seedAppliedService(t, db, cfg.RepoDir, "app")

	bin := t.TempDir()
	started := filepath.Join(bin, "started")
	must(os.WriteFile(filepath.Join(bin, "docker"), []byte("#!/bin/sh\n: > \"$LOOKUP_STARTED\"\nexec sleep 60\n"), 0o700)) //nolint:gosec // The fake Docker CLI must be executable.
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("LOOKUP_STARTED", started)
	_, err := commands.RunServiceAction(ctx, &controllerv1.RunServiceActionRequest{
		ServiceName: "app", NodeIds: []string{"edge"}, Action: controllerv1.ServiceAction_SERVICE_ACTION_UPDATE,
		BackupBeforeUpdate: boolPtr(true), BaseRevision: mustCurrentRevision(t, cfg.RepoDir), CommitMessage: "upgrade",
		ImageUpdates: []*controllerv1.ImageUpdateSelection{{ImageName: "api", TargetTag: "1.1.0"}},
	})
	must(err)
	must(executor.advanceUpdatePreparations(ctx))
	child := acceptNodeTask(t, ctx, db, "edge")
	must(db.CompleteTaskExecution(ctx, child.TaskID, child.ExecutionID, task.StatusSucceeded, time.Now(), ""))

	var worker sync.WaitGroup
	worker.Go(func() { runControllerTasks(ctx, func() *controllerTaskExecutor { return executor }) })
	defer func() { cancel(); worker.Wait() }()
	for {
		if _, err := os.Stat(started); err == nil {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("digest lookup did not start")
		case <-time.After(10 * time.Millisecond):
		}
	}
	if !executor.catalog.worktree.TryLock() {
		t.Fatal("digest lookup holds the repository lock")
	}
	executor.catalog.worktree.Unlock()
	wake := executor.taskQueue.Subscribe()
	defer executor.taskQueue.Unsubscribe(wake)
	migration, err := commands.MigrateService(ctx, &controllerv1.MigrateServiceRequest{ServiceName: "site", SourceNodeId: "main", TargetNodeId: "edge"})
	must(err)
	for {
		select {
		case <-ctx.Done():
			t.Fatal("migration stalled behind an unrelated digest lookup")
		case <-wake:
			children, err := db.ListTaskChildren(ctx, migration.AttemptId)
			must(err)
			if len(children) == 1 && children[0].Type == task.TypeMigrate {
				return
			}
		}
	}
}

func TestUpdateOperationIsolatesRequiredBackups(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	commands, executor := newUpdateFixture(t)
	db := commands.db
	now := time.Now().UTC()
	result, err := commands.RunServiceAction(ctx, &controllerv1.RunServiceActionRequest{ServiceName: "app", Action: controllerv1.ServiceAction_SERVICE_ACTION_UPDATE, BackupBeforeUpdate: boolPtr(true)})
	if err != nil {
		t.Fatal(err)
	}
	if err := executor.advanceUpdatePreparations(ctx); err != nil {
		t.Fatal(err)
	}
	for _, update := range result.Attempts {
		child, err := db.GetTaskChild(ctx, update.AttemptId, task.TypeBackup)
		if err != nil {
			t.Fatal(err)
		}
		status, reason := task.StatusSucceeded, ""
		if child.NodeID == "edge" {
			status, reason = task.StatusFailed, "backup unavailable"
		}
		if err := db.CompleteTask(ctx, child.TaskID, status, now, reason); err != nil {
			t.Fatal(err)
		}
		if err := executor.advanceUpdatePreparations(ctx); err != nil {
			t.Fatal(err)
		}
		if child.NodeID == "main" {
			main, err := db.GetTask(ctx, update.AttemptId)
			if err != nil || main.Record.Status != task.StatusPending {
				t.Fatalf("unrelated backup blocked main: %+v, %v", main.Record, err)
			}
		}
	}
	attempts, err := db.OperationAttempts(ctx, result.Attempts[0].OperationId, 0)
	if err != nil || len(attempts) != 2 || attempts[0].Status != task.StatusPending || attempts[1].Status != task.StatusFailed || !strings.Contains(attempts[1].ErrorSummary, "backup unavailable") {
		t.Fatalf("independent preparation failed: %v", err)
	}
	if err := db.CompleteTask(ctx, attempts[0].TaskID, task.StatusSucceeded, now, ""); err != nil {
		t.Fatal(err)
	}
	var outcomes int
	if err := db.SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM task_outbox WHERE outcome_key IS NOT NULL`).Scan(&outcomes); err != nil || outcomes != 1 {
		t.Fatalf("expected one parent notification, got %d: %v", outcomes, err)
	}
	if err := runScheduledTasksPass(ctx, commands.catalog, nil, time.Date(2026, 1, 1, 2, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	scheduled, count, err := db.ListOperations(ctx, nil, nil, nil, []string{string(task.TypeBackup)}, nil, nil, nil, nil, 1, 10)
	if err != nil || count != 1 || scheduled[0].Total != 2 {
		t.Fatalf("scheduled backup split across operations: %+v, %v", scheduled, err)
	}
}
