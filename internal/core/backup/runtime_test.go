package backup

import (
	"slices"
	"testing"
)

func TestRestoreDecisions(t *testing.T) {
	for _, tc := range []struct {
		action, phase string
		want          []string
	}{
		{ActionApply, PhaseStaging, nil},
		{ActionApply, PhaseCutover, []string{ActionRollback}},
		{ActionApply, PhaseSwitched, []string{ActionRollback, ActionConfirm}},
		{ActionRollback, PhaseRollingBack, []string{ActionRollback}},
		{ActionRollback, PhaseRecovered, []string{ActionRollback}},
		{ActionRollback, PhaseCleaning, []string{ActionRollback}},
		{ActionConfirm, PhaseCleaning, []string{ActionConfirm}},
		{ActionImport, PhaseSwitched, nil},
		{ActionMigration, PhaseSwitched, nil},
	} {
		p := RestorePlan{Action: tc.action, Progress: RestoreProgress{Phase: tc.phase}}
		if got := p.Decisions(); !slices.Equal(got, tc.want) {
			t.Errorf("%s/%s: got %v, want %v", tc.action, tc.phase, got, tc.want)
		}
	}
}
