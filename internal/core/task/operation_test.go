package task

import (
	"testing"
	"time"
)

func TestOperationRounds(t *testing.T) {
	intent := Operation{OperationID: "op", Type: TypeUpdate, ServiceName: "app"}
	first := []Attempt{
		{TaskID: "one", NodeID: "main", Type: TypeUpdate, ServiceName: "app", Status: StatusPending},
		{TaskID: "two", NodeID: "edge", Type: TypeUpdate, ServiceName: "app", Status: StatusPending},
	}
	if err := intent.Admit(first); err != nil {
		t.Fatal(err)
	}
	if !first[0].PublishesService() || Summarize(first).Status != StatusPending {
		t.Fatal("missing initial intent")
	}
	first[0].Status = StatusSucceeded
	first[1].Status = StatusFailed
	op := Summarize(first)
	failed, err := op.RetryTargets()
	if err != nil || len(failed) != 1 || failed[0].TaskID != "two" {
		t.Fatalf("retry targets: %v %v", failed, err)
	}
	retry := []Attempt{{TaskID: "three", AttemptOfTaskID: "two", NodeID: "edge", Type: TypeUpdate, ServiceName: "app", Status: StatusPending}}
	if err := op.Admit(retry); err != nil {
		t.Fatal(err)
	}
	op = Summarize([]Attempt{first[0], first[1], retry[0]})
	if op.Round != 2 || op.Total != 2 || op.Failed != 0 || op.Status != StatusRunning || op.Succeeded != 1 || op.Latest[1].TaskID != "three" {
		t.Fatalf("retry projection: %+v", op)
	}
	if _, err := op.RetryTargets(); err == nil {
		t.Fatal("active operation is not retryable")
	}
	if err := intent.Admit([]Attempt{first[0], first[0]}); err == nil {
		t.Fatal("duplicate target admitted")
	}
}

func TestOperationStatePrecedence(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct{ a, b, want Status }{
		{StatusPending, StatusPending, StatusPending},
		{StatusPending, StatusFailed, StatusRunning},
		{StatusAwaitingConfirmation, StatusRunning, StatusRunning},
		{StatusFailed, StatusAwaitingConfirmation, StatusAwaitingConfirmation},
		{StatusCancelled, StatusFailed, StatusFailed},
		{StatusSucceeded, StatusCancelled, StatusCancelled},
		{StatusSucceeded, StatusSucceeded, StatusSucceeded},
	} {
		op := Summarize([]Attempt{{NodeID: "a", Round: 1, Status: tc.a, FinishedAt: &now}, {NodeID: "b", Round: 1, Status: tc.b, FinishedAt: &now}})
		if op.Status != tc.want || (op.FinishedAt != nil) != tc.want.Terminal() {
			t.Fatalf("%s and %s: %s", tc.a, tc.b, op.Status)
		}
	}
}

func TestOperationDecidesDeliveryAndCompletion(t *testing.T) {
	op := Operation{OperationID: "op", Type: TypeDeploy, Source: SourceWeb}
	plans := []Attempt{{TaskID: "main", NodeID: "main"}}
	if err := op.Admit(plans); err != nil {
		t.Fatal(err)
	}
	a := plans[0]
	if next, err := op.Next(a); err != nil || next != Offer {
		t.Fatalf("first action: %s %v", next, err)
	}
	if _, err := op.Apply(&a, Change{Event: Claimed}); err == nil {
		t.Fatal("controller claimed agent work")
	}
	if next, err := op.Apply(&a, Change{Event: Claimed, ExecutionID: "grant"}); err != nil || next != "" {
		t.Fatalf("claim: %s %v", next, err)
	}
	if _, err := op.Apply(&a, Change{Event: Reported, ExecutionID: "grant", Status: StatusSucceeded}); err == nil {
		t.Fatal("unaccepted result")
	}
	a.ExecutionState = ExecutionAccepted
	if next, err := op.Apply(&a, Change{Event: Reported, ExecutionID: "grant", Status: StatusSucceeded}); err != nil || next != Publish || a.Phase != PhasePublishing || op.Status != StatusRunning {
		t.Fatalf("publication: %s %v", next, err)
	}
	if next, err := op.Apply(&a, Change{Event: Finished, Status: StatusFailed}); err != nil || next != Complete || op.Status != StatusFailed {
		t.Fatalf("outcome: %s %v", next, err)
	}
	if _, err := op.Apply(&a, Change{Event: Claimed, ExecutionID: "another"}); err == nil {
		t.Fatal("a terminal attempt was reclaimed")
	}
}
