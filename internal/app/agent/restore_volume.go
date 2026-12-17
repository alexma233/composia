package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
)

type restoreVolume struct {
	Name       string            `json:"Name"`
	Driver     string            `json:"Driver"`
	Mountpoint string            `json:"Mountpoint"`
	CreatedAt  string            `json:"CreatedAt"`
	Options    map[string]string `json:"Options"`
}

func (t *restoreTarget) inspectVolume(ctx context.Context, create bool) error {
	if !restoreName.MatchString(t.Name) {
		return fmt.Errorf("invalid restore volume name %q", t.Name)
	}
	if create {
		names, err := exec.CommandContext(ctx, "docker", "volume", "ls", "--format", "{{.Name}}").Output()
		if err != nil {
			return fmt.Errorf("list restore volumes: %w", err)
		}
		t.HadOld = slices.Contains(strings.Fields(string(names)), t.Name)
		if !t.HadOld {
			if err := exec.CommandContext(ctx, "docker", "volume", "create", "--driver", "local", t.Name).Run(); err != nil { //nolint:gosec // Only validated Docker volume names are accepted.
				return fmt.Errorf("create volume %q: %w", t.Name, err)
			}
		}
	}
	out, err := exec.CommandContext(ctx, "docker", "volume", "inspect", t.Name).Output() //nolint:gosec
	if err != nil {
		return fmt.Errorf("inspect volume %q: %w", t.Name, err)
	}
	var v []restoreVolume
	if json.Unmarshal(out, &v) != nil || len(v) != 1 || v[0].Name != t.Name || v[0].Driver != "local" || len(v[0].Options) > 0 || v[0].Mountpoint == "" || v[0].CreatedAt == "" {
		return fmt.Errorf("restore requires a plain local Docker volume without driver options: %q", t.Name)
	}
	if !create && t.Volume.Mountpoint != "" && (t.Volume.Mountpoint != v[0].Mountpoint || t.Volume.CreatedAt != v[0].CreatedAt) {
		return fmt.Errorf("restore volume %q was replaced", t.Name)
	}
	t.Volume = v[0]
	return nil
}

// Both rename endpoints must be inside one mount. Existing restore targets retain their root attributes.
const volumeScript = `
set -eu
cd /target
stage=".composia-$1"
owner=$2
exists(){ test -e "$1" || test -L "$1"; }
owned(){ test ! -L "$stage" && test -d "$stage" && test -f "$stage/$owner" && test ! -L "$stage/$owner"; }
move_entries(){
 for p in "$1"/* "$1"/.[!.]* "$1"/..?*; do
  exists "$p" || continue
  test "$p" != "./$stage" || continue
  test "${p##*/}" != "$stage"
  ! exists "$2/${p##*/}" || exit 1
  mv "$p" "$2/"
 done
}
case "$3" in
 size)
  set -o pipefail
  find . -exec stat -c %s {} + | awk '{n+=(int($1/4096)+1)*4096} END{printf "%.0f\n",n}'
  ;;
 digest)
  set -o pipefail
  tar -cf - . | sha256sum
  ;;
 probe|probe-rollback)
  if exists "$stage"; then
   test "$3" = probe-rollback && owned || exit 1
  fi
  unsafe=$(find . -mindepth 1 ! -type f ! -type d -print -quit)
  test -z "$unsafe"
  stat -c %d .
  df -Pk . | awk 'END{print $4}'
  stat -c '%u %g %a' .
  ;;
 empty) entry=$(find . -mindepth 1 -print -quit); test -z "$entry" ;;
 local-old)
  if exists "$stage" && exists "$stage/old"; then
   owned && test -d "$stage/old" && test ! -L "$stage/old" || exit 1
   echo available
  else
   echo absent
  fi
  ;;
 rollback-stage)
  if exists "$stage"; then
   owned || exit 1
  else
   umask 077; mkdir "$stage"; touch "$stage/$owner"
  fi
  if exists "$stage/rollback"; then
   previous=$(mktemp -d "$stage/displaced.XXXXXX")
   mv "$stage/rollback" "$previous/"
  fi
  mkdir "$stage/rollback"
  ;;
 stage) umask 077; mkdir "$stage"; touch "$stage/$owner" ;;
 switch|switch-empty|rollback-remote|rollback-old)
  if test "$3" = switch-empty; then
   entry=$(find . -mindepth 1 -maxdepth 1 ! -name "$stage" -print -quit); test -z "$entry"
  fi
  owned || exit 1
  case "$3" in
   rollback-*)
    next="$stage/rollback"
    if test "$3" = rollback-old; then next="$stage/old"; fi
    discard=$(mktemp -d "$stage/displaced.XXXXXX")
    ;;
   *) next="$stage/new"; discard="$stage/old"; mkdir "$discard" ;;
  esac
  test -d "$next" && test ! -L "$next" || exit 1
  move_entries . "$discard"
  move_entries "$next" .
  if test -n "${4:-}"; then
   chown "$4:$5" .
   chmod "$6" .
   test "$(stat -c '%u %g %a' .)" = "$4 $5 $6"
  fi
  sync
  ;;
 clean)
  exists "$stage" || exit 0
  owned || exit 1
  rm -rf "$stage"
  ;;
 *) exit 1 ;;
esac`

func (t *restoreTarget) volumeOp(ctx context.Context, op string) (string, error) {
	if !restoreName.MatchString(t.Token) || !restoreName.MatchString(t.Owner) || !restoreName.MatchString(t.Name) {
		return "", errors.New("invalid volume journal identity")
	}
	if err := t.inspectVolume(ctx, false); err != nil {
		return "", err
	}
	mount := "type=volume,volume-nocopy,src=" + t.Name + ",dst=/target"
	if op == "probe" || op == "probe-rollback" || op == "empty" || op == "local-old" || op == "size" || op == "digest" {
		mount += ",readonly"
	}
	args := []string{"run", "--rm", "--network", "none", "--mount", mount, "alpine:3.20", "sh", "-c", volumeScript, "sh", t.Token, t.Owner, op}
	if t.NewRoot != "" {
		switch op {
		case "switch", "switch-empty":
			args = append(args, strings.Fields(t.NewRoot)...)
		case "rollback-remote", "rollback-old":
			args = append(args, strings.Fields(t.OldRoot)...)
		}
	}
	cmd := exec.CommandContext(ctx, "docker", args...) //nolint:gosec
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%s restore volume %q: %w", op, t.Name, err)
	}
	return string(out), nil
}

func (t *restoreTarget) stageVolume(ctx context.Context, r *restoreRun, ref string) error {
	if _, err := t.volumeOp(ctx, "stage"); err != nil {
		return err
	}
	dest := "/composia-volume/.composia-" + t.Token + "/new"
	return r.stageSnapshot(ctx, t.Name+":/composia-volume:nocopy", ref, dest)
}

// Inspect only attribution and mount metadata; container environments can contain secrets.
func (r *restoreRun) exclusive(ctx context.Context, allowedProject string) error {
	out, err := exec.CommandContext(ctx, "docker", "ps", "-aq").Output()
	if err != nil {
		return fmt.Errorf("list restore owners: %w", err)
	}
	ids := strings.Fields(string(out))
	if len(ids) == 0 {
		return nil
	}
	args := []string{"inspect", "--type", "container", "--format", `{{json .Config.Labels}} {{json .Mounts}} {{json .State.Status}} {{.State.ExitCode}}`}
	out, err = exec.CommandContext(ctx, "docker", append(args, ids...)...).Output() //nolint:gosec
	if err != nil {
		return fmt.Errorf("inspect restore owners: %w", err)
	}
	dec := json.NewDecoder(strings.NewReader(string(out)))
	self, _ := os.Hostname()
	type owner struct {
		labels map[string]string
		mounts []struct {
			Name        string `json:"Name"`
			Source      string `json:"Source"`
			Destination string `json:"Destination"`
		}
		status string
		code   int
	}
	owners := make([]owner, len(ids))
	var agentProject, agentDir, agentRepo string
	for i, id := range ids {
		c := &owners[i]
		if dec.Decode(&c.labels) != nil || dec.Decode(&c.mounts) != nil || dec.Decode(&c.status) != nil || dec.Decode(&c.code) != nil {
			return errors.New("invalid container ownership metadata")
		}
		if id == self && c.labels["com.docker.compose.service"] == "agent" {
			agentProject = c.labels["com.docker.compose.project"]
			agentDir = c.labels["com.docker.compose.project.working_dir"]
			for _, m := range c.mounts {
				if m.Source != "" && m.Source == m.Destination && m.Source != r.Root && pathInside(m.Source, r.Root) {
					agentRepo = m.Source
				}
			}
		}
	}
	for i, c := range owners {
		if ids[i] == self {
			continue
		}
		labels := c.labels
		project := labels["com.docker.compose.project"]
		initDone := agentProject != "" && agentDir != "" && project == agentProject &&
			labels["com.docker.compose.project.working_dir"] == agentDir && labels["com.docker.compose.service"] == "init-perms-agent" &&
			!strings.EqualFold(labels["com.docker.compose.oneoff"], "true") && c.status == "exited" && c.code == 0
		if project != "" && (project == r.Before.ProjectName || project == r.After.ProjectName) {
			if project != allowedProject || labels["com.docker.compose.project.working_dir"] != r.Root || strings.EqualFold(labels["com.docker.compose.oneoff"], "true") {
				return fmt.Errorf("unexpected restore project %q; verify it is stopped and exclusively owned", project)
			}
			continue
		}
		for _, m := range c.mounts {
			sharedRepo := initDone && m.Source == agentRepo && m.Destination == agentRepo
			if !sharedRepo && m.Source != "" && (pathInside(m.Source, r.Root) || pathInside(r.Root, m.Source)) {
				return errors.New("another container mounts the restore service directory")
			}
			for _, t := range r.Targets {
				if t.IsVolume() && (m.Name == t.Name || m.Source != "" && (pathInside(m.Source, t.Volume.Mountpoint) || pathInside(t.Volume.Mountpoint, m.Source))) {
					return fmt.Errorf("another container mounts restore volume %q", t.Name)
				}
			}
		}
	}
	return nil
}
