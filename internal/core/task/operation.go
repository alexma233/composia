package task

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

type Operation struct {
	ImageCheckID                                 string
	OperationID                                  string
	Type                                         Type
	Source                                       Source
	TriggeredBy, ServiceName, NodeID             string
	Status                                       Status
	CreatedAt                                    time.Time
	StartedAt, FinishedAt                        *time.Time
	RepoRevision, OriginalRevision, ErrorSummary string
	Round, Total, Succeeded, Failed              uint32
	Attempts, Latest                             []Attempt
}

// Conflict scope is a property of the intent, not of the RPC that submitted it.
func (op *Operation) RequiresInactiveService() bool {
	return op.ServiceName != "" && (op.Type == TypeMigrate || op.Type == TypeMigrateRollback || op.Type == TypeCloudflareTunnelSync)
}

func (op *Operation) RequiresInactiveTargets() bool {
	// A full Caddy rebuild is node-scoped, unlike a single-service sync.
	if op.ServiceName == "" {
		return false
	}
	switch op.Type {
	case TypeDeploy, TypeUpdate, TypeStop, TypeRestart, TypeBackup, TypeRestore, TypeImageCheck, TypeDNSUpdate, TypeCaddySync, TypeCaddyReload:
		return true
	default:
		return false
	}
}

// Admit binds the next round to this intent before any target can be dispatched.
func (op *Operation) Admit(attempts []Attempt) error {
	if op.OperationID == "" || op.Type == "" || len(attempts) == 0 {
		return errors.New("operation ID, type and targets are required")
	}
	retry := op.Round != 0
	previous := make(map[string]Attempt)
	if retry {
		failed, err := op.RetryTargets()
		if err != nil {
			return err
		}
		for _, a := range failed {
			previous[a.NodeID] = a
		}
	}
	seen := make(map[string]bool)
	for _, a := range attempts {
		if a.Type != "" && a.Type != op.Type || a.ServiceName != "" && a.ServiceName != op.ServiceName ||
			a.OperationID != "" && a.OperationID != op.OperationID || a.ParentTaskID != "" || a.ParentStep != "" || seen[a.NodeID] {
			return fmt.Errorf("invalid operation target %q", a.NodeID)
		}
		if retry {
			old, ok := previous[a.NodeID]
			if !ok || old.TaskID != a.AttemptOfTaskID {
				return fmt.Errorf("target %q is not a current failed attempt", a.NodeID)
			}
		}
		seen[a.NodeID] = true
	}
	op.Round++
	for i := range attempts {
		a := &attempts[i]
		a.Type, a.ServiceName, a.OperationID, a.Round = op.Type, op.ServiceName, op.OperationID, op.Round
		if a.Source == "" {
			a.Source = op.Source
		}
		if a.TriggeredBy == "" {
			a.TriggeredBy = op.TriggeredBy
		}
		if a.OriginalRevision == "" && op.Round == 1 {
			a.OriginalRevision = a.RepoRevision
		}
		if a.Status == "" {
			a.Status = StatusPending
		}
	}
	if retry {
		for _, next := range attempts {
			for i, old := range op.Latest {
				if old.NodeID == next.NodeID {
					op.Latest[i] = next
					break
				}
			}
		}
	} else {
		op.Latest = append([]Attempt(nil), attempts...)
	}
	op.aggregate()
	return nil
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

func (op *Operation) RetryTargets() ([]Attempt, error) {
	if op.Status != StatusFailed || op.OperationID == "" {
		return nil, errors.New("only failed operations can be retried")
	}
	switch op.Type {
	case TypeMigrate, TypeDeploy, TypeUpdate, TypeBackup, TypeStop, TypeRestart, TypeImageCheck:
	default:
		return nil, fmt.Errorf("operation type %q cannot be retried", op.Type)
	}
	var failed []Attempt
	for _, attempt := range op.Latest {
		if attempt.Status == StatusFailed {
			failed = append(failed, attempt)
		}
	}
	if len(failed) == 0 {
		return nil, errors.New("operation has no failed targets")
	}
	return failed, nil
}

// Attempts must be ordered by round and admission, even when timestamps tie.
func Summarize(attempts []Attempt) Operation {
	if len(attempts) == 0 {
		return Operation{}
	}
	first := attempts[0]
	op := Operation{
		OperationID: first.OperationID, Round: attempts[len(attempts)-1].Round,
		Type: first.Type, ServiceName: first.ServiceName, Source: first.Source, TriggeredBy: first.TriggeredBy,
		CreatedAt: first.CreatedAt, RepoRevision: first.RepoRevision, OriginalRevision: first.OriginalRevision, Attempts: attempts,
	}
	positions := make(map[string]int)
	for _, r := range attempts {
		if i, ok := positions[r.NodeID]; ok {
			op.Latest[i] = r
		} else {
			positions[r.NodeID] = len(op.Latest)
			op.Latest = append(op.Latest, r)
		}
	}
	op.aggregate()
	op.IncludeHistory()
	return op
}

// Current targets, not the length of history, determine the cost of a write.
func (op *Operation) aggregate() {
	op.NodeID, op.ErrorSummary = "", ""
	op.Succeeded, op.Failed, op.FinishedAt = 0, 0, nil
	op.Total = 0
	if len(op.Latest) == 1 {
		op.NodeID = op.Latest[0].NodeID
	}
	var pending, running, waiting, cancelled int
	for _, r := range op.Latest {
		op.Total++
		switch r.Status {
		case StatusPending:
			pending++
		case StatusRunning:
			running++
		case StatusAwaitingConfirmation:
			waiting++
		case StatusSucceeded:
			op.Succeeded++
		case StatusFailed:
			op.Failed++
		case StatusCancelled:
			cancelled++
		}
	}
	switch {
	case pending == len(op.Latest) && op.Round == 1:
		op.Status = StatusPending
	case running+pending > 0:
		op.Status = StatusRunning
	case waiting > 0:
		op.Status = StatusAwaitingConfirmation
	case op.Failed > 0:
		op.Status = StatusFailed
	case cancelled > 0:
		op.Status = StatusCancelled
	default:
		op.Status = StatusSucceeded
	}
}

// Enrich a detail query without replacing the stored outcome with an independent calculation.
func (op *Operation) IncludeHistory() {
	if len(op.Attempts) == 0 {
		return
	}
	op.OriginalRevision, op.RepoRevision = op.Attempts[0].OriginalRevision, op.Attempts[0].RepoRevision
	for _, r := range op.Attempts {
		if r.StartedAt != nil && (op.StartedAt == nil || r.StartedAt.Before(*op.StartedAt)) {
			op.StartedAt = r.StartedAt
		}
	}
	var reasons []string
	for _, r := range op.Latest {
		if r.FinishedAt != nil && (op.FinishedAt == nil || r.FinishedAt.After(*op.FinishedAt)) {
			op.FinishedAt = r.FinishedAt
		}
		if r.OriginalRevision != op.OriginalRevision {
			op.OriginalRevision = ""
		}
		if r.RepoRevision != op.RepoRevision {
			op.RepoRevision = ""
		}
		if r.Status == StatusFailed || r.Status == StatusCancelled {
			reason := r.ErrorSummary
			if reason == "" {
				reason = string(r.Status)
			}
			if r.NodeID != "" {
				reason = fmt.Sprintf("%s: %s", r.NodeID, reason)
			}
			reasons = append(reasons, reason)
		}
	}
	if !op.Status.Terminal() {
		op.FinishedAt = nil
	}
	op.ErrorSummary = strings.Join(reasons, "\n")
	if len(op.Latest) == 1 && op.Status == StatusAwaitingConfirmation {
		op.ErrorSummary = op.Latest[0].ErrorSummary
	}
}
