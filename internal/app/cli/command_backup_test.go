package cli

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"

	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1/controllerv1connect"
)

type restoreFixture struct {
	controllerv1connect.BackupQueryServiceClient
	controllerv1connect.BackupCommandServiceClient
	request *controllerv1.RestoreBackupRequest
}

func (f *restoreFixture) GetBackup(context.Context, *controllerv1.GetBackupRequest) (*controllerv1.GetBackupResponse, error) {
	return &controllerv1.GetBackupResponse{
		Actions: &controllerv1.BackupActionCapabilities{Restore: &controllerv1.Capability{Enabled: true}},
		RestoreTargets: []*controllerv1.RestoreTarget{
			{NodeId: "main", ModeRequired: true, Modes: []string{"data_only", "backup_config"}},
			{NodeId: "new", Modes: []string{"backup_config"}},
		},
	}, nil
}

func (f *restoreFixture) RestoreBackup(_ context.Context, req *controllerv1.RestoreBackupRequest) (*controllerv1.OperationActionResponse, error) {
	f.request = req
	return &controllerv1.OperationActionResponse{AttemptId: "restore"}, nil
}

func TestBackupRestoreModeAndAdditionalItems(t *testing.T) {
	f := &restoreFixture{}
	var out, warning bytes.Buffer
	a := app{ctx: t.Context(), out: &out, errOut: &warning, client: &controllerClient{backupQueries: f, backupCommands: f}}
	for _, args := range [][]string{{"--yes", "main", "first"}, {"--yes", "--mode", "data_only", "new", "first"}, {"--yes", "missing", "first"}} {
		if err := a.execute(append([]string{"backup", "restore"}, args...)...); err == nil || f.request != nil {
			t.Fatalf("unexpected restore for %v: %v, %v", args, err, f.request)
		}
	}
	if err := a.execute("backup", "restore", "--yes", "--mode", "backup_config", "--additional-backup", "second,third", "main", "first"); err != nil {
		t.Fatal(err)
	}
	if f.request.GetMode() != "backup_config" || f.request.GetBackupId() != "first" || !slices.Equal(f.request.GetAdditionalBackupIds(), []string{"second", "third"}) || !strings.Contains(warning.String(), "unselected data") {
		t.Fatalf("unexpected restore: %v, %s", f.request, warning.String())
	}
	if err := a.execute("backup", "restore", "--yes", "new", "first"); err != nil || f.request.GetNodeId() != "new" || f.request.GetMode() != "" {
		t.Fatalf("expected server-selected mode: %v, %v", err, f.request)
	}
}
