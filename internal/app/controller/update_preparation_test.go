package controller

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
)

func TestUpdateOwnsRequiredBackup(t *testing.T) {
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
				"app/composia-meta.yaml":    "name: app\nnodes: [main]\ndata_protect:\n  data:\n    - name: db\n      backup:\n        strategy: files.copy\n        include: [./db]\nbackup:\n  data:\n    - name: db\n",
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
			service, err := repo.FindService(cfg.RepoDir, nodes, "app")
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan struct{})
			server := &serviceCommandServer{db: db, cfg: cfg, availableNodeIDs: nodes, taskQueue: newTaskQueueNotifier(), taskResults: newTaskResultNotifier(), startUpdatePreparation: func(run func(context.Context)) {
				go func() {
					defer close(done)
					run(ctx)
				}()
			}}
			requestCtx, cancelRequest := context.WithCancel(ctx)
			applied := false
			updates, err := server.prepareUpdateWithBackups(requestCtx, service, nil, serviceTaskCreateOptions{}, func(context.Context) (*repoWriteResult, error) {
				applied = true
				return &repoWriteResult{CommitID: "updated-image-revision", SyncStatus: "synced"}, nil
			})
			cancelRequest()
			if err != nil || len(updates) != 1 || updates[0].Status != task.StatusRunning {
				t.Fatalf("expected immediate update task before backup completion: %+v, %v", updates, err)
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
			result, err := db.GetTask(ctx, updates[0].TaskID)
			if err != nil || result.Record.Status != want || applied != (outcome == task.StatusSucceeded) || (applied && (result.Record.ResultRevision != "updated-image-revision" || result.Record.RepoRevision != result.Record.ResultRevision)) {
				t.Fatalf("update=%+v err=%v repo edit=%t", result.Record, err, applied)
			}
			api := &taskServer{db: db}
			page, err := api.GetTask(ctx, &controllerv1.GetTaskRequest{TaskId: parent.Record.TaskID})
			if err != nil || len(page.GetSteps()) == 0 || len(page.GetSteps()[0].GetSteps()) != 1 || page.GetSteps()[0].GetSteps()[0].GetStatus() != protoTaskStatus(outcome) {
				t.Fatalf("backup missing from update details: %+v, %v", page, err)
			}
			list, err := api.ListTasks(ctx, nil)
			if err != nil || list.GetTotalCount() != 1 || list.GetTasks()[0].GetTaskId() != parent.Record.TaskID {
				t.Fatalf("backup showed up as a separate task: %+v, %v", list, err)
			}
		})
	}
}
