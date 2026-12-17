package task

import (
	"errors"
	"fmt"
	"slices"
	"time"
)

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

type Action string

const (
	Offer    Action = "agent"
	Claim    Action = "controller"
	Advance  Action = "advance"
	Prepare  Action = "prepare"
	Edit     Action = "edit"
	Publish  Action = "publish"
	Complete Action = "task_completed"
)

// A rejected transition must leave both the attempt and the operation untouched.
func (op *Operation) Apply(a *Attempt, change Change) (Action, error) {
	if a.Status.Terminal() {
		return "", errors.New("attempt is already terminal")
	}
	next, err := a.transition(change)
	if err != nil {
		return "", err
	}
	next.ErrorSummary, next.FinishedAt = change.ErrorSummary, nil
	if next.Status.Terminal() {
		next.FinishedAt = &change.At
	}
	action, err := op.Next(next)
	if err != nil {
		return "", err
	}
	if next.ParentTaskID == "" {
		i := slices.IndexFunc(op.Latest, func(latest Attempt) bool {
			return latest.TaskID == next.TaskID && latest.Round == next.Round && latest.NodeID == next.NodeID
		})
		if i < 0 {
			return "", errors.New("cannot advance a superseded attempt")
		}
		op.Latest[i] = next
		op.aggregate()
	}
	*a = next
	return action, nil
}

func (a Attempt) transition(change Change) (Attempt, error) {
	switch change.Event {
	case Claimed:
		if a.Status != StatusPending || a.controllerOwned() != (change.ExecutionID == "") {
			return a, errors.New("attempt is not available to this executor")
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
			return a, errors.New("only an expired offer can be requeued")
		}
		a.Status, a.StartedAt, a.Execution = StatusPending, nil, Execution{}
	case Reported:
		if a.Status != StatusRunning || !a.CanReport() || a.ExecutionID != change.ExecutionID {
			return a, errors.New("invalid execution report")
		}
		return a.decideReport(change.Status)
	case Finished:
		if !change.Status.Terminal() {
			return a, errors.New("invalid terminal status")
		}
		a.Status, a.Phase = change.Status, ""
	default:
		return a.decideWorkflowChange(change)
	}
	return a, nil
}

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
		if a.controllerOwned() {
			return Claim, nil
		}
		return Offer, nil
	case StatusRunning:
		if a.Phase != "" {
			return a.phaseAction()
		}
		if a.controllerOwned() {
			return Advance, nil
		}
	case StatusAwaitingConfirmation:
	case StatusFailed, StatusCancelled, StatusSucceeded:
		if a.ParentTaskID == "" {
			return Complete, nil
		}
	default:
		return "", fmt.Errorf("invalid attempt status %q", a.Status)
	}
	return "", nil
}
