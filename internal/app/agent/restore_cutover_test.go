package agent

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	agentv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/agent/v1/agentv1connect"
	"forgejo.alexma.top/alexma233/composia/internal/core/backup"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
	"forgejo.alexma.top/alexma233/composia/internal/core/repo"
)

func installRestoreDocker(t *testing.T) string {
	t.Helper()
	t.Setenv("SRC_ID", "fa123456"+strings.Repeat("a", 56))
	return installFakeDockerScript(t, `#!/bin/sh
printf '%s\n' "$*" >> "$TEST_DOCKER_LOG_FILE"
case "$*" in
 *' config --format json') echo '{"services":{"app":{}}}' ;;
 'ps -aq'|*' down') ;;
 *' ps --all '*) echo 'running' ;;
 *' up -d --wait') if [ "$FAIL" = start ]; then exit 1; fi ;;
 *' snapshots --json fa123456') printf '[{"snapshots":[{"id":"%s","hostname":"main","tags":["composia-data:config","composia-service:app","composia-service:demo"]}]}]' "$SRC_ID" ;;
 *' ls fa123456'*) echo '[{"path":"config/paths/config","type":"dir"},{"path":"config/paths/config/new.txt","type":"file","size":3}]' ;;
 *' restore fa123456'*) for p in "$@"; do case "$p" in *:/composia-stage) d=${p%:/composia-stage}; mkdir "$d/config"; printf new > "$d/config/new.txt";; esac; done ;;
 *' diff '*) if [ "$FAIL" = verify ]; then echo 'M    "new.txt"'; else printf 'Files   : 1 =, 0 +, 0 -, 0 M, 0 U\nDirs    : 1 =, 0 +, 0 -, 0 M, 0 U\n'; fi ;;
 *) exit 3 ;;
esac`)
}

type restoreReports struct {
	agentv1connect.AgentReportServiceClient
	phases  []string
	runtime []string
}

func (s *restoreReports) ReportStep(_ context.Context, req *agentv1.ReportStepRequest) (*agentv1.ReportStepResponse, error) {
	s.phases = append(s.phases, req.RestoreProgress.Phase)
	return &agentv1.ReportStepResponse{}, nil
}

func (s *restoreReports) ReportServiceInstanceStatus(_ context.Context, req *agentv1.ReportServiceInstanceStatusRequest) (*agentv1.ReportServiceInstanceStatusResponse, error) {
	s.runtime = append(s.runtime, req.RuntimeStatus)
	return &agentv1.ReportServiceInstanceStatusResponse{}, nil
}

func testRestore(t *testing.T) (*restoreRun, *restoreReports) {
	t.Helper()
	base := t.TempDir()
	root := filepath.Join(base, "service")
	work := filepath.Join(base, ".composia-restore-test")
	if err := os.Mkdir(work, 0o700); err != nil {
		t.Fatal(err)
	}
	writeAgentTestFile(t, filepath.Join(root, "composia-meta.yaml"), "name: app\nnodes: [main]\n")
	writeAgentTestFile(t, filepath.Join(root, "config", "old.txt"), "old")
	files := []*agentv1.ServiceManifestFile{testManifestFile(repo.MetaFileName, "name: app\nnodes: [main]\n", 0o600)}
	reports := &restoreReports{}
	plan := &backup.RestorePlan{Action: backup.ActionApply, Mode: backup.ModeDataOnly, PreviousRevision: "deadbeef", SourceNodeID: "main", Includes: []string{"./config"}}
	r := &restoreRun{reports: reports, restoreJournal: &restoreJournal{Root: root, Service: "app", ID: "test", Work: work, RusticRoot: root, ProviderFiles: files, Selected: files, Previous: files, Config: &backup.RestoreConfig{Plan: plan, Rustic: &backup.RusticConfig{ComposeService: "rustic", NodeID: "main"}, Items: []backup.RestoreItem{{Name: "config", Include: plan.Includes, ArtifactRef: "fa123456", Strategy: "files.copy_after_stop"}}}}}
	return r, reports
}

func TestRestoreRejectsUnsafeTargetsBeforeStop(t *testing.T) {
	r, _ := testRestore(t)
	if err := os.Symlink(t.TempDir(), filepath.Join(r.Root, "link")); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"./missing", "./link/file", "./..enc", "./data/..", "./config/old.txt", "./composia-meta.yaml", "bad:volume"} {
		r.Targets = nil
		r.Config.Plan.Includes = []string{"./config", bad}
		r.Config.Items[0].Include = r.Config.Plan.Includes
		if err := r.planPaths(r.Root); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	if got := readAgentTestFile(t, filepath.Join(r.Root, "config", "old.txt")); got != "old" {
		t.Fatal("preflight changed live files")
	}
}

func TestRestoreCutover(t *testing.T) {
	for _, failure := range []string{"verify", "start", "rollback", "confirm", "restart", "writes"} {
		t.Run(failure, func(t *testing.T) {
			r, reports := testRestore(t)
			log := installRestoreDocker(t)
			t.Setenv("FAIL", failure)
			ctx := t.Context()
			cfg := &config.AgentConfig{RepoDir: filepath.Dir(r.Root)}
			if err := r.preflight(ctx, cfg, nil, "service"); err != nil {
				t.Fatal(err)
			}
			old := filepath.Join(r.Root, "config", "old.txt")
			newFile := filepath.Join(r.Root, "config", "new.txt")
			if failure == "restart" || failure == "writes" {
				path := taskExecutionStatePath(cfg.RepoDir)
				rt := &taskExecutionRuntime{path: path, state: persistedTaskExecution{TaskID: r.ID, ExecutionID: "exec", Acknowledged: true}}
				ctx = withTaskExecution(ctx, rt)
				if err := r.stage(ctx); err != nil {
					t.Fatal(err)
				}
				if err := r.checkpoint(ctx, backup.PhaseCutover); err != nil {
					t.Fatal(err)
				}
				if err := r.switchAll(ctx); err != nil {
					t.Fatal(err)
				}
				if failure == "writes" {
					writeAgentTestFile(t, newFile, "changed")
				}
				state, err := loadTaskExecution(path)
				if err != nil {
					t.Fatal(err)
				}
				err = recoverRestore(ctx, cfg, reports, state.Restore)
				if failure == "writes" {
					if err == nil || readAgentTestFile(t, newFile) != "changed" {
						t.Fatal("lost subsequent writes")
					}
					return
				}
				if err != nil || readAgentTestFile(t, old) != "old" {
					t.Fatalf("restart recovery: %v", err)
				}
				return
			}
			err := r.execute(ctx, cfg)
			commands := readAgentTestFile(t, log)
			if strings.Index(commands, " down") > strings.Index(commands, " restore fa") || !strings.Contains(commands, " up -d --wait") {
				t.Fatalf("incorrect cold restore order: %s", commands)
			}
			if failure == "verify" {
				if err == nil || readAgentTestFile(t, old) != "old" {
					t.Fatal("verification failure changed live data")
				}
				return
			}
			if readAgentTestFile(t, newFile) != "new" || reports.phases[len(reports.phases)-1] != backup.PhaseSwitched {
				t.Fatal("missing switched data or checkpoint")
			}
			if failure == "start" {
				if err == nil || strings.Count(commands, " down") != 2 || strings.Join(reports.runtime, ",") != "stopped,stopped" {
					t.Fatal("startup failure was not stopped")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			r.Config.Plan.Action = failure
			if err = r.load(); err != nil {
				t.Fatal(err)
			}
			if err = r.execute(ctx, cfg); err != nil {
				t.Fatal(err)
			}
			if failure == "rollback" && readAgentTestFile(t, old) != "old" || failure == "confirm" && readAgentTestFile(t, newFile) != "new" {
				t.Fatal("wrong accepted data")
			}
			if _, err = os.Stat(r.Work); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("rollback workspace leaked")
			}
		})
	}
}

func TestVolumeScriptPreservesRootAndHiddenEntries(t *testing.T) {
	root := t.TempDir()
	writeAgentTestFile(t, filepath.Join(root, ".original"), "old")
	run := func(op string, attrs ...string) error {
		script := strings.Replace(volumeScript, "cd /target", "cd .", 1)
		script = strings.Replace(script, "  sync", "  :", 1)
		cmd := exec.CommandContext(t.Context(), "sh", append([]string{"-c", script, "sh", "id", "owner", op}, attrs...)...) //nolint:gosec // This fixture runs the embedded volume script in its own temp directory.
		cmd.Dir = root
		return cmd.Run()
	}
	if err := run("stage"); err != nil {
		t.Fatal(err)
	}
	if err := run("stage"); err == nil {
		t.Fatal("reused occupied stage")
	}
	stage := filepath.Join(root, ".composia-id")
	writeAgentTestFile(t, filepath.Join(stage, "new", ".restored"), "new")
	if err := run("switch-empty"); err == nil {
		t.Fatal("migration replaced pre-existing volume data")
	}
	info, err := os.Stat(root)
	if err != nil {
		t.Fatal(err)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatal("missing test directory owner")
	}
	uid, gid, mode := stat.Uid, stat.Gid, uint32(os.ModeDir|0o750)
	attrs, err := snapshotRoot([]rusticEntry{{Path: "vol", Type: "dir", UID: &uid, GID: &gid, Mode: &mode}}, "vol")
	if err != nil {
		t.Fatal(err)
	}
	if err := run("switch", strings.Fields(attrs)...); err != nil {
		t.Fatal(err)
	}
	if readAgentTestFile(t, filepath.Join(stage, "old", ".original")) != "old" || readAgentTestFile(t, filepath.Join(root, ".restored")) != "new" {
		t.Fatal("wrong volume generation")
	}
	if st, err := os.Stat(root); err != nil || st.Mode().Perm() != 0o750 {
		t.Fatal("volume root mode not installed")
	}
	if err := run("rollback-stage"); err != nil {
		t.Fatal(err)
	}
	if readAgentTestFile(t, filepath.Join(stage, "old/.original")) != "old" {
		t.Fatal("lost old generation during rollback staging")
	}
	if err := run("rollback-old", strconv.FormatUint(uint64(uid), 10), strconv.FormatUint(uint64(gid), 10), "700"); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(root); err != nil || st.Mode().Perm() != 0o700 || readAgentTestFile(t, filepath.Join(root, ".original")) != "old" {
		t.Fatal("volume root not restored")
	}
	if err := run("clean"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), stage); err != nil {
		t.Fatal(err)
	}
	if err := run("clean"); err == nil {
		t.Fatal("followed stage symlink")
	}
}

func TestRestoreBackupConfigRollsBackOnlyManagedFiles(t *testing.T) {
	r, _ := testRestore(t)
	installRestoreDocker(t)
	selected := filepath.Join(r.Work, "selected")
	old := readAgentTestFile(t, filepath.Join(r.Root, repo.MetaFileName))
	replacement := "name: app\nnodes: [main]\nproject_name: v1\n"
	writeAgentTestFile(t, filepath.Join(selected, repo.MetaFileName), replacement)
	writeAgentTestFile(t, filepath.Join(selected, "added"), "added")
	writeAgentTestFile(t, filepath.Join(r.Root, "removed"), "removed")
	writeAgentTestFile(t, filepath.Join(r.Root, "unselected"), "preserved")
	r.Config.Plan.Mode = backup.ModeBackupConfig
	r.Selected = []*agentv1.ServiceManifestFile{testManifestFile(repo.MetaFileName, replacement, 0o600), testManifestFile("added", "added", 0o600)}
	r.Previous = append(r.Previous, testManifestFile("removed", "removed", 0o600))
	if err := r.planPaths(selected); err != nil {
		t.Fatal(err)
	}
	if err := r.checkSnapshots(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := r.execute(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	if readAgentTestFile(t, filepath.Join(r.Root, repo.MetaFileName)) != replacement {
		t.Fatal("configuration was not switched")
	}
	r.Config.Plan.Action = backup.ActionRollback
	if err := r.execute(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	if readAgentTestFile(t, filepath.Join(r.Root, repo.MetaFileName)) != old || readAgentTestFile(t, filepath.Join(r.Root, "unselected")) != "preserved" {
		t.Fatal("incorrect configuration rollback")
	}
	if _, err := os.Stat(filepath.Join(r.Root, "added")); !os.IsNotExist(err) {
		t.Fatal("new managed file not removed")
	}
}

func TestRestoreVolumeProtection(t *testing.T) {
	for _, scenario := range []string{"protected", "interrupted", "new", "unprotected", "mismatched", "source", "network", "bind", "space", "shared"} {
		t.Run(scenario, func(t *testing.T) {
			r, _ := testRestore(t)
			p := r.Config.Plan
			p.Includes = []string{"vol"}
			r.Config.Items[0].Include = p.Includes
			t.Setenv("CASE", scenario)
			t.Setenv("SOURCE", "fa123456"+strings.Repeat("a", 56))
			t.Setenv("PROTECTED", strings.Repeat("b", 64))
			t.Setenv("REWRITTEN", strings.Repeat("c", 64))
			t.Setenv("STEP", filepath.Join(t.TempDir(), "step"))
			log := installFakeDockerScript(t, `#!/bin/sh
case "$1" in run) op=${14};(shift 13; echo "volume:$*") >> "$TEST_DOCKER_LOG_FILE";; *) printf '%s\n' "$*" >> "$TEST_DOCKER_LOG_FILE";;esac
case "$*" in
 *' config --format json') echo '{"services":{"app":{"volumes":[{"type":"volume","source":"db"}]}},"volumes":{"db":{"name":"vol"}}}' ;;
 'ps -aq') if [ "$CASE" = shared ];then echo other;fi ;;
 'inspect '*) echo '{} [{"Name":"vol"}] "running" 0' ;;
 *' ps --all '*|*' down') ;;
 'volume ls '*) if [ "$CASE" != new ];then echo vol;fi ;;
 'volume create --driver local vol') ;;
 'volume inspect vol') driver=local;opts=null;case "$CASE" in network) driver=nfs;;bind)opts='{"o":"bind"}';;esac; printf '[{"Name":"vol","CreatedAt":"test","Driver":"%s","Options":%s,"Mountpoint":"/not-visible"}]' "$driver" "$opts" ;;
 'run --rm '*) case "$op" in
   local-old) echo absent;;
   probe*) if [ "$CASE" = space ];then echo '111 1 0 0 755';else echo '111 1024000 0 0 755';fi ;; esac ;;
 *' snapshots --json fa123456') printf '[{"id":"%s","hostname":"main","tags":["composia-data:config","composia-service:app"]}]' "$SOURCE" ;;
 *' ls fa123456'*) echo '[{"path":"config/volumes/vol","type":"dir","uid":123,"gid":456,"mode":2147484096},{"path":"config/volumes/vol/new.txt","type":"file","size":3}]' ;;
 *' backup --json '*--delete-never*) echo saved > "$STEP"; printf '{"id":"%s"}' "$PROTECTED" ;;
 *' snapshots --json --filter-tags composia-rollback:'*)
    for tag in "$@";do :;done
    id=$PROTECTED;delete=',"delete":"Never"';orig=''
    if [ "$CASE" = unprotected ];then delete='';fi
    if [ "$CASE" = source ];then id=$SOURCE;fi
    if [ "$CASE" = mismatched ];then id=$REWRITTEN;fi
    case "$(cat "$STEP")" in rewritten) id=$REWRITTEN;delete='';orig=',"original":"'$PROTECTED'"';; forgotten) echo '[]';exit 0;; esac
    printf '[{"id":"%s","tags":["%s"],"hostname":"main"%s%s}]' "$id" "$tag" "$delete" "$orig" ;;
 *' ls bbbbb'*) echo '[{"path":"rollback/contents","type":"dir"},{"path":"rollback/contents/file","type":"file","size":3}]' ;;
 *' diff '*) echo 'Files   : 1 =, 0 +, 0 -, 0 M, 0 U' ;;
 *' restore '*) if [ "$FAIL_FETCH" = 1 ];then exit 1;fi ;;
 *' rewrite --remove-delete --forget bbbb'*) echo rewritten > "$STEP" ;;
 *' forget cccc'*) echo forgotten > "$STEP" ;;
 *) exit 3;;esac`)
			err := r.preflight(t.Context(), &config.AgentConfig{}, nil, "service")
			switch scenario {
			case "network", "bind", "space", "shared":
				if err == nil || strings.Contains(readAgentTestFile(t, log), " down") {
					t.Fatalf("unsafe target accepted: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			err = r.execute(t.Context(), nil)
			calls := readAgentTestFile(t, log)
			if scenario == "new" {
				if err != nil || r.Targets[0].NewRoot != "123 456 700" || r.Targets[0].OldRoot != "0 0 755" || !strings.Contains(calls, "volume:switch-empty 123 456 700") {
					t.Fatalf("new volume metadata: %+v %v", r.Targets[0], err)
				}
				p.Action = backup.ActionRollback
				if err := r.execute(t.Context(), nil); err != nil || !strings.Contains(readAgentTestFile(t, log), "volume:rollback-remote 0 0 755") {
					t.Fatalf("new volume rollback metadata: %v", err)
				}
				return
			}
			if scenario != "protected" && scenario != "interrupted" {
				if err == nil || strings.Contains(calls, "volume:stage") || strings.Contains(calls, "volume:switch") || strings.Contains(calls, " rewrite ") || strings.Contains(calls, " forget ") {
					t.Fatalf("unsafe protection: %v, %s", err, calls)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if p.Progress.RollbackRefs["vol"] != os.Getenv("PROTECTED") || !strings.Contains(calls, "volume:switch") || strings.Contains(calls, " rewrite ") || strings.Index(calls, " diff bbbb") > strings.Index(calls, "volume:stage") {
				t.Fatal("incorrect volume checkpoint or cleanup order")
			}
			p.Action = backup.ActionRollback
			if scenario == "interrupted" {
				p.Progress.Phase = backup.PhaseCutover
				t.Setenv("FAIL_FETCH", "1")
				if err := r.execute(t.Context(), nil); err == nil {
					t.Fatal("rollback fetch failure ignored")
				}
				failed := strings.TrimPrefix(readAgentTestFile(t, log), calls)
				if !strings.Contains(failed, "volume:probe-rollback") || !strings.Contains(failed, "volume:rollback-stage") || strings.Contains(failed, "volume:clean") || strings.Contains(failed, "volume:rollback-remote") {
					t.Fatalf("discarded old generation: %s", failed)
				}
				t.Setenv("FAIL_FETCH", "0")
			}
			if err := r.execute(t.Context(), nil); err != nil {
				t.Fatal(err)
			}
			calls = readAgentTestFile(t, log)
			if !strings.Contains(calls, " restore bbbb") || !strings.Contains(calls, " forget cccc") || strings.Contains(calls, " forget fa123") {
				t.Fatal("rollback snapshot cleanup affected source")
			}
		})
	}
}

func TestRestoreAgentStackOwnership(t *testing.T) {
	r, _ := testRestore(t)
	t.Setenv("REPO", filepath.Dir(r.Root))
	installFakeDockerScript(t, `#!/bin/sh
case "$1" in
 ps) echo init; hostname ;;
 inspect)
 printf '{"com.docker.compose.project":"%s","com.docker.compose.project.working_dir":"/stack","com.docker.compose.service":"init-perms-agent"} [{"Source":"%s","Destination":"%s"}] "%s" %s\n' "$STACK" "$REPO" "$REPO" "$STATE" "$CODE"
 printf '{"com.docker.compose.project":"composia","com.docker.compose.project.working_dir":"/stack","com.docker.compose.service":"agent"} [{"Source":"%s","Destination":"%s"}] "running" 0\n' "$REPO" "$REPO" ;;
 *) exit 3;;esac`)
	for _, c := range []struct {
		stack, state, code string
		ok                 bool
	}{{"composia", "exited", "0", true}, {"composia", "running", "0", false}, {"composia", "exited", "1", false}, {"other", "exited", "0", false}} {
		t.Setenv("STACK", c.stack)
		t.Setenv("STATE", c.state)
		t.Setenv("CODE", c.code)
		if err := r.exclusive(t.Context(), ""); (err == nil) != c.ok {
			t.Fatalf("%+v: %v", c, err)
		}
	}
}

func TestRestoreConfigInfraSkipsCompose(t *testing.T) {
	r, _ := testRestore(t)
	meta := "name: app\nnodes: [main]\ninfra:\n  config: {}\n"
	writeAgentTestFile(t, filepath.Join(r.Root, repo.MetaFileName), meta)
	r.Selected[0] = testManifestFile(repo.MetaFileName, meta, 0o600)
	r.Config.Items[0].Strategy = "files.copy"
	log := installRestoreDocker(t)
	if err := r.preflight(t.Context(), nil, nil, "service"); err != nil {
		t.Fatal(err)
	}
	if err := r.execute(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	if calls := readAgentTestFile(t, log); strings.Contains(calls, "--project-name app") || readAgentTestFile(t, filepath.Join(r.Root, "config/new.txt")) != "new" {
		t.Fatalf("unexpected config lifecycle: %s", calls)
	}
}

func TestMigrationRemovesOnlyEmptyManagedParents(t *testing.T) {
	r, _ := testRestore(t)
	r.Config.Plan.Action = backup.ActionMigration
	r.Targets = []*restoreTarget{{Name: "obsolete/sub/file", HadOld: true}, {Name: "used/file", HadOld: true}}
	for _, target := range r.Targets {
		writeAgentTestFile(t, filepath.Join(r.Root, target.Name), "old")
	}
	keep := filepath.Join(r.Root, "used/keep")
	writeAgentTestFile(t, keep, "unrelated")
	if err := r.switchAll(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(r.Root, "obsolete")); !os.IsNotExist(err) || readAgentTestFile(t, keep) != "unrelated" {
		t.Fatal("incorrect directory cleanup")
	}
}

func TestRestoreCleanupKeepsJournalUntilLast(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("requires ordinary directory permissions")
	}
	r, _ := testRestore(t)
	r.Config.Plan.Progress.Phase = backup.PhaseCleaning
	if err := r.save(t.Context()); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(r.Work, "old")
	writeAgentTestFile(t, filepath.Join(old, "protected"), "old")
	if err := os.Chmod(old, 0o500); err != nil { //nolint:gosec // A read-only directory needs search permission.
		t.Fatal(err)
	}
	if err := r.clean(t.Context()); err == nil {
		t.Fatal("cleanup ignored undeletable material")
	}
	if err := os.Chmod(old, 0o700); err != nil { //nolint:gosec // Restore owner access for cleanup.
		t.Fatal(err)
	}
	if err := r.load(); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := r.clean(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
}
