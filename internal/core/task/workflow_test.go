package task

import "testing"

func TestWorkflowDecisions(t *testing.T) {
	for _, tc := range []struct {
		name    string
		attempt Attempt
		change  Change
		action  Action
		status  Status
	}{
		{"release update", Attempt{Type: TypeUpdate, Status: StatusRunning, Phase: PhasePreparing}, Change{Event: UpdatePrepared}, Offer, StatusPending},
		{"confirm migration", Attempt{Type: TypeMigrate, Status: StatusAwaitingConfirmation}, Change{Event: Confirmed}, Claim, StatusPending},
		{"confirm restore", Attempt{Type: TypeRestore, Status: StatusAwaitingConfirmation, Execution: Execution{ExecutionID: "old", ExecutionState: ExecutionCompleted}}, Change{Event: Confirmed}, Offer, StatusPending},
		{"defer restore", Attempt{Type: TypeRestore, Status: StatusRunning, Execution: Execution{ExecutionID: "g", ExecutionState: ExecutionOffered}}, Change{Event: RestoreDeferred, ExecutionID: "g"}, "", StatusAwaitingConfirmation},
		{"restore checkpoint", Attempt{Type: TypeRestore, Status: StatusRunning, Execution: Execution{ExecutionID: "g", ExecutionState: ExecutionAccepted}}, Change{Event: Reported, Status: StatusAwaitingConfirmation, ExecutionID: "g"}, "", StatusAwaitingConfirmation},
	} {
		t.Run(tc.name, func(t *testing.T) {
			op := Operation{OperationID: "op", Type: tc.attempt.Type}
			plans := []Attempt{tc.attempt}
			if err := op.Admit(plans); err != nil {
				t.Fatal(err)
			}
			a := plans[0]
			action, err := op.Apply(&a, tc.change)
			if err != nil || action != tc.action || op.Status != tc.status || a.Phase != "" || a.FinishedAt != nil {
				t.Fatalf("workflow decision: %q %+v %v", action, a, err)
			}
			if tc.status == StatusPending && a.ExecutionID != "" {
				t.Fatalf("reused grant %s", a.ExecutionID)
			}
		})
	}
}

func TestPreparationRoundsPreserveAdmissionOrder(t *testing.T) {
	rounds := PreparationRounds([]Attempt{
		{TaskID: "z", OperationID: "op", Round: 1},
		{TaskID: "other", OperationID: "other", Round: 1},
		{TaskID: "retry", OperationID: "op", Round: 2},
		{TaskID: "a", OperationID: "op", Round: 1},
	})
	if len(rounds) != 3 || len(rounds[0]) != 2 || rounds[0][0].TaskID != "z" || rounds[0][1].TaskID != "a" ||
		rounds[1][0].TaskID != "other" || rounds[2][0].TaskID != "retry" {
		t.Fatalf("mixed preparation rounds: %+v", rounds)
	}
}

func TestDelegationDoesNotAdvanceParentOrPublish(t *testing.T) {
	op := Operation{OperationID: "move", Type: TypeMigrate}
	plans := []Attempt{{TaskID: "parent", Status: StatusRunning}}
	if err := op.Admit(plans); err != nil {
		t.Fatal(err)
	}
	child := Attempt{TaskID: "child", Type: TypeDeploy, ParentTaskID: "parent", ParentStep: StepComposeUp, NodeID: "target"}
	if err := op.Delegate(plans[0], &child); err != nil {
		t.Fatal(err)
	}
	child.OperationID = op.OperationID
	if action, err := op.Next(child); err != nil || action != Offer {
		t.Fatalf("delegated deployment: %s %v", action, err)
	}
	child.Status = StatusRunning
	child.Execution = Execution{ExecutionID: "g", ExecutionState: ExecutionAccepted}
	action, err := op.Apply(&child, Change{Event: Reported, Status: StatusSucceeded, ExecutionID: "g"})
	if err != nil || action != "" || child.Status != StatusSucceeded || op.Status != StatusRunning || op.Total != 1 {
		t.Fatalf("delegated result: %s %+v %v", action, op, err)
	}
}
