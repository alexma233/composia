package task

import (
	"errors"
	"testing"
)

func TestExecutionAdvancesOnlyUnfinishedSteps(t *testing.T) {
	var saved []Step
	run := Workflow{TaskID: "one", Save: func(s Step, _ error) error {
		saved = append(saved, s)
		return nil
	}}
	if err := run.Step(StepBackup, func() error { return ErrWaiting }); !errors.Is(err, ErrWaiting) {
		t.Fatal(err)
	}
	if len(saved) != 1 || saved[0].Status != StatusRunning || saved[0].FinishedAt != nil {
		t.Fatalf("lost wait: %+v", saved)
	}
	run.Steps = saved
	if err := run.Step(StepBackup, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if len(saved) != 2 || saved[1].Status != StatusSucceeded || saved[1].StartedAt != saved[0].StartedAt || saved[1].FinishedAt == nil {
		t.Fatalf("bad completion: %+v", saved)
	}
	run.Steps = saved[1:]
	if err := run.Step(StepBackup, func() error { t.Fatal("repeated backup"); return nil }); err != nil {
		t.Fatal(err)
	}
	failure := errors.New("pull failed")
	if err := run.Step(StepPull, func() error { return failure }); !errors.Is(err, failure) || len(saved) != 4 || saved[3].Status != StatusFailed {
		t.Fatalf("failure: %v %+v", err, saved)
	}
	run.Save = func(Step, error) error { return failure }
	if err := run.Step(StepComposeUp, func() error { t.Fatal("ran before recording start"); return nil }); !errors.Is(err, failure) {
		t.Fatal(err)
	}
}
