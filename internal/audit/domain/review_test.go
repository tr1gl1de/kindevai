package domain

import (
	"errors"
	"testing"
	"time"
)

func TestNewReviewWindow(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	cases := []struct {
		name  string
		since time.Time
		want  time.Time
		bad   bool
	}{
		{"default seven days", time.Time{}, now.Add(-7 * 24 * time.Hour), false},
		{"chosen time", now.Add(-time.Hour), now.Add(-time.Hour), false},
		{"exactly now", now, now, false},
		{"future", now.Add(time.Minute), time.Time{}, true},
		{"long ago", now.AddDate(-1, 0, 0), now.AddDate(-1, 0, 0), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got, err := NewReviewWindow(c.since, now)
			if c.bad != errors.Is(err, ErrInvalidReview) || !got.Equal(c.want) {
				t.Fatalf("NewReviewWindow = %v, %v", got, err)
			}
		})
	}
}

func TestNewReviewRef(t *testing.T) {
	t.Parallel()
	for _, typ := range ReviewTypes {
		if r, err := NewReviewRef(string(typ), "x1"); err != nil || r.Type != typ || r.ID != "x1" {
			t.Errorf("%s: %v %v", typ, r, err)
		}
	}
	for _, bad := range [][2]string{{"session", "x"}, {"account", ""}, {"", "x"}} {
		if _, err := NewReviewRef(bad[0], bad[1]); !errors.Is(err, ErrInvalidReview) {
			t.Errorf("%v accepted", bad)
		}
	}
}

func TestReviewItemsFromCreationEvents(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	owner := Actor{Type: ActorUser, ID: "u-owner", Label: "owner"}
	ev := func(id int64, actor Actor, kind, project, subject string, d map[string]string) Event {
		return Event{ID: id, At: at.Add(time.Duration(id) * time.Minute), Actor: actor, Kind: Kind(kind), ProjectID: project,
			Subject: subject, Details: d}
	}
	// Newest first, as the audit log returns them.
	events := []Event{
		ev(9, owner, "artifact.share_created", "p1", "task:t1", map[string]string{"share": "sh1", "name": "plan.md",
			"createdBy": "owner"}),
		ev(8, owner, "user.disabled", "", "user:u2", nil), // not a creation: ignored
		ev(7, Actor{Type: ActorRunner, ID: "r1", Label: "evil-box"}, "runner.enrolled", "", "runner:r1",
			map[string]string{"enrollmentId": "tok1", "hostname": "evil-box"}),
		ev(6, owner, "runner.token_created", "", "runner_enrollment:tok1", nil),
		ev(5, Actor{Type: ActorUser, ID: "u3", Label: "eve"}, "invitation.accepted", "p1", "invitation:i1",
			map[string]string{"userId": "u3", "login": "eve", "role": "member"}),
		ev(4, owner, "invitation.created", "p1", "invitation:i1", map[string]string{"role": "member"}),
		ev(3, owner, "user.created", "", "user:u2", map[string]string{"login": "mallory"}),
		ev(2, owner, "user.created", "", "user:u2", map[string]string{"login": "mallory"}), // duplicate: listed once
		ev(1, owner, "user.created", "", "bogus", nil),                                     // no id: skipped
	}
	items := ReviewItems(events)
	want := []struct {
		ref     ReviewRef
		label   string
		creator string
	}{
		{ReviewRef{ReviewAccount, "u2"}, "mallory", "owner"},
		{ReviewRef{ReviewInvitation, "i1"}, "member", "owner"},
		{ReviewRef{ReviewAccount, "u3"}, "eve", "eve"},
		{ReviewRef{ReviewEnrollmentToken, "tok1"}, "", "owner"},
		{ReviewRef{ReviewRunner, "r1"}, "evil-box", "owner"}, // the token's creator, not the runner
		{ReviewRef{ReviewShareLink, "sh1"}, "plan.md", "owner"},
	}
	if len(items) != len(want) {
		t.Fatalf("items = %+v", items)
	}
	for i, w := range want {
		it := items[i]
		if it.ReviewRef != w.ref || it.Label != w.label || it.Creator.Label != w.creator {
			t.Errorf("item %d = %+v, want %+v", i, it, w)
		}
	}
	if items[2].Details["invitation"] != "i1" || items[5].Details["task"] != "t1" || items[5].ProjectID != "p1" {
		t.Errorf("details = %+v / %+v", items[2], items[5])
	}
}
