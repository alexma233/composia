package task

import (
	"errors"
	"fmt"
)

// A migration preflight is agent work even though its parent is controller-owned.
func (a Attempt) controllerOwned() bool {
	return a.ParentTaskID == "" && IsControllerOwnedType(a.Type)
}

func (a Attempt) IsMigration() bool {
	return a.Type == TypeMigrate || a.Type == TypeMigrateRollback
}

func (a Attempt) preparingUpdate() bool {
	return a.Type == TypeUpdate && a.ParentTaskID == "" && a.Status == StatusRunning && a.Phase == PhasePreparing
}

func (a Attempt) phaseAction() (Action, error) {
	switch a.Phase {
	case PhasePreparing:
		if !a.preparingUpdate() {
			return "", errors.New("invalid update preparation")
		}
		if a.Plan.UpdateBackup {
			return Prepare, nil
		}
		return Edit, nil
	case PhasePublishing:
		if !a.PublishesService() {
			return "", errors.New("invalid service publication")
		}
		return Publish, nil
	default:
		return "", fmt.Errorf("invalid attempt phase %q", a.Phase)
	}
}

// A successful install closes the grant, but publication still owns the target.
func (a Attempt) decideReport(result Status) (Attempt, error) {
	switch {
	case result == StatusSucceeded && a.PublishesService():
		a.Phase = PhasePublishing
	case result.Terminal(), a.Type == TypeRestore && result == StatusAwaitingConfirmation:
		a.Status = result
	default:
		return a, errors.New("invalid execution report")
	}
	return a, nil
}

func (a Attempt) decideWorkflowChange(change Change) (Attempt, error) {
	switch change.Event {
	case UpdatePrepared:
		if !a.preparingUpdate() {
			return a, errors.New("update is not preparing")
		}
		a.Status, a.Phase = StatusPending, ""
	case Confirmed:
		if a.Status != StatusAwaitingConfirmation || a.ParentTaskID != "" || (a.Type != TypeRestore && a.Type != TypeMigrate) {
			return a, errors.New("attempt is not awaiting confirmation")
		}
		a.Status, a.Execution = StatusPending, Execution{}
	case RestoreDeferred:
		if a.Type != TypeRestore || a.Status != StatusRunning || a.ExecutionState != ExecutionOffered || a.ExecutionID != change.ExecutionID {
			return a, errors.New("restore offer is no longer current")
		}
		a.Status = StatusAwaitingConfirmation
	default:
		return a, errors.New("unknown operation event")
	}
	return a, nil
}

// A shared Git edit must never combine different operations or retry rounds.
func PreparationRounds(active []Attempt) [][]Attempt {
	var updates [][]Attempt
	type round struct {
		operation string
		number    uint32
	}
	positions := make(map[round]int)
	for _, record := range active {
		key := round{record.OperationID, record.Round}
		i, ok := positions[key]
		if !ok {
			i = len(updates)
			positions[key] = i
			updates = append(updates, nil)
		}
		updates[i] = append(updates[i], record)
	}
	return updates
}

// The image check owns one notification after all its selected updates leave preparation.
func (op *Operation) ImageUpdateReady() bool {
	if op.ImageCheckID == "" || op.Type != TypeUpdate || op.Round != 1 {
		return false
	}
	for _, a := range op.Latest {
		if a.Phase == PhasePreparing || a.Status == StatusFailed || a.Status == StatusCancelled {
			return false
		}
	}
	return true
}

// A delegated attempt belongs to a step and cannot create a new operation or publication.
func (op *Operation) Delegate(parent Attempt, child *Attempt) error {
	if parent.OperationID != op.OperationID || parent.ParentTaskID != "" || parent.Status != StatusRunning ||
		child.ParentTaskID != parent.TaskID || child.ParentStep == "" || child.NodeID == "" || child.ServiceName != parent.ServiceName {
		return errors.New("invalid delegated attempt")
	}
	if parent.preparingUpdate() {
		if child.Type != TypeBackup || child.NodeID != parent.NodeID || child.ParentStep != StepBackup {
			return errors.New("invalid update backup")
		}
	} else if !parent.IsMigration() {
		return errors.New("operation does not delegate work")
	}
	child.Source, child.TriggeredBy = parent.Source, parent.TriggeredBy
	child.Status, child.Round = StatusPending, parent.Round
	return nil
}

// Only a migration's final status write is safe to resume after a controller restart.
func (a Attempt) InterruptionReason(finalized bool) string {
	switch {
	case a.preparingUpdate():
		return "update preparation was interrupted by a controller restart"
	case a.IsMigration():
		if finalized {
			return ""
		}
		return "migration interrupted by controller restart; preserve both sides and inspect the last execution before recovery"
	case a.Status == StatusRunning:
		return "network change interrupted by controller restart; verify the external state"
	}
	return ""
}
