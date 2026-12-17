package controller

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"

	"connectrpc.com/connect/v2"
	"forgejo.alexma.top/alexma233/composia/internal/core/backup"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
	secretutil "forgejo.alexma.top/alexma233/composia/internal/platform/secret"
	"forgejo.alexma.top/alexma233/composia/internal/platform/store"
)

func TestServiceCatalogPlansFromSavedDeclaration(t *testing.T) {
	t.Parallel()
	db, cfg := newMigrateAdmissionFixture(t)
	ctx := t.Context()
	server := newServiceCommands(newCatalogWorkspace(db, cfg), nil)
	commit := mustCurrentRevision(t, cfg.RepoDir)
	runGit(t, cfg.RepoDir, "mv", "app", "renamed")
	if err := os.WriteFile(filepath.Join(cfg.RepoDir, "renamed", repo.MetaFileName), []byte("name: app\nnodes: [edge]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	plan := func() task.Attempt {
		t.Helper()
		attempts, err := server.planServiceTasks(ctx, "app", nil, task.TypeDeploy, nil, serviceTaskCreateOptions{})
		if err != nil || len(attempts) != 1 {
			t.Fatalf("plan deploy: %v, %v", attempts, err)
		}
		return attempts[0].Attempt
	}
	before := plan()
	if before.NodeID != "main" || before.RepoRevision != commit || before.Plan.ServiceDir != "app" {
		t.Fatalf("draft affected admission: %v", before)
	}
	runGit(t, cfg.RepoDir, "commit", "-am", "external move")
	after := plan()
	if after.NodeID != "edge" || after.RepoRevision == commit || after.Plan.ServiceDir != "renamed" {
		t.Fatalf("new declaration not adopted: %v", after)
	}
	if _, err := taskServiceRevision(ctx, cfg, before, before.Plan, "", false); err != nil {
		t.Fatalf("external move invalidated pinned deployment: %v", err)
	}
}

func TestServiceCatalogRejectsMismatchedPins(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	cfg := &config.ControllerConfig{RepoDir: t.TempDir(), Nodes: []config.NodeConfig{{ID: "main"}}}
	createGitRepoWithContent(t, cfg.RepoDir, map[string]string{
		"backend/composia-meta.yaml": "name: app\nnodes: [main, retired]\ndata_protect:\n  data: [{name: db, backup: {strategy: files.copy, include: [./db]}}]\n",
		"rustic/composia-meta.yaml":  "name: storage\nnodes: [main]\ninfra: {rustic: {compose_service: rustic}}\n",
	})
	commit := mustCurrentRevision(t, cfg.RepoDir)
	app, err := renderService(ctx, cfg, commit, "backend")
	if err != nil {
		t.Fatal(err)
	}
	rustic, err := renderService(ctx, cfg, commit, "rustic")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := savedService(cfg, configuredNodeIDs(cfg), "app", commit); err == nil {
		t.Fatal("historical validation leaked into Desired")
	}
	instance := store.ServiceInstanceSnapshot{ServiceName: app.Name, NodeID: "main", AppliedRevision: commit, AppliedServiceDir: app.Directory, AppliedFingerprint: app.Fingerprint}
	if _, err := appliedRevision(ctx, cfg, instance); err != nil {
		t.Fatal(err)
	}
	instance.AppliedFingerprint = rustic.Fingerprint
	if _, err := appliedRevision(ctx, cfg, instance); !errors.Is(err, repo.ErrVersionMismatch) {
		t.Fatalf("accepted mismatched Applied: %v", err)
	}
	artifact := store.BackupDetail{Status: string(task.StatusSucceeded), ArtifactRef: "saved", ServiceName: app.Name, SourceRevision: commit, SourceDir: app.Directory, SourceFingerprint: rustic.Fingerprint}
	if _, err := backupSource(ctx, cfg, artifact); !errors.Is(err, repo.ErrVersionMismatch) {
		t.Fatalf("accepted mismatched backup source: %v", err)
	}
	record := task.Attempt{Type: task.TypeBackup, NodeID: "main", ServiceName: app.Name, RepoRevision: commit}
	p := task.Plan{ServiceDir: app.Directory, Fingerprint: app.Fingerprint, RusticDir: rustic.Directory, RusticRevision: commit, RusticFingerprint: app.Fingerprint, DataNames: []string{"db"}}
	if _, err := serviceRuntimePayload(ctx, cfg, record, p); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("runtime ignored provider fingerprint: %v", err)
	}
	p.RusticFingerprint = rustic.Fingerprint
	if _, err := serviceRuntimePayload(ctx, cfg, record, p); err != nil {
		t.Fatal(err)
	}
	record.Type = task.TypeRestore
	p.Restore = &backup.RestorePlan{PreviousRevision: commit}
	if _, err := taskServiceRevision(ctx, cfg, record, p, "", true); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("unverified previous configuration allowed: %v", err)
	}
	p.Restore = &backup.RestorePlan{Mode: backup.ModeDataOnly, Action: backup.ActionApply, PreviousRevision: commit, PreviousFingerprint: rustic.Fingerprint}
	if err := validateServiceTaskVersion(ctx, nil, record, p); !errors.Is(err, repo.ErrVersionMismatch) {
		t.Fatalf("data-only restore did not require the previous installation: %v", err)
	}
	record.Type, record.ServiceName = task.TypeDeploy, rustic.Name
	if _, err := taskServiceRevision(ctx, cfg, record, p, "", false); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("deployment could install another service: %v", err)
	}
}

func TestServiceCatalogRevalidatesRotatedAgeIdentity(t *testing.T) {
	t.Parallel()
	ctx, root := t.Context(), t.TempDir()
	cfg := &config.ControllerConfig{RepoDir: filepath.Join(root, "repo"), Secrets: writeAgeTestConfig(t, root)}
	createGitRepoWithService(t, cfg.RepoDir, "demo", "main")
	commitSecret := func(value string) repo.ServiceRevision {
		t.Helper()
		ciphertext, err := secretutil.Encrypt(value, cfg.Secrets)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(cfg.RepoDir, "demo", ".env.enc"), ciphertext, 0o600); err != nil {
			t.Fatal(err)
		}
		runGit(t, cfg.RepoDir, "add", ".")
		runGit(t, cfg.RepoDir, "commit", "-m", "secret")
		v, err := renderService(ctx, cfg, "HEAD", "demo")
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	initial := commitSecret("one")
	if same := commitSecret("one"); same.Fingerprint != initial.Fingerprint {
		t.Fatal("re-encryption changed the rendered version")
	}
	changed := commitSecret("two")
	if changed.Fingerprint == initial.Fingerprint {
		t.Fatal("changed plaintext retained the previous version")
	}
	writeAgeTestConfig(t, root)
	if _, err := renderService(ctx, cfg, changed.Commit, "demo"); err == nil {
		t.Fatal("stale digest reused after identity rotation at the same path")
	}
	var output bytes.Buffer
	if err := changed.StreamBundle(ctx, serviceDecryptor(cfg), &output); err == nil || output.Len() != 0 {
		t.Fatalf("stale credentials produced bundle data: %v", err)
	}
}

func TestWorkspaceUsesCaddyAtSavedRevision(t *testing.T) {
	ctx := t.Context()
	db := openControllerTestDB(t)
	defer func() { _ = db.Close() }()
	cfg := &config.ControllerConfig{RepoDir: t.TempDir(), Nodes: []config.NodeConfig{{ID: "main"}}}
	createGitRepoWithContent(t, cfg.RepoDir, map[string]string{
		"app/composia-meta.yaml":   "name: app\nnodes: [main]\nnetwork: {caddy: {enabled: true, source: Caddyfile}}\n",
		"app/Caddyfile":            "demo.example.com { respond 200 }\n",
		"proxy/composia-meta.yaml": "name: proxy\nnodes: [main]\ninfra: {caddy: {compose_service: caddy}}\n",
	})
	if err := syncDeclaredServicesForTests(ctx, db, "app", "proxy"); err != nil {
		t.Fatal(err)
	}
	if err := db.RecordHeartbeat(ctx, controllerTestHeartbeat("main")); err != nil {
		t.Fatal(err)
	}
	seedAppliedService(t, db, cfg.RepoDir, "app")
	q := serviceQueryServer{db: db, cfg: cfg, availableNodeIDs: configuredNodeIDs(cfg)}
	view, err := q.GetServiceWorkspace(ctx, &controllerv1.GetServiceWorkspaceRequest{Folder: "app"})
	if err != nil || !view.GetWorkspace().GetActions().GetUpdate().GetEnabled() || !view.GetWorkspace().GetActions().GetMigrate().GetEnabled() {
		t.Fatalf("saved Caddy provider missing: %v %v", view, err)
	}
}

func TestBackupOfRusticProviderUsesItsOwnVerifiedPin(t *testing.T) {
	ctx := t.Context()
	cfg := &config.ControllerConfig{RepoDir: t.TempDir(), Nodes: []config.NodeConfig{{ID: "main"}}}
	createGitRepoWithContent(t, cfg.RepoDir, map[string]string{
		"store/composia-meta.yaml": "name: storage\nnodes: [main]\ninfra: {rustic: {compose_service: rustic}}\ndata_protect:\n  data: [{name: config, backup: {strategy: files.copy, include: [./config]}}]\n",
	})
	version, err := renderService(ctx, cfg, "HEAD", "store")
	if err != nil {
		t.Fatal(err)
	}
	a := task.Attempt{Type: task.TypeBackup, NodeID: "main", ServiceName: version.Name, RepoRevision: version.Commit}
	p := task.Plan{ServiceDir: version.Directory, Fingerprint: version.Fingerprint, RusticDir: version.Directory, RusticRevision: version.Commit, RusticFingerprint: version.Fingerprint, DataNames: []string{"config"}}
	result, err := serviceRuntimePayload(ctx, cfg, a, p)
	if err != nil || result.GetBackup().GetRustic().GetServiceName() != "storage" || len(result.GetBackup().GetItems()) != 1 {
		t.Fatalf("backup of provider: %v %v", result, err)
	}
	p.RusticFingerprint = "changed"
	if _, err = serviceRuntimePayload(ctx, cfg, a, p); !errors.Is(err, repo.ErrVersionMismatch) {
		t.Fatal("mismatched Rustic pin accepted")
	}
	p.RusticFingerprint = version.Fingerprint
	a.Type = task.TypeRestore
	if _, err = serviceRuntimePayload(ctx, cfg, a, p); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("provider restored itself: %v", err)
	}
}

func TestAppliedMetadataSurvivesUnavailableSecrets(t *testing.T) {
	ctx, root := t.Context(), t.TempDir()
	db := openControllerTestDB(t)
	defer func() { _ = db.Close() }()
	cfg := &config.ControllerConfig{RepoDir: filepath.Join(root, "repo"), LogDir: root, Secrets: writeAgeTestConfig(t, root), Nodes: []config.NodeConfig{{ID: "main"}}}
	key := cfg.Secrets
	encrypted, err := secretutil.Encrypt("secret", key)
	if err != nil {
		t.Fatal(err)
	}
	createGitRepoWithContent(t, cfg.RepoDir, map[string]string{
		"app/composia-meta.yaml":    "name: app\nproject_name: installed\nnodes: [main]\ndata_protect:\n  data: [{name: db, backup: {strategy: files.copy, include: [vol]}}]\nbackup:\n  data: [{name: db, schedule: '0 2 * * *'}]\n",
		"app/.env.enc":              string(encrypted),
		"rustic/composia-meta.yaml": "name: rustic\nnodes: [main]\ninfra: {rustic: {compose_service: rustic}}\n",
	})
	if err := os.MkdirAll(filepath.Join(root, "tasks"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := syncDeclaredServicesForTests(ctx, db, "app", "rustic"); err != nil {
		t.Fatal(err)
	}
	commit := mustCurrentRevision(t, cfg.RepoDir)
	seedAppliedRevision(t, db, cfg, "app", commit)
	seedAppliedRevision(t, db, cfg, "rustic", commit)
	runGit(t, cfg.RepoDir, "mv", "app", "next")
	if err := os.WriteFile(filepath.Join(cfg.RepoDir, "next", repo.MetaFileName), []byte("name: app\nproject_name: pending\nnodes: [main]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit(t, cfg.RepoDir, "commit", "-am", "pending rename")
	start := time.Date(2026, 4, 9, 2, 0, 0, 0, time.UTC)
	pass := func(minute int) {
		t.Helper()
		if err := runScheduledTasksPass(ctx, newCatalogWorkspace(db, cfg), nil, start.Add(time.Duration(minute)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	pass(0)
	if err := db.RecordHeartbeat(ctx, controllerTestHeartbeat("main")); err != nil {
		t.Fatal(err)
	}
	cfg.Secrets = nil
	pass(1)
	commands := newServiceCommands(newCatalogWorkspace(db, cfg), nil)
	stop, err := commands.planServiceTasks(ctx, "app", nil, task.TypeStop, nil, serviceTaskCreateOptions{})
	if err != nil || len(stop) != 1 || stop[0].RepoRevision != commit || stop[0].Plan.ServiceDir != "app" || stop[0].Plan.StopProject != "installed" {
		t.Fatalf("stop lost installed identity: %v %v", stop, err)
	}
	if _, err := db.ClaimNextPendingTaskForNode(ctx, "main", start, start.Add(time.Minute)); !errors.Is(err, store.ErrNoPendingTask) {
		t.Fatalf("unverifiable backup dispatched: %v", err)
	}
	cfg.Secrets = key
	pass(2)
	backup, err := db.ClaimNextPendingTaskForNode(ctx, "main", start, start.Add(time.Minute))
	if err != nil || backup.Type != task.TypeBackup || backup.RepoRevision != commit {
		t.Fatalf("missed deferred backup: %+v %v", backup, err)
	}
}
