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

type Event uint8

const (
	Claimed Event = iota + 1
	OfferExpired
	UpdatePrepared
	Confirmed
	RestoreDeferred
	Reported
	Finished
)

type Change struct {
	Event        Event
	At           time.Time
	Status       Status
	ErrorSummary string
	ExecutionID  string
}

// Deciding before persistence prevents workers from inventing independent lifecycle transitions.
func (op *Operation) Apply(a *Attempt, change Change) (Action, error) {
	if a.Status.Terminal() {
		return "", errors.New("attempt is already terminal")
	}
	switch change.Event {
	case Claimed:
		if a.Status != StatusPending || (a.ParentTaskID == "" && IsControllerOwnedType(op.Type)) != (change.ExecutionID == "") {
			return "", errors.New("attempt is not available to this executor")
		}
		a.Status = StatusRunning
		if a.StartedAt == nil {
			a.StartedAt = &change.At
		}
		if change.ExecutionID != "" {
			a.Execution = Execution{ExecutionID: change.ExecutionID, ExecutionState: ExecutionOffered, OfferedAt: &change.At}
		}
	case OfferExpired:
		if a.Status != StatusRunning || a.ExecutionState != ExecutionExpired {
			return "", errors.New("only an expired offer can be requeued")
		}
		a.Status, a.StartedAt, a.Execution = StatusPending, nil, Execution{}
	case UpdatePrepared:
		if a.Type != TypeUpdate || a.Status != StatusRunning || a.Phase != PhasePreparing {
			return "", errors.New("update is not preparing")
		}
		a.Status, a.Phase = StatusPending, ""
	case Confirmed:
		if a.Status != StatusAwaitingConfirmation || a.ParentTaskID != "" || (a.Type != TypeRestore && a.Type != TypeMigrate) {
			return "", errors.New("attempt is not awaiting confirmation")
		}
		a.Status, a.Execution = StatusPending, Execution{}
	case RestoreDeferred:
		if a.Type != TypeRestore || a.Status != StatusRunning || a.ExecutionState != ExecutionOffered || a.ExecutionID != change.ExecutionID {
			return "", errors.New("restore offer is no longer current")
		}
		a.Status = StatusAwaitingConfirmation
	case Reported:
		if a.Status != StatusRunning || !a.CanReport() || a.ExecutionID != change.ExecutionID ||
			(!change.Status.Terminal() && (a.Type != TypeRestore || change.Status != StatusAwaitingConfirmation)) {
			return "", errors.New("invalid execution report")
		}
		a.Status = change.Status
		if a.PublishesService() && a.Status == StatusSucceeded {
			a.Status, a.Phase = StatusRunning, PhasePublishing
		}
	case Finished:
		if !change.Status.Terminal() {
			return "", errors.New("invalid terminal status")
		}
		a.Status, a.Phase = change.Status, ""
	default:
		return "", errors.New("unknown operation event")
	}
	a.ErrorSummary, a.FinishedAt = change.ErrorSummary, nil
	if a.Status.Terminal() {
		a.FinishedAt = &change.At
	}
	return op.advanceAttempt(*a)
}

// A delegated attempt belongs to a step and cannot create a new operation or publication.
func (op *Operation) Delegate(parent Attempt, child *Attempt) error {
	if parent.OperationID != op.OperationID || parent.ParentTaskID != "" || parent.Status != StatusRunning ||
		child.ParentTaskID != parent.TaskID || child.ParentStep == "" || child.NodeID == "" || child.ServiceName != parent.ServiceName {
		return errors.New("invalid delegated attempt")
	}
	switch parent.Type {
	case TypeUpdate:
		if parent.Phase != PhasePreparing || child.Type != TypeBackup || child.NodeID != parent.NodeID || child.ParentStep != StepBackup {
			return errors.New("invalid update backup")
		}
	case TypeMigrate, TypeMigrateRollback:
	default:
		return errors.New("operation does not delegate work")
	}
	child.Source, child.TriggeredBy = parent.Source, parent.TriggeredBy
	child.Status, child.Round = StatusPending, parent.Round
	return nil
}

// Only a migration's final status write is safe to resume after a controller restart.
func (a Attempt) InterruptionReason(finalized bool) string {
	switch {
	case a.Phase == PhasePreparing:
		return "update preparation was interrupted by a controller restart"
	case a.Type == TypeMigrate || a.Type == TypeMigrateRollback:
		if finalized {
			return ""
		}
		return "migration interrupted by controller restart; preserve both sides and inspect the last execution before recovery"
	default:
		return "network change interrupted by controller restart; verify the external state"
	}
}

type Action string

const (
	Offer    Action = "agent"
	Claim    Action = "controller"
	Advance  Action = "advance"
	Prepare  Action = "prepare"
	Edit     Action = "edit"
	Publish  Action = "deploy_publication"
	Complete Action = "task_completed"
)

// Next is shared by admission, redelivery, confirmation, completion and upgrade.
func (op *Operation) Next(a Attempt) (Action, error) {
	if op.OperationID == "" || a.OperationID != op.OperationID {
		return "", errors.New("attempt does not belong to operation")
	}
	if a.ParentTaskID == "" && a.Type != op.Type {
		return "", errors.New("attempt kind does not match operation")
	}
	switch a.Status {
	case StatusPending:
		if a.ParentTaskID == "" && IsControllerOwnedType(op.Type) {
			return Claim, nil
		}
		return Offer, nil
	case StatusRunning:
		switch a.Phase {
		case PhasePreparing:
			if op.Type != TypeUpdate || a.ParentTaskID != "" {
				return "", errors.New("invalid update preparation")
			}
			if a.BackupBeforeUpdate {
				return Prepare, nil
			}
			return Edit, nil
		case PhasePublishing:
			if !a.PublishesService() {
				return "", errors.New("invalid service publication")
			}
			return Publish, nil
		case "":
			if a.ParentTaskID == "" && IsControllerOwnedType(op.Type) {
				return Advance, nil
			}
			return "", nil
		default:
			return "", fmt.Errorf("invalid attempt phase %q", a.Phase)
		}
	case StatusAwaitingConfirmation:
		return "", nil
	case StatusFailed, StatusCancelled, StatusSucceeded:
		if a.ParentTaskID == "" {
			return Complete, nil
		}
		return "", nil
	default:
		return "", fmt.Errorf("invalid attempt status %q", a.Status)
	}
}

func (op *Operation) advanceAttempt(a Attempt) (Action, error) {
	action, err := op.Next(a)
	if err != nil || a.ParentTaskID != "" {
		return action, err
	}
	for i, latest := range op.Latest {
		if latest.TaskID == a.TaskID && latest.Round == a.Round && latest.NodeID == a.NodeID {
			op.Latest[i] = a
			op.aggregate()
			return action, nil
		}
	}
	return "", errors.New("cannot advance a superseded attempt")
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
