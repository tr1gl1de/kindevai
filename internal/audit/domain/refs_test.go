package domain

import (
	"slices"
	"testing"
)

func TestRefsCollectsRunnersTasksAndApprovalsOnce(t *testing.T) {
	t.Parallel()
	events := []Event{
		{Actor: Actor{Type: ActorRunner, ID: "R1", Label: "R1"}, Subject: "task:T1", Details: map[string]string{"runnerId": "R2"}},
		{Actor: Actor{Type: ActorUser, ID: "U1", Label: "max"}, Subject: "approval:A1", Details: map[string]string{"taskId": "T2"}},
		{Actor: Actor{Type: ActorSystem}, Subject: "runner:R1", Details: map[string]string{"approvalId": "A1", "step": "s1"}},
		{Actor: Actor{Type: ActorSystem}, Subject: "user:U1"},
		{Actor: Actor{Type: ActorSystem}, Subject: "task:"}, // no id: nothing to name
	}
	got := Refs(events)
	want := map[RefType][]string{RefRunner: {"R1", "R2"}, RefTask: {"T1", "T2"}, RefApproval: {"A1"}}
	for typ, ids := range want {
		if !slices.Equal(got[typ], ids) {
			t.Errorf("Refs()[%s] = %v, want %v", typ, got[typ], ids)
		}
	}
	if len(got) != len(want) {
		t.Errorf("Refs() = %v, want only %v", got, want)
	}
}

func TestRefKeyIsTypeColonID(t *testing.T) {
	t.Parallel()
	if k := RefKey(RefTask, "T1"); k != "task:T1" {
		t.Fatalf("RefKey = %q", k)
	}
}
