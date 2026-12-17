package task

import (
	"errors"
	"fmt"
	"time"
)

type ExecutionState string

const (
	ExecutionOffered   ExecutionState = "offered"
	ExecutionAccepted  ExecutionState = "accepted"
	ExecutionLeaseLost ExecutionState = "lease_lost"
	ExecutionExpired   ExecutionState = "expired"
	ExecutionCompleted ExecutionState = "completed"
)

// Execution authorizes one delivery. A redelivery never reuses a grant.
type Execution struct {
	ExecutionID          string
	ExecutionState       ExecutionState
	OfferedAt            *time.Time
	LeaseExpiresAt       *time.Time
	ExecutionAcceptedAt  *time.Time
	ExecutionHeartbeatAt *time.Time
	CompletedAt          *time.Time
	Result               Status
	ResultError          string
}

func (e Execution) CanReport() bool {
	return e.ExecutionState == ExecutionAccepted || e.ExecutionState == ExecutionLeaseLost
}

// ErrWaiting leaves a step open until its delegated work has a known outcome.
var ErrWaiting = errors.New("waiting for delegated work")

// Workflow runs a workflow against a single attempt, never a previous retry's progress.
type Workflow struct {
	TaskID string
	Steps  []Step
	Save   func(Step, error) error
}

func (e Workflow) Step(name StepName, run func() error) error {
	return e.advance(name, run, false)
}

// Delegated work persists the initial step together with the child, not before it.
func (e Workflow) Delegate(name StepName, run func() error) error {
	return e.advance(name, run, true)
}

func (e Workflow) advance(name StepName, run func() error, delegated bool) error {
	var step Step
	for _, previous := range e.Steps {
		if previous.TaskID != e.TaskID || previous.StepName != name {
			continue
		}
		switch previous.Status {
		case StatusSucceeded:
			return nil
		case StatusFailed, StatusCancelled:
			return fmt.Errorf("step %s already %s", name, previous.Status)
		case StatusRunning:
			step = previous
		case StatusAwaitingConfirmation:
			return ErrWaiting
		case StatusPending:
		default:
			return fmt.Errorf("unexpected step status %q", previous.Status)
		}
		break
	}
	if step.Status != StatusRunning {
		start := time.Now().UTC()
		step = Step{TaskID: e.TaskID, StepName: name, Status: StatusRunning, StartedAt: &start}
		if !delegated {
			if err := e.Save(step, nil); err != nil {
				return err
			}
		}
	}
	err := run()
	if errors.Is(err, ErrWaiting) {
		return err
	}
	finish := time.Now().UTC()
	step.FinishedAt = &finish
	step.Status = StatusSucceeded
	if err != nil {
		step.Status = StatusFailed
	}
	if saveErr := e.Save(step, err); saveErr != nil {
		return errors.Join(err, saveErr)
	}
	return err
}

func (s Status) Terminal() bool {
	return s == StatusSucceeded || s == StatusFailed || s == StatusCancelled
}
