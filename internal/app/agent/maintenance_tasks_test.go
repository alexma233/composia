package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunDockerPruneBuildsTargetCommand(t *testing.T) {
	t.Parallel()

	for target, want := range map[string]string{
		"images_all":         "image prune -a -f",
		"system":             "system prune -f",
		"system_all":         "system prune -a -f",
		"system_all_volumes": "system prune -a --volumes -f",
	} {
		args, isAll, err := dockerPruneArgs(target)
		if got := strings.Join(args, " "); err != nil || isAll || got != want {
			t.Errorf("dockerPruneArgs(%q) = %q, %t, %v; want %q, false, nil", target, got, isAll, err, want)
		}
	}
}

func TestRunDockerPruneAllRunsEachTarget(t *testing.T) {
	log := installFakeDocker(t)
	if err := runDockerPrune(context.Background(), "all", func(string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	want := "container prune -f\nnetwork prune -f\nimage prune -f\nvolume prune -f\nbuilder prune -f\n"
	if got := readAgentTestFile(t, log); got != want {
		t.Fatalf("legacy prune commands = %q, want %q", got, want)
	}
}

func TestRunDockerPruneRejectsUnknownTarget(t *testing.T) {
	t.Parallel()

	err := runDockerPrune(context.Background(), "bad", func(string) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "unknown prune target") {
		t.Fatalf("expected unknown target error, got %v", err)
	}
}

func installFakeDocker(t *testing.T) string {
	t.Helper()

	return installFakeDockerScript(t, "#!/bin/sh\nprintf '%s\n' \"$*\" >> \"$TEST_DOCKER_LOG_FILE\"\n")
}

func installFakeDockerScript(t *testing.T, script string) string {
	t.Helper()

	rootDir := t.TempDir()
	binDir := filepath.Join(rootDir, "bin")
	logFile := filepath.Join(rootDir, "docker.log")
	if err := os.MkdirAll(binDir, 0o750); err != nil {
		t.Fatalf("create bin dir: %v", err)
	}
	dockerPath := filepath.Join(binDir, "docker")
	if err := os.WriteFile(dockerPath, []byte(script), 0o750); err != nil { //nolint:gosec
		t.Fatalf("write fake docker script: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("TEST_DOCKER_LOG_FILE", logFile)
	return logFile
}

func readAgentTestFile(t *testing.T, path string) string {
	t.Helper()

	content, err := os.ReadFile(path) //nolint:gosec
	if err != nil {
		t.Fatalf("read file %s: %v", path, err)
	}
	return string(content)
}
