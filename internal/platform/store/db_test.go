package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"forgejo.alexma.top/alexma233/composia/internal/core/task"
)

func TestListDeclaredServicesAppliesCursorAndFilter(t *testing.T) {
	t.Parallel()

	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(stateDir, 0o750); err != nil {
		t.Fatalf("create state dir: %v", err)
	}

	db, err := Open(stateDir)
	if err != nil {
		t.Fatalf("open sqlite db: %v", err)
	}
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := syncDeclaredServicesForTests(ctx, db, "alpha", "bravo", "charlie"); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}

	if _, err := db.sql.ExecContext(ctx, `UPDATE service_instances SET runtime_status = 'running', updated_at = ? WHERE service_name IN ('alpha', 'charlie')`, time.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatalf("update running services: %v", err)
	}
	if _, err := db.sql.ExecContext(ctx, `UPDATE service_instances SET runtime_status = 'stopped', updated_at = ? WHERE service_name = 'bravo'`, time.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatalf("update stopped service: %v", err)
	}

	services, totalCount, err := db.ListDeclaredServices(ctx, "", 1, 2)
	if err != nil {
		t.Fatalf("list declared services page 1: %v", err)
	}
	if len(services) != 2 || services[0].Name != "alpha" || services[1].Name != "bravo" {
		t.Fatalf("unexpected first page: %+v", services)
	}
	if totalCount != 3 {
		t.Fatalf("expected total count 3, got %d", totalCount)
	}

	services, _, err = db.ListDeclaredServices(ctx, "running", 1, 10)
	if err != nil {
		t.Fatalf("list filtered services: %v", err)
	}
	if len(services) != 2 || services[0].Name != "alpha" || services[1].Name != "charlie" {
		t.Fatalf("unexpected filtered services: %+v", services)
	}
}

func TestServiceSummaryUsesDeclaredInstancesOnly(t *testing.T) {
	db := openTestDB(t)
	defer func() { _ = db.Close() }()
	ctx := t.Context()
	for _, tc := range []struct {
		nodes        []string
		status, want string
		running      uint64
	}{
		{[]string{"a", "b"}, ServiceRuntimeStopped, ServiceRuntimeUnknown, 0},
		{[]string{"a", "b"}, ServiceRuntimeError, ServiceRuntimeError, 0},
		{[]string{"a"}, ServiceRuntimeError, ServiceRuntimeRunning, 1},
	} {
		if err := db.SyncDeclaredServices(ctx, map[string][]string{"app": tc.nodes}); err != nil {
			t.Fatal(err)
		}
		for node, status := range map[string]string{"a": ServiceRuntimeRunning, "b": tc.status} {
			if err := db.UpdateServiceInstanceRuntimeStatus(ctx, "app", node, status, time.Now()); err != nil {
				t.Fatal(err)
			}
		}
		snapshot, err := db.GetServiceSnapshot(ctx, "app")
		if err != nil || snapshot.RuntimeStatus != tc.want || snapshot.InstanceCount != 2 || int(snapshot.TargetNodeCount) != len(tc.nodes) {
			t.Fatalf("snapshot %+v %v", snapshot, err)
		}
		if total, running, err := db.ServiceCounts(ctx); err != nil || total != 1 || running != tc.running {
			t.Fatalf("counts: %d/%d %v", running, total, err)
		}
	}
}

func TestUpdateServiceInstanceRuntimeStatusValidatesAndPersists(t *testing.T) {
	t.Parallel()

	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(stateDir, 0o750); err != nil {
		t.Fatalf("create state dir: %v", err)
	}

	db, err := Open(stateDir)
	if err != nil {
		t.Fatalf("open sqlite db: %v", err)
	}
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := syncDeclaredServicesForTests(ctx, db, "alpha"); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
	reportedAt := time.Date(2026, 4, 5, 10, 0, 0, 0, time.UTC)
	if err := db.UpdateServiceInstanceRuntimeStatus(ctx, "alpha", "main", ServiceRuntimeRunning, reportedAt); err != nil {
		t.Fatalf("update service instance runtime status: %v", err)
	}

	snapshot, err := db.GetServiceSnapshot(ctx, "alpha")
	if err != nil {
		t.Fatalf("get service snapshot: %v", err)
	}
	if snapshot.RuntimeStatus != ServiceRuntimeRunning {
		t.Fatalf("expected runtime status running, got %q", snapshot.RuntimeStatus)
	}
	instance, err := db.GetServiceInstanceSnapshot(ctx, "alpha", "main")
	if err != nil {
		t.Fatalf("get service instance snapshot: %v", err)
	}
	if instance.UpdatedAt != reportedAt.Format(time.RFC3339) {
		t.Fatalf("expected instance updated_at %q, got %q", reportedAt.Format(time.RFC3339), instance.UpdatedAt)
	}

	if err := db.UpdateServiceInstanceRuntimeStatus(ctx, "alpha", "main", "broken", reportedAt); err == nil {
		t.Fatalf("expected invalid runtime status error")
	}
}

func TestServiceImageUpdateChecksRoundTrip(t *testing.T) {
	t.Parallel()

	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(stateDir, 0o750); err != nil {
		t.Fatalf("create state dir: %v", err)
	}
	db, err := Open(stateDir)
	if err != nil {
		t.Fatalf("open sqlite db: %v", err)
	}
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	if err := db.SyncDeclaredServices(ctx, map[string][]string{"app": {"main"}}); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
	checkedAt := time.Date(2026, 5, 8, 4, 0, 0, 0, time.UTC)
	if err := db.UpsertServiceImageUpdateChecks(ctx, []ServiceImageUpdateCheck{{
		ServiceName:       "app",
		NodeID:            "main",
		ImageName:         "api",
		ImageRef:          "ghcr.io/example/api",
		PolicyType:        "semver",
		CurrentValue:      "1.2.3@sha256:old",
		CurrentTag:        "1.2.3",
		CurrentDigest:     "sha256:old",
		CandidateTag:      "1.3.0",
		CandidateDigest:   "sha256:new",
		CandidateTagsJSON: `["1.3.0"]`,
		UpdateAvailable:   true,
		CheckStatus:       ImageCheckStatusOK,
		CheckedAt:         checkedAt,
	}}); err != nil {
		t.Fatalf("upsert image update checks: %v", err)
	}

	checks, err := db.LatestServiceImageUpdateChecks(ctx, "app", "main")
	if err != nil {
		t.Fatalf("latest image update checks: %v", err)
	}
	if len(checks) != 1 {
		t.Fatalf("expected 1 check, got %+v", checks)
	}
	check := checks[0]
	if !check.UpdateAvailable || check.CandidateTag != "1.3.0" || check.CandidateTagsJSON != `["1.3.0"]` {
		t.Fatalf("unexpected check: %+v", check)
	}
}

func TestNodeCountsAndMarkOfflineNodesBefore(t *testing.T) {
	t.Parallel()

	db := openTestDB(t)
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := db.SyncConfiguredNodes(ctx, []string{"main", "worker"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	if err := db.RecordHeartbeat(ctx, NodeHeartbeat{NodeID: "main", HeartbeatAt: time.Date(2026, 5, 31, 4, 5, 0, 0, time.UTC), AgentVersion: "1.0.0"}); err != nil {
		t.Fatalf("record main heartbeat: %v", err)
	}
	if err := db.RecordHeartbeat(ctx, NodeHeartbeat{NodeID: "worker", HeartbeatAt: time.Date(2026, 5, 31, 4, 0, 0, 0, time.UTC), AgentVersion: "1.0.0"}); err != nil {
		t.Fatalf("record worker heartbeat: %v", err)
	}

	configured, online, err := db.NodeCounts(ctx)
	if err != nil {
		t.Fatalf("node counts: %v", err)
	}
	if configured != 2 || online != 2 {
		t.Fatalf("counts before offline = configured:%d online:%d", configured, online)
	}

	if err := db.MarkOfflineNodesBefore(ctx, time.Date(2026, 5, 31, 4, 3, 0, 0, time.UTC)); err != nil {
		t.Fatalf("mark offline nodes: %v", err)
	}
	configured, online, err = db.NodeCounts(ctx)
	if err != nil {
		t.Fatalf("node counts after offline: %v", err)
	}
	if configured != 2 || online != 1 {
		t.Fatalf("counts after offline = configured:%d online:%d", configured, online)
	}
}

func TestServiceCounts(t *testing.T) {
	t.Parallel()

	db := openTestDB(t)
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := syncDeclaredServicesForTests(ctx, db, "alpha", "bravo"); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
	if err := db.UpdateServiceInstanceRuntimeStatus(ctx, "alpha", "main", ServiceRuntimeRunning, time.Date(2026, 5, 31, 4, 5, 0, 0, time.UTC)); err != nil {
		t.Fatalf("update alpha status: %v", err)
	}

	total, running, err := db.ServiceCounts(ctx)
	if err != nil {
		t.Fatalf("service counts: %v", err)
	}
	if total != 2 || running != 1 {
		t.Fatalf("service counts = total:%d running:%d", total, running)
	}
}

func TestMigrationDeletesBackupsForDroppedTaskTypesAndChecksForeignKeys(t *testing.T) {
	t.Parallel()

	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(stateDir, 0o750); err != nil {
		t.Fatalf("create state dir: %v", err)
	}
	rawDB, err := sql.Open("sqlite", filepath.Join(stateDir, DatabaseFileName))
	if err != nil {
		t.Fatalf("open raw sqlite db: %v", err)
	}
	ctx := context.Background()
	statements := []string{
		sqliteForeignKeysOn,
		`CREATE TABLE nodes (node_id TEXT PRIMARY KEY, is_configured INTEGER NOT NULL, is_online INTEGER NOT NULL, last_heartbeat TEXT, agent_version TEXT, docker_server_version TEXT, disk_total_bytes INTEGER, disk_free_bytes INTEGER);`,
		`CREATE TABLE services (service_name TEXT PRIMARY KEY, is_declared INTEGER NOT NULL, runtime_status TEXT NOT NULL, last_task_id TEXT, updated_at TEXT NOT NULL, FOREIGN KEY (last_task_id) REFERENCES tasks(task_id));`,
		`CREATE TABLE service_instances (service_name TEXT NOT NULL, node_id TEXT NOT NULL, is_declared INTEGER NOT NULL, runtime_status TEXT NOT NULL, last_task_id TEXT, updated_at TEXT NOT NULL, pending_deploy_revision TEXT, PRIMARY KEY (service_name, node_id), FOREIGN KEY (service_name) REFERENCES services(service_name), FOREIGN KEY (node_id) REFERENCES nodes(node_id), FOREIGN KEY (last_task_id) REFERENCES tasks(task_id));`,
		`CREATE TABLE tasks (task_id TEXT PRIMARY KEY, type TEXT NOT NULL, source TEXT NOT NULL, triggered_by TEXT, service_name TEXT, node_id TEXT, status TEXT NOT NULL, params_json TEXT, log_path TEXT, repo_revision TEXT, result_revision TEXT, attempt_of_task_id TEXT, created_at TEXT NOT NULL, started_at TEXT, finished_at TEXT, error_summary TEXT, FOREIGN KEY (service_name) REFERENCES services(service_name), FOREIGN KEY (node_id) REFERENCES nodes(node_id), FOREIGN KEY (service_name, node_id) REFERENCES service_instances(service_name, node_id), FOREIGN KEY (attempt_of_task_id) REFERENCES tasks(task_id));`,
		`CREATE TABLE task_steps (task_id TEXT NOT NULL, step_name TEXT NOT NULL, status TEXT NOT NULL, started_at TEXT, finished_at TEXT, PRIMARY KEY (task_id, step_name), FOREIGN KEY (task_id) REFERENCES tasks(task_id));`,
		`CREATE TABLE backups (backup_id TEXT PRIMARY KEY, task_id TEXT NOT NULL, service_name TEXT NOT NULL, node_id TEXT NOT NULL, data_name TEXT NOT NULL, status TEXT NOT NULL, started_at TEXT NOT NULL, finished_at TEXT, artifact_ref TEXT, error_summary TEXT, FOREIGN KEY (task_id) REFERENCES tasks(task_id), FOREIGN KEY (service_name) REFERENCES services(service_name), FOREIGN KEY (service_name, node_id) REFERENCES service_instances(service_name, node_id), FOREIGN KEY (node_id) REFERENCES nodes(node_id));`,
		`CREATE TABLE repo_state (singleton_id INTEGER PRIMARY KEY CHECK (singleton_id = 1), sync_status TEXT NOT NULL, last_sync_error TEXT, last_successful_pull_at TEXT);`,
		`INSERT INTO nodes (node_id, is_configured, is_online) VALUES ('main', 1, 1);`,
		`INSERT INTO services (service_name, is_declared, runtime_status, updated_at) VALUES ('alpha', 1, 'running', '2026-01-01T00:00:00Z');`,
		`INSERT INTO service_instances (service_name, node_id, is_declared, runtime_status, updated_at) VALUES ('alpha', 'main', 1, 'running', '2026-01-01T00:00:00Z');`,
		`INSERT INTO tasks (task_id, type, source, service_name, node_id, status, created_at) VALUES ('valid-task', 'backup', 'system', 'alpha', 'main', 'succeeded', '2026-01-01T00:00:00Z');`,
		`INSERT INTO tasks (task_id, type, source, service_name, node_id, status, created_at) VALUES ('bad-task', 'old_type', 'system', 'alpha', 'main', 'succeeded', '2026-01-01T00:00:00Z');`,
		`INSERT INTO backups (backup_id, task_id, service_name, node_id, data_name, status, started_at) VALUES ('valid-backup', 'valid-task', 'alpha', 'main', 'data', 'succeeded', '2026-01-01T00:00:00Z');`,
		`INSERT INTO backups (backup_id, task_id, service_name, node_id, data_name, status, started_at) VALUES ('bad-backup', 'bad-task', 'alpha', 'main', 'data', 'succeeded', '2026-01-01T00:00:00Z');`,
		`PRAGMA user_version = 6;`,
	}
	for _, statement := range statements {
		if _, err := rawDB.ExecContext(ctx, statement); err != nil {
			t.Fatalf("execute fixture statement %q: %v", statement, err)
		}
	}
	if err := rawDB.Close(); err != nil {
		t.Fatalf("close raw sqlite db: %v", err)
	}

	db, err := Open(stateDir)
	if err != nil {
		t.Fatalf("migrate sqlite db: %v", err)
	}
	defer func() { _ = db.Close() }()

	var backupCount int
	if err := db.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM backups WHERE task_id = 'bad-task'`).Scan(&backupCount); err != nil {
		t.Fatalf("count bad backups: %v", err)
	}
	if backupCount != 0 {
		t.Fatalf("expected bad backup to be deleted, got %d", backupCount)
	}
	if err := checkSQLiteForeignKeys(ctx, db.sql); err != nil {
		t.Fatalf("foreign key check failed: %v", err)
	}
}

func TestMigrationDeletesOrphanedBackupTaskReferencesFromV7AndV8Plus(t *testing.T) {
	t.Parallel()

	for _, version := range []int{7, 8, 11} {
		t.Run(fmt.Sprintf("v%d", version), func(t *testing.T) {
			t.Parallel()

			stateDir := seedDBWithOrphanedBackupAtVersion(t, version)
			db, err := Open(stateDir)
			if err != nil {
				t.Fatalf("migrate sqlite db: %v", err)
			}
			defer func() { _ = db.Close() }()

			ctx := context.Background()
			var orphanCount int
			if err := db.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM backups WHERE task_id = 'missing-task'`).Scan(&orphanCount); err != nil {
				t.Fatalf("count orphaned backups: %v", err)
			}
			if orphanCount != 0 {
				t.Fatalf("expected orphaned backup to be deleted, got %d", orphanCount)
			}
			var validCount int
			if err := db.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM backups WHERE backup_id = 'valid-backup'`).Scan(&validCount); err != nil {
				t.Fatalf("count valid backups: %v", err)
			}
			if validCount != 1 {
				t.Fatalf("expected valid backup to survive, got %d", validCount)
			}
			if err := checkSQLiteForeignKeys(ctx, db.sql); err != nil {
				t.Fatalf("foreign key check failed: %v", err)
			}
		})
	}
}

func seedDBWithOrphanedBackupAtVersion(t *testing.T, version int) string {
	t.Helper()

	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(stateDir, 0o750); err != nil {
		t.Fatalf("create state dir: %v", err)
	}
	db, err := Open(stateDir)
	if err != nil {
		t.Fatalf("open seed sqlite db: %v", err)
	}
	ctx := context.Background()
	if err := db.SyncConfiguredNodes(ctx, []string{storeTestMainNodeID}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	if err := db.SyncDeclaredServices(ctx, map[string][]string{"alpha": {storeTestMainNodeID}}); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
	createdAt := time.Date(2026, 4, 4, 12, 0, 0, 0, time.UTC)
	if _, err := seedAttempt(ctx, db, task.Attempt{TaskID: "valid-task", Type: task.TypeBackup, Source: task.SourceSystem, ServiceName: "alpha", NodeID: storeTestMainNodeID, Status: task.StatusSucceeded, CreatedAt: createdAt}); err != nil {
		t.Fatalf("create valid task: %v", err)
	}
	if err := db.UpsertBackupRecord(ctx, BackupDetail{BackupID: "valid-backup", TaskID: "valid-task", ServiceName: "alpha", NodeID: storeTestMainNodeID, DataName: "data", Status: "succeeded", StartedAt: createdAt.Format(time.RFC3339)}); err != nil {
		t.Fatalf("insert valid backup: %v", err)
	}
	restoreV19ExecutionColumns(t, db)
	if err := db.Close(); err != nil {
		t.Fatalf("close seed sqlite db: %v", err)
	}

	rawDB, err := sql.Open("sqlite", filepath.Join(stateDir, DatabaseFileName))
	if err != nil {
		t.Fatalf("open raw sqlite db: %v", err)
	}
	defer func() { _ = rawDB.Close() }()
	for _, statement := range []string{
		`PRAGMA foreign_keys = OFF;`,
		`INSERT INTO backups (backup_id, task_id, service_name, node_id, data_name, status, started_at) VALUES ('orphan-backup', 'missing-task', 'alpha', 'main', 'data', 'succeeded', '2026-04-04T12:05:00Z');`,
		fmt.Sprintf(`PRAGMA user_version = %d;`, version),
		sqliteForeignKeysOn,
	} {
		if _, err := rawDB.ExecContext(ctx, statement); err != nil {
			t.Fatalf("execute fixture statement %q: %v", statement, err)
		}
	}
	return stateDir
}

func TestRepoSyncStateRoundTrip(t *testing.T) {
	t.Parallel()

	db := openTestDB(t)
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	state, err := db.GetRepoSyncState(ctx)
	if err != nil {
		t.Fatalf("get initial repo sync state: %v", err)
	}
	if state != (RepoSyncState{}) {
		t.Fatalf("expected empty initial repo state, got %+v", state)
	}

	if err := db.UpsertRepoSyncState(ctx, RepoSyncState{LastSyncError: "pull failed"}); err != nil {
		t.Fatalf("upsert repo sync state: %v", err)
	}
	state, err = db.GetRepoSyncState(ctx)
	if err != nil {
		t.Fatalf("get repo sync state: %v", err)
	}
	if state.SyncStatus != RepoSyncStatusUnknown || state.LastSyncError != "pull failed" {
		t.Fatalf("unexpected defaulted repo state: %+v", state)
	}

	if err := db.UpsertRepoSyncState(ctx, RepoSyncState{SyncStatus: RepoSyncStatusSynced, LastSuccessfulPullAt: "2026-05-31T04:05:00Z"}); err != nil {
		t.Fatalf("upsert synced repo state: %v", err)
	}
	state, err = db.GetRepoSyncState(ctx)
	if err != nil {
		t.Fatalf("get synced repo state: %v", err)
	}
	if state.SyncStatus != RepoSyncStatusSynced || state.LastSyncError != "" || state.LastSuccessfulPullAt != "2026-05-31T04:05:00Z" {
		t.Fatalf("unexpected synced repo state: %+v", state)
	}
}

func TestDockerStatsRoundTrip(t *testing.T) {
	t.Parallel()

	db := openTestDB(t)
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	reportedAt := time.Date(2026, 5, 31, 4, 5, 0, 0, time.UTC)
	if err := db.RecordDockerStats(ctx, DockerStats{
		NodeID:              "main",
		ContainersTotal:     5,
		ContainersRunning:   3,
		ContainersStopped:   2,
		ContainersPaused:    1,
		Images:              9,
		Networks:            4,
		Volumes:             7,
		VolumesSizeBytes:    1024,
		DisksUsageBytes:     2048,
		DockerServerVersion: "27.0.0",
		ReportedAt:          reportedAt,
	}); err != nil {
		t.Fatalf("record docker stats: %v", err)
	}

	stats, err := db.GetNodeDockerStats(ctx, "main")
	if err != nil {
		t.Fatalf("get docker stats: %v", err)
	}
	if stats.NodeID != "main" || stats.ContainersRunning != 3 || stats.VolumesSizeBytes != 1024 || !stats.ReportedAt.Equal(reportedAt) {
		t.Fatalf("unexpected docker stats: %+v", stats)
	}

	missing, err := db.GetNodeDockerStats(ctx, "missing")
	if err != nil {
		t.Fatalf("get missing docker stats: %v", err)
	}
	if missing != (DockerStats{}) {
		t.Fatalf("expected empty missing docker stats, got %+v", missing)
	}
}

func TestDBPathAndSQLAccessors(t *testing.T) {
	t.Parallel()

	db := openTestDB(t)
	defer func() { _ = db.Close() }()
	if db.Path() == "" {
		t.Fatalf("expected db path")
	}
	if db.SQL() == nil {
		t.Fatalf("expected sql handle")
	}
}

func TestListServiceInstances(t *testing.T) {
	t.Parallel()

	db := openTestDB(t)
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := db.SyncConfiguredNodes(ctx, []string{"main", "edge"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	if err := db.SyncDeclaredServices(ctx, map[string][]string{"app": {"main", "edge"}}); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
	instances, err := db.ListServiceInstances(ctx, "app")
	if err != nil {
		t.Fatalf("list service instances: %v", err)
	}
	if len(instances) != 2 || instances[0].NodeID != "edge" || instances[1].NodeID != "main" {
		t.Fatalf("unexpected instances: %+v", instances)
	}
}

func TestListAndGetNodeSnapshots(t *testing.T) {
	t.Parallel()

	db := openTestDB(t)
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := db.SyncConfiguredNodes(ctx, []string{"main", "edge"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	heartbeatAt := time.Date(2026, 5, 31, 4, 5, 0, 0, time.UTC)
	if err := db.RecordHeartbeat(ctx, NodeHeartbeat{NodeID: "main", HeartbeatAt: heartbeatAt}); err != nil {
		t.Fatalf("record heartbeat: %v", err)
	}
	nodes, err := db.ListNodeSnapshots(ctx)
	if err != nil {
		t.Fatalf("list node snapshots: %v", err)
	}
	if len(nodes) != 2 || nodes[0].NodeID != "edge" || nodes[1].NodeID != "main" || !nodes[1].IsOnline {
		t.Fatalf("unexpected nodes: %+v", nodes)
	}
	main, err := db.GetNodeSnapshot(ctx, "main")
	if err != nil {
		t.Fatalf("get main node: %v", err)
	}
	if main.LastHeartbeat != heartbeatAt.Format(time.RFC3339) {
		t.Fatalf("heartbeat = %q", main.LastHeartbeat)
	}
	if _, err := db.GetNodeSnapshot(ctx, "missing"); err == nil {
		t.Fatalf("expected missing node error")
	}
}

func TestUpsertServiceImageStates(t *testing.T) {
	t.Parallel()

	db := openTestDB(t)
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	if err := db.SyncDeclaredServices(ctx, map[string][]string{"app": {"main"}}); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
	checkedAt := time.Date(2026, 5, 31, 4, 5, 0, 0, time.UTC)
	if err := db.UpsertServiceImageStates(ctx, []ServiceImageState{{ServiceName: "app", NodeID: "main", ComposeService: "web", ImageRef: "ghcr.io/example/app:1", LocalDigest: "sha256:old", RemoteDigest: "sha256:new", LocalDigestObserved: true, RemoteDigestObserved: true, CheckedAt: checkedAt}}); err != nil {
		t.Fatalf("upsert image state: %v", err)
	}
	row := db.sql.QueryRowContext(ctx, `SELECT update_available, check_status, checked_at FROM service_image_states WHERE service_name = 'app' AND node_id = 'main'`)
	var updateAvailable bool
	var checkStatus string
	var rawCheckedAt string
	if err := row.Scan(&updateAvailable, &checkStatus, &rawCheckedAt); err != nil {
		t.Fatalf("scan image state: %v", err)
	}
	if !updateAvailable || checkStatus != ImageCheckStatusUnknown || rawCheckedAt != checkedAt.Format(time.RFC3339) {
		t.Fatalf("unexpected image state update_available=%v status=%q checked_at=%q", updateAvailable, checkStatus, rawCheckedAt)
	}
	if err := db.UpsertServiceImageStates(ctx, []ServiceImageState{{ServiceName: "app", NodeID: "main", ComposeService: "web", ImageRef: "ghcr.io/example/app:1", LocalDigest: "sha256:old", RemoteDigest: "sha256:newer", RemoteDigestObserved: true, CheckStatus: ImageCheckStatusOK, CheckedAt: checkedAt.Add(time.Minute)}}); err != nil {
		t.Fatalf("upsert remote-only image state: %v", err)
	}
	row = db.sql.QueryRowContext(ctx, `SELECT local_digest, remote_digest, update_available, check_status FROM service_image_states WHERE service_name = 'app' AND node_id = 'main'`)
	var localDigest string
	var remoteDigest string
	if err := row.Scan(&localDigest, &remoteDigest, &updateAvailable, &checkStatus); err != nil {
		t.Fatalf("scan updated image state: %v", err)
	}
	if localDigest != "sha256:old" || remoteDigest != "sha256:newer" || !updateAvailable || checkStatus != ImageCheckStatusOK {
		t.Fatalf("unexpected updated image state local=%q remote=%q available=%v status=%q", localDigest, remoteDigest, updateAvailable, checkStatus)
	}
	states, err := db.ListServiceImageStates(ctx, "app")
	if err != nil {
		t.Fatalf("list service image states: %v", err)
	}
	if len(states) != 1 || states[0].LocalDigest != "sha256:old" || states[0].RemoteDigest != "sha256:newer" {
		t.Fatalf("unexpected listed image states: %+v", states)
	}
}

func TestImageCheckBatchSucceededRequiresEveryTargetNode(t *testing.T) {
	t.Parallel()
	db := openTestDB(t)
	defer func() { _ = db.Close() }()
	ctx := context.Background()
	if err := db.SyncConfiguredNodes(ctx, []string{"main", "edge"}); err != nil {
		t.Fatal(err)
	}
	if err := db.SyncDeclaredServices(ctx, map[string][]string{"app": {"main", "edge"}}); err != nil {
		t.Fatal(err)
	}
	params := task.Plan{ImageCheckBatchID: "batch-1"}
	for _, nodeID := range []string{"main", "edge"} {
		if _, err := seedAttempt(ctx, db, task.Attempt{TaskID: "check-" + nodeID, Type: task.TypeImageCheck, Source: task.SourceSchedule, ServiceName: "app", NodeID: nodeID, Plan: params}); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.CompleteTask(ctx, "check-main", task.StatusSucceeded, time.Now().UTC(), ""); err != nil {
		t.Fatal(err)
	}
	batch, err := db.ImageCheckBatch(ctx, "app", "batch-1", []string{"main", "edge"})
	if err != nil || batch.Complete {
		t.Fatalf("batch completed before every node succeeded: complete=%v err=%v", batch.Complete, err)
	}
	if err := db.CompleteTask(ctx, "check-edge", task.StatusSucceeded, time.Now().UTC(), ""); err != nil {
		t.Fatal(err)
	}
	batch, err = db.ImageCheckBatch(ctx, "app", "batch-1", []string{"main", "edge"})
	if err != nil || !batch.Complete || batch.Failed || batch.RepoRevision != "" || batch.CoordinatorTaskID != "check-main" || batch.StartedAt.IsZero() || batch.FinishedAt.IsZero() {
		t.Fatalf("unexpected completed batch: batch=%+v err=%v", batch, err)
	}
}

func TestImageCheckBatchUsesLatestTaskPerNode(t *testing.T) {
	t.Parallel()
	db := openTestDB(t)
	defer func() { _ = db.Close() }()
	ctx := context.Background()
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatal(err)
	}
	if err := db.SyncDeclaredServices(ctx, map[string][]string{"app": {"main"}}); err != nil {
		t.Fatal(err)
	}
	params := task.Plan{ImageCheckBatchID: "batch-1"}
	if _, err := seedAttempt(ctx, db, task.Attempt{
		TaskID: "check-old", Type: task.TypeImageCheck, Source: task.SourceSchedule,
		ServiceName: "app", NodeID: "main", Plan: params,
		CreatedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.CompleteTask(ctx, "check-old", task.StatusSucceeded, time.Date(2026, 1, 1, 0, 1, 0, 0, time.UTC), ""); err != nil {
		t.Fatal(err)
	}
	if _, err := seedAttempt(ctx, db, task.Attempt{
		TaskID: "check-new", Type: task.TypeImageCheck, Source: task.SourceSchedule,
		ServiceName: "app", NodeID: "main", Plan: params,
		CreatedAt: time.Date(2026, 1, 1, 0, 2, 0, 0, time.UTC),
	}); err != nil {
		t.Fatal(err)
	}

	batch, err := db.ImageCheckBatch(ctx, "app", "batch-1", []string{"main"})
	if err != nil {
		t.Fatal(err)
	}
	if batch.Complete || batch.Failed || batch.CoordinatorTaskID != "" {
		t.Fatalf("expected latest pending task to keep batch incomplete: %+v", batch)
	}
}

func TestImageCheckRetryCannotAutoApplyAnotherBatch(t *testing.T) {
	t.Parallel()
	db := openTestDB(t)
	defer func() { _ = db.Close() }()
	ctx := t.Context()
	nodes := []string{"main", "edge"}
	if err := db.SyncControllerConfig(ctx, nodes, map[string][]string{"app": nodes}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	original := task.Plan{ImageCheckBatchID: "original"}
	check := func(node string, params task.Plan, round uint32, status task.Status) {
		t.Helper()
		if _, err := seedAttempt(ctx, db, task.Attempt{ServiceName: "app", NodeID: node, Type: task.TypeImageCheck, Source: task.SourceCLI, Plan: params, Round: round, Status: status, CreatedAt: now, FinishedAt: &now}); err != nil {
			t.Fatal(err)
		}
	}
	check("main", original, 1, task.StatusSucceeded)
	check("edge", original, 1, task.StatusFailed)
	check("main", task.Plan{ImageCheckBatchID: "newer"}, 1, task.StatusSucceeded)
	check("edge", original, 2, task.StatusSucceeded)
	batch, err := db.ImageCheckBatch(ctx, "app", "original", nodes)
	if err != nil || !batch.Complete || !batch.Superseded {
		t.Fatalf("stale completed batch: %+v, %v", batch, err)
	}
	if _, err := seedAttempt(ctx, db, task.Attempt{ServiceName: "app", NodeID: "main", Type: task.TypeUpdate, Source: task.SourceCLI, Plan: original, DedupeKey: "auto"}); !errors.Is(err, ErrRetrySuperseded) {
		t.Fatalf("admitted stale auto-update: %v", err)
	}
}

func TestMigrateSetsSQLiteUserVersion(t *testing.T) {
	t.Parallel()

	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(stateDir, 0o750); err != nil {
		t.Fatalf("create state dir: %v", err)
	}
	db, err := Open(stateDir)
	if err != nil {
		t.Fatalf("open sqlite db: %v", err)
	}
	defer func() { _ = db.Close() }()

	var version int
	if err := db.sql.QueryRowContext(context.Background(), `PRAGMA user_version;`).Scan(&version); err != nil {
		t.Fatalf("read sqlite user_version: %v", err)
	}
	if version != sqliteSchemaVersion {
		t.Fatalf("expected sqlite user_version %d, got %d", sqliteSchemaVersion, version)
	}
}

// Older fixtures seed the current tables before rolling back the schema version.
func restoreV21PlanColumns(t *testing.T, db *DB) {
	t.Helper()
	if _, err := db.sql.ExecContext(t.Context(), `DROP VIEW service_summary; ALTER TABLE services ADD COLUMN runtime_status TEXT NOT NULL DEFAULT 'unknown'`); err != nil {
		t.Fatal(err)
	}
	_, err := db.sql.ExecContext(t.Context(), `
		DROP TRIGGER tasks_immutable_plan;
		DROP INDEX tasks_image_batch;
		DROP INDEX tasks_image_history;
		DROP INDEX tasks_active_project;
		DROP INDEX tasks_container_project;
		DROP TABLE task_restore_checkpoints;
		DROP TABLE task_migration_checkpoints;
		ALTER TABLE tasks DROP COLUMN service_dir;
		ALTER TABLE tasks DROP COLUMN fingerprint;
		ALTER TABLE tasks DROP COLUMN rustic_infra;
		ALTER TABLE tasks DROP COLUMN stop_project;
		ALTER TABLE tasks DROP COLUMN source_node_id;
		ALTER TABLE tasks DROP COLUMN target_node_id;
		ALTER TABLE tasks DROP COLUMN image_check_batch_id;
		ALTER TABLE tasks DROP COLUMN prepared_fingerprint;
		ALTER TABLE tasks DROP COLUMN docker_project;
		ALTER TABLE tasks RENAME COLUMN plan_json TO params_json;
		ALTER TABLE service_instances ADD COLUMN pending_deploy_revision TEXT;
		PRAGMA user_version=21;`)
	if err != nil {
		t.Fatal(err)
	}
}

func restoreV19ExecutionColumns(t *testing.T, db *DB) {
	t.Helper()
	restoreV21PlanColumns(t, db)
	_, err := db.sql.ExecContext(t.Context(), `DROP TABLE operation_actions;
		DROP TABLE operation_targets;
		ALTER TABLE task_steps DROP COLUMN execution_id;
		DROP TABLE task_executions;
		DROP TABLE operations;
		ALTER TABLE tasks DROP COLUMN phase;
		ALTER TABLE tasks DROP COLUMN parent_step;
		ALTER TABLE tasks ADD COLUMN execution_state TEXT;
		ALTER TABLE tasks ADD COLUMN lease_expires_at TEXT;
		ALTER TABLE tasks ADD COLUMN execution_accepted_at TEXT;
		ALTER TABLE tasks ADD COLUMN execution_heartbeat_at TEXT;`)
	if err != nil {
		t.Fatal(err)
	}
}

func TestV14ScheduledTasksStayAcknowledgedAfterUpgrade(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	state := t.TempDir()
	db, err := Open(state)
	if err != nil {
		t.Fatal(err)
	}
	if err := syncDeclaredServicesForTests(ctx, db, "app"); err != nil {
		t.Fatal(err)
	}
	minute := time.Now().UTC().Truncate(time.Minute)
	for kind, params := range map[task.Type]task.Plan{
		task.TypeBackup:     {DataNames: []string{"db", "uploads"}},
		task.TypeImageCheck: {ImageNames: []string{"api"}, ImageCheckBatchID: "check"},
	} {
		if _, err := seedAttempt(ctx, db, task.Attempt{
			ServiceName: "app", NodeID: "main", Type: kind, Plan: params,
			Source: task.SourceSchedule, CreatedAt: minute, Status: task.StatusSucceeded,
		}); err != nil {
			t.Fatal(err)
		}
	}
	restoreV19ExecutionColumns(t, db)
	if _, err := db.SQL().ExecContext(ctx, `DROP TABLE scheduled_items; PRAGMA user_version = 14;`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(state)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	instance, err := db.GetServiceInstanceSnapshot(ctx, "app", "main")
	if err != nil || !instance.ApplicationUnknown || instance.AppliedRevision != "" {
		t.Fatal("an upgraded service must remain unknown")
	}
	history, count, err := db.ListOperations(ctx, nil, []string{"app"}, nil, nil, nil, nil, nil, nil, 1, 10)
	if err != nil || count != 2 {
		t.Fatalf("missing pre-upgrade tasks: %d, %v", count, err)
	}
	for _, summary := range history {
		attempts, err := db.OperationAttempts(ctx, summary.OperationID, 0)
		if err != nil || len(attempts) != 1 || attempts[0].Round != 1 || attempts[0].Status != task.StatusSucceeded {
			t.Fatalf("legacy attempt not preserved: %v", err)
		}
	}
	backup := ScheduleTarget{Service: "app", Node: "main", Type: task.TypeBackup}
	items := []ScheduledItem{
		{ScheduleTarget: backup, Name: "db", Due: true},
		{ScheduleTarget: backup, Name: "uploads", Due: true},
		{ScheduleTarget: ScheduleTarget{Service: "app", Node: "main", Type: task.TypeImageCheck}, Name: "api", Due: true},
	}
	for range 2 {
		if batches, err := db.PendingSchedules(ctx, items, minute); err != nil || len(batches) != 0 {
			t.Fatalf("repeated previously admitted work: %+v, %v", batches, err)
		}
	}
	if batches, err := db.PendingSchedules(ctx, items, minute.Add(time.Minute)); err != nil || len(batches) != 2 {
		t.Fatalf("missing next occurrences: %+v, %v", batches, err)
	}
}

func TestMigrateVersionNineFailsLegacyRunningExecutions(t *testing.T) {
	t.Parallel()
	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(stateDir, 0o750); err != nil {
		t.Fatal(err)
	}
	db, err := Open(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := db.SyncConfiguredNodes(ctx, []string{"main"}); err != nil {
		t.Fatal(err)
	}
	if err := db.SyncDeclaredServices(ctx, map[string][]string{"alpha": {"main"}}); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 7, 12, 5, 0, 0, 0, time.UTC)
	if _, err := seedAttempt(ctx, db, task.Attempt{TaskID: "legacy-running", Type: task.TypeDeploy, Source: task.SourceSystem, ServiceName: "alpha", NodeID: "main", Status: task.StatusRunning, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertTaskStep(ctx, task.Step{TaskID: "legacy-running", StepName: task.StepComposeUp, Status: task.StatusRunning}); err != nil {
		t.Fatal(err)
	}
	if _, err := seedAttempt(ctx, db, task.Attempt{TaskID: "durable-running", Type: task.TypePrune, Source: task.SourceSystem, NodeID: "main", Status: task.StatusRunning, CreatedAt: now.Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	restoreV19ExecutionColumns(t, db)
	if _, err := db.sql.ExecContext(ctx, `UPDATE tasks SET execution_id = 'execution-1', execution_state = 'accepted', lease_expires_at = '2026-07-12T05:10:00Z' WHERE task_id = 'durable-running'`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.sql.ExecContext(ctx, `PRAGMA user_version = 9`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	detail, err := db.GetTask(ctx, "legacy-running")
	if err != nil {
		t.Fatal(err)
	}
	if detail.Record.Status != task.StatusFailed || detail.Record.FinishedAt == nil || detail.Record.ErrorSummary == "" {
		t.Fatalf("legacy task was not reconciled: %+v", detail.Record)
	}
	if len(detail.Steps) != 1 || detail.Steps[0].Status != task.StatusFailed {
		t.Fatalf("legacy steps were not reconciled: %+v", detail.Steps)
	}
	instance, err := db.GetServiceInstanceSnapshot(ctx, "alpha", "main")
	if err != nil {
		t.Fatal(err)
	}
	if instance.RuntimeStatus != ServiceRuntimeError || instance.LastTaskID != "legacy-running" {
		t.Fatalf("legacy runtime was not reconciled: %+v", instance)
	}
	durable, err := db.GetTask(ctx, "durable-running")
	if err != nil {
		t.Fatal(err)
	}
	if durable.Record.Status != task.StatusRunning || durable.Record.ExecutionState != task.ExecutionAccepted {
		t.Fatalf("durable execution should survive migration: %+v", durable.Record)
	}
}

func TestMigrateFromVersionSevenDropsUnsupportedTasks(t *testing.T) {
	t.Parallel()

	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(stateDir, 0o750); err != nil {
		t.Fatalf("create state dir: %v", err)
	}
	seedDB, err := Open(stateDir)
	if err != nil {
		t.Fatalf("open seed sqlite db: %v", err)
	}
	restoreV21PlanColumns(t, seedDB)
	if err := seedDB.Close(); err != nil {
		t.Fatalf("close seed sqlite db: %v", err)
	}

	legacySQL, err := sql.Open("sqlite", filepath.Join(stateDir, DatabaseFileName))
	if err != nil {
		t.Fatalf("open legacy sqlite db: %v", err)
	}
	legacyStatements := []string{
		`PRAGMA foreign_keys = OFF;`,
		`CREATE TABLE tasks_legacy (
			task_id TEXT PRIMARY KEY,
			type TEXT NOT NULL,
			source TEXT NOT NULL,
			triggered_by TEXT,
			service_name TEXT,
			node_id TEXT,
			status TEXT NOT NULL,
			params_json TEXT,
			log_path TEXT,
			repo_revision TEXT,
			result_revision TEXT,
			attempt_of_task_id TEXT,
			created_at TEXT NOT NULL,
			started_at TEXT,
			finished_at TEXT,
			error_summary TEXT
		);`,
		`INSERT INTO tasks_legacy SELECT task_id, type, source, triggered_by, service_name, node_id, status, params_json, log_path, repo_revision, result_revision, attempt_of_task_id, created_at, started_at, finished_at, error_summary FROM tasks;`,
		`DROP TABLE tasks;`,
		`ALTER TABLE tasks_legacy RENAME TO tasks;`,
		`INSERT INTO nodes (node_id, is_configured, is_online) VALUES ('main', 1, 0);`,
		`INSERT INTO services (service_name, is_declared, runtime_status, last_task_id, updated_at) VALUES ('app', 1, 'unknown', 'task-old-list', '2026-06-02T09:00:00Z');`,
		`INSERT INTO service_instances (service_name, node_id, is_declared, runtime_status, last_task_id, updated_at) VALUES ('app', 'main', 1, 'unknown', 'task-old-inspect', '2026-06-02T09:00:00Z');`,
		`INSERT INTO tasks (task_id, type, source, service_name, node_id, status, attempt_of_task_id, created_at) VALUES
			('task-old-remove', 'docker_remove', 'cli', 'app', 'main', 'succeeded', NULL, '2026-06-02T09:00:00Z'),
			('task-old-list', 'docker_list', 'cli', 'app', 'main', 'succeeded', NULL, '2026-06-02T09:01:00Z'),
			('task-old-inspect', 'docker_inspect', 'cli', 'app', 'main', 'succeeded', NULL, '2026-06-02T09:02:00Z'),
			('task-valid', 'deploy', 'cli', 'app', 'main', 'succeeded', 'task-old-remove', '2026-06-02T09:03:00Z');`,
		`INSERT INTO task_steps (task_id, step_name, status) VALUES
			('task-old-remove', 'docker_remove', 'succeeded'),
			('task-old-list', 'docker_list', 'succeeded'),
			('task-old-inspect', 'docker_inspect', 'succeeded'),
			('task-valid', 'compose_up', 'succeeded');`,
		`PRAGMA user_version = 7;`,
		sqliteForeignKeysOn,
	}
	for _, statement := range legacyStatements {
		if _, err := legacySQL.ExecContext(context.Background(), statement); err != nil {
			_ = legacySQL.Close()
			t.Fatalf("apply legacy setup statement %q: %v", statement, err)
		}
	}
	if err := legacySQL.Close(); err != nil {
		t.Fatalf("close legacy sqlite db: %v", err)
	}

	db, err := Open(stateDir)
	if err != nil {
		t.Fatalf("open migrated sqlite db: %v", err)
	}
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	var unsupportedTaskCount int
	if err := db.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM tasks WHERE type IN ('docker_remove', 'docker_list', 'docker_inspect');`).Scan(&unsupportedTaskCount); err != nil {
		t.Fatalf("count legacy tasks: %v", err)
	}
	if unsupportedTaskCount != 0 {
		t.Fatalf("expected unsupported legacy tasks to be dropped, got %d", unsupportedTaskCount)
	}
	var lastTaskID sql.NullString
	if err := db.sql.QueryRowContext(ctx, `SELECT last_task_id FROM services WHERE service_name = 'app';`).Scan(&lastTaskID); err != nil {
		t.Fatalf("read service last_task_id: %v", err)
	}
	if lastTaskID.Valid {
		t.Fatalf("expected service last_task_id to be cleared, got %q", lastTaskID.String)
	}
	if err := db.sql.QueryRowContext(ctx, `SELECT last_task_id FROM service_instances WHERE service_name = 'app' AND node_id = 'main';`).Scan(&lastTaskID); err != nil {
		t.Fatalf("read service instance last_task_id: %v", err)
	}
	if lastTaskID.Valid {
		t.Fatalf("expected service instance last_task_id to be cleared, got %q", lastTaskID.String)
	}
	var preservedTaskCount int
	if err := db.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM tasks WHERE task_id = 'task-valid' AND type = 'deploy' AND attempt_of_task_id IS NULL;`).Scan(&preservedTaskCount); err != nil {
		t.Fatalf("count preserved task: %v", err)
	}
	if preservedTaskCount != 1 {
		t.Fatalf("expected valid task to be preserved with cleared attempt_of_task_id, got %d", preservedTaskCount)
	}
}

func TestMigrateBackfillsBackupNodeIDAndEnforcesInstanceIntegrity(t *testing.T) {
	t.Parallel()

	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(stateDir, 0o750); err != nil {
		t.Fatalf("create state dir: %v", err)
	}
	seedDB, err := Open(stateDir)
	if err != nil {
		t.Fatalf("open seed sqlite db: %v", err)
	}
	restoreV21PlanColumns(t, seedDB)
	if err := seedDB.Close(); err != nil {
		t.Fatalf("close seed sqlite db: %v", err)
	}
	legacySQL, err := sql.Open("sqlite", filepath.Join(stateDir, DatabaseFileName))
	if err != nil {
		t.Fatalf("open legacy sqlite db: %v", err)
	}
	for _, statement := range []string{
		`PRAGMA foreign_keys = OFF;`,
		`DROP TABLE backups;`,
		`CREATE TABLE backups (
			backup_id TEXT PRIMARY KEY,
			task_id TEXT NOT NULL,
			service_name TEXT NOT NULL,
			data_name TEXT NOT NULL,
			status TEXT NOT NULL,
			started_at TEXT NOT NULL,
			finished_at TEXT,
			artifact_ref TEXT,
			error_summary TEXT
		);`,
		`PRAGMA user_version = 2;`,
		sqliteForeignKeysOn,
	} {
		if _, err := legacySQL.ExecContext(context.Background(), statement); err != nil {
			_ = legacySQL.Close()
			t.Fatalf("apply legacy setup statement %q: %v", statement, err)
		}
	}
	if err := legacySQL.Close(); err != nil {
		t.Fatalf("close legacy sqlite db: %v", err)
	}

	db, err := Open(stateDir)
	if err != nil {
		t.Fatalf("open migrated sqlite db: %v", err)
	}
	defer func() { _ = db.Close() }()

	rows, err := db.sql.QueryContext(context.Background(), `PRAGMA table_info(backups);`)
	if err != nil {
		t.Fatalf("read backups columns: %v", err)
	}
	defer func() { _ = rows.Close() }()
	foundNodeID := false
	for rows.Next() {
		var cid int
		var name, columnType string
		var notNull int
		var defaultValue sql.NullString
		var primaryKey int
		if err := rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &primaryKey); err != nil {
			t.Fatalf("scan backups column: %v", err)
		}
		if name == "node_id" {
			foundNodeID = true
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate backups columns: %v", err)
	}
	if !foundNodeID {
		t.Fatal("expected migration to add backups.node_id")
	}
	ctx := context.Background()
	if err := db.SyncConfiguredNodes(ctx, []string{"main", "edge"}); err != nil {
		t.Fatalf("sync configured nodes: %v", err)
	}
	if err := db.SyncDeclaredServices(ctx, map[string][]string{"alpha": {"main"}}); err != nil {
		t.Fatalf("sync declared services: %v", err)
	}
	if _, err := seedAttempt(ctx, db, task.Attempt{TaskID: "task-1", Type: task.TypeBackup, Source: task.SourceCLI, ServiceName: "alpha", NodeID: "main", Status: task.StatusSucceeded, CreatedAt: time.Date(2026, 4, 4, 12, 0, 0, 0, time.UTC)}); err != nil {
		t.Fatalf("create backup task: %v", err)
	}

	if _, err := db.sql.ExecContext(ctx, `
		INSERT INTO backups (backup_id, task_id, service_name, node_id, data_name, status, started_at)
		VALUES ('backup-invalid', 'task-1', 'alpha', 'edge', 'config', 'succeeded', '2026-04-04T12:05:00Z')
	`); err == nil {
		t.Fatal("expected migrated backups table to enforce service instance integrity")
	}
}
