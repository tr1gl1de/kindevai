package domain

import (
	"errors"
	"testing"
	"time"
)

// KIN-240 (RFC KB KIN-A-34 §3.2): a task names the tracker issue it came from by provider and key.
func TestIssueRefValidate(t *testing.T) {
	t.Parallel()
	for _, ok := range []IssueRef{{}, YouTrackRef("KIN-7"), {Provider: IssueProviderYouTrack, Key: "MY_PRJ-12"},
		{Provider: IssueProviderLocal, Key: "DEMO-1"}} {
		if err := ok.Validate(); err != nil {
			t.Errorf("%+v: %v", ok, err)
		}
	}
	for _, bad := range []IssueRef{{Key: "KIN-7"}, {Provider: IssueProviderYouTrack}, {Provider: "jira", Key: "J-1"},
		{Provider: IssueProviderYouTrack, Key: "kin-7"}, {Provider: IssueProviderLocal, Key: "MY_PRJ-1"},
		{Provider: IssueProviderLocal, Key: "D-1"}, {Provider: IssueProviderLocal, Key: "DEMO-0"}} {
		var v *ValidationError
		if err := bad.Validate(); !errors.As(err, &v) || v.Field != "issue" {
			t.Errorf("%+v: %v, want an issue validation error", bad, err)
		}
	}
}

func TestTaskIssueRef(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
	yt, err := NewTask("t1", "p1", "From YouTrack", "KIN-7", "u1", now)
	if err != nil {
		t.Fatal(err)
	}
	if got := yt.Issue(); got != YouTrackRef("KIN-7") || got.IsZero() || got.String() != "KIN-7" {
		t.Fatalf("Issue() = %+v", got)
	}
	manual, _ := NewTask("t2", "p1", "Ad hoc", "", "u1", now)
	if !manual.Issue().IsZero() {
		t.Fatalf("a manual task has an issue: %+v", manual.Issue())
	}
}

// blocked_at (the blockers read model's "since") is set when the task becomes BLOCKED and cleared when it leaves.
func TestTaskBlockedAt(t *testing.T) {
	t.Parallel()
	t0 := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
	tk, _ := NewTask("t1", "p1", "Work", "", "u1", t0)
	if err := tk.Transition(TaskAnalyzing, Reason{}, t0); err != nil {
		t.Fatal(err)
	}
	t1 := t0.Add(time.Minute)
	if err := tk.Transition(TaskBlocked, Reason{Code: WaitRunner}, t1); err != nil {
		t.Fatal(err)
	}
	if !tk.BlockedAt.Equal(t1) {
		t.Fatalf("BlockedAt = %v, want %v", tk.BlockedAt, t1)
	}
	if err := tk.Resume(t1.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if !tk.BlockedAt.IsZero() {
		t.Fatalf("BlockedAt after resume = %v", tk.BlockedAt)
	}
	_ = tk.Transition(TaskBlocked, Reason{Code: WaitCI}, t1)
	if err := tk.Transition(TaskCancelled, Reason{Detail: "no longer needed"}, t1.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if !tk.BlockedAt.IsZero() {
		t.Fatal("a cancelled task keeps BlockedAt")
	}
}
