package domain_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
)

const trackerSHA = "0123456789abcdef0123456789abcdef01234567"

func parseActions(t *testing.T, raw string) []domain.TrackerAction {
	t.Helper()
	got, err := domain.ParseTrackerActions([]byte(raw), "KIN")
	if err != nil {
		t.Fatalf("ParseTrackerActions(%s): %v", raw, err)
	}
	return got
}

// KIN-477: well-formed close, stage and comment actions on the run's project are accepted and normalised.
func TestParseTrackerActionsAcceptsValid(t *testing.T) {
	t.Parallel()
	got := parseActions(t, `{"version":1,"actions":[
		{"kind":"close","issue":"kin-7","commit":"`+strings.ToUpper(trackerSHA)+`","text":"done in this run"},
		{"kind":"stage","issue":"KIN-8","stage":"Review","commit":"`+trackerSHA+`"},
		{"kind":"comment","issue":"KIN-9","text":"found a bug"}]}`)
	if len(got) != 3 {
		t.Fatalf("got %d actions", len(got))
	}
	for _, a := range got {
		if a.Rejected != "" {
			t.Fatalf("%+v rejected", a)
		}
	}
	if got[0].Issue != "KIN-7" || got[0].Commit != trackerSHA || got[0].Kind != domain.TrackerClose {
		t.Fatalf("close = %+v", got[0])
	}
	if got[1].Stage != "Review" || got[2].Text != "found a bug" || got[2].Index != 2 {
		t.Fatalf("stage/comment = %+v %+v", got[1], got[2])
	}
}

// KIN-477: every invalid action is rejected on its own with a stable reason; the others still count.
func TestParseTrackerActionsRejectsInvalid(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		`{"kind":"close","issue":"KIN-7","commit":"` + trackerSHA + `","project":"OTHER"}`:                 "unknown_field",
		`{"kind":"close","issue":"OTHER-7","commit":"` + trackerSHA + `"}`:                                 "other_project",
		`{"kind":"close","issue":"KINX-7","commit":"` + trackerSHA + `"}`:                                  "other_project",
		`{"kind":"close","issue":"KIN-7; drop","commit":"` + trackerSHA + `"}`:                             "issue_format",
		`{"kind":"close","issue":"KIN-7"}`:                                                                 "commit_required",
		`{"kind":"stage","issue":"KIN-7","stage":"Done","commit":"abc"}`:                                   "commit_format",
		`{"kind":"stage","issue":"KIN-7","commit":"` + trackerSHA + `"}`:                                   "stage_required",
		`{"kind":"stage","issue":"KIN-7","stage":"Done} Assignee {me","commit":"` + trackerSHA + `"}`:      "stage_format",
		`{"kind":"stage","issue":"KIN-7","stage":"Do\nne","commit":"` + trackerSHA + `"}`:                  "stage_format",
		`{"kind":"close","issue":"KIN-7","stage":"Done","commit":"` + trackerSHA + `"}`:                    "unexpected_stage",
		`{"kind":"comment","issue":"KIN-7","text":"  "}`:                                                   "text_required",
		`{"kind":"comment","issue":"KIN-7","text":"` + strings.Repeat("a", domain.MaxTrackerText+1) + `"}`: "text_too_long",
		`{"kind":"delete","issue":"KIN-7"}`:                                                                "kind",
		`{"kind":"close","issue":7}`:                                                                       "malformed",
		`"close KIN-7"`:                                                                                    "malformed",
	}
	for in, want := range cases {
		got := parseActions(t, `{"version":1,"actions":[`+in+`,{"kind":"comment","issue":"KIN-1","text":"ok"}]}`)
		if len(got) != 2 || got[0].Rejected != want || got[1].Rejected != "" {
			t.Errorf("%s: got %+v, want %s", in, got, want)
		}
	}
}

// KIN-477: the report itself must be well formed, bounded and of a known version.
func TestParseTrackerActionsRejectsReport(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		`{"version":2,"actions":[]}`:                 "version",
		`{"actions":[]}`:                             "version",
		`{"version":1,"actions":[],"scope":"admin"}`: "malformed",
		`[1,2]`: "malformed",
		`{"version":1,"actions":[]} {"version":1}`: "malformed",
		`{"version":1,"actions":"x"}`:              "malformed",
		`{"version":1,"actions":[` + strings.Repeat(" ", domain.MaxTrackerActionsBytes) + `]}`: "too_large",
	}
	for in, want := range cases {
		_, err := domain.ParseTrackerActions([]byte(in), "KIN")
		var ve *domain.ValidationError
		if !errors.As(err, &ve) || ve.Code != want {
			t.Errorf("%.60s: err = %v, want %s", in, err, want)
		}
	}
}

// KIN-477: at most MaxTrackerActions per report; the rest are rejected as too_many, and a repeated action as duplicate.
func TestParseTrackerActionsBounds(t *testing.T) {
	t.Parallel()
	var items []string
	for range domain.MaxTrackerActions + 2 {
		items = append(items, `{"kind":"comment","issue":"KIN-1","text":"same"}`)
	}
	got := parseActions(t, `{"version":1,"actions":[`+strings.Join(items, ",")+`]}`)
	if len(got) != domain.MaxTrackerActions+2 {
		t.Fatalf("got %d", len(got))
	}
	if got[0].Rejected != "" || got[1].Rejected != "duplicate" || got[domain.MaxTrackerActions].Rejected != "too_many" {
		t.Fatalf("got %+v", got)
	}
}

// KIN-477: the idempotency key depends on the task and the action, not on where it stands in the report.
func TestTrackerActionKey(t *testing.T) {
	t.Parallel()
	a := domain.TrackerAction{Kind: domain.TrackerComment, Issue: "KIN-1", Text: "x"}
	b := a
	b.Index = 5
	if a.Key("t1") != b.Key("t1") || a.Key("t1") == a.Key("t2") {
		t.Fatal("key must be per task and action")
	}
	c := a
	c.Text = "y"
	if a.Key("t1") == c.Key("t1") || !strings.HasPrefix(a.Key("t1"), "tracker/t1/") {
		t.Fatalf("key %q", a.Key("t1"))
	}
}

// KIN-477: only the project's mapped states, no reopening, forward only when the board's columns are known.
func TestTrackerTransition(t *testing.T) {
	t.Parallel()
	m := domain.StateMap{"RUNNING": "Develop", "VERIFYING": "Review", "COMPLETED": "Done"}
	cols := domain.BoardSchema{Field: "Stage", Columns: []domain.BoardColumn{
		{Name: "Backlog", States: []string{"Backlog"}}, {Name: "Develop", States: []string{"Develop"}},
		{Name: "Review", States: []string{"Review"}}, {Name: "Done", States: []string{"Done"}, Resolved: true}}}
	open := domain.BoardIssue{ID: "KIN-1", State: "Develop"}
	done := domain.BoardIssue{ID: "KIN-1", State: "Done", Resolved: true}
	cases := []struct {
		name   string
		a      domain.TrackerAction
		i      domain.BoardIssue
		m      domain.StateMap
		s      domain.BoardSchema
		target string
		code   string
	}{
		{"close", domain.TrackerAction{Kind: domain.TrackerClose}, open, m, cols, "Done", ""},
		{"close unmapped", domain.TrackerAction{Kind: domain.TrackerClose}, open, domain.StateMap{}, cols, "", "close_not_mapped"},
		{"close done", domain.TrackerAction{Kind: domain.TrackerClose}, done, m, cols, "", "unchanged"},
		{"stage forward", domain.TrackerAction{Kind: domain.TrackerStage, Stage: "review"}, open, m, cols, "Review", ""},
		{"stage unmapped", domain.TrackerAction{Kind: domain.TrackerStage, Stage: "Backlog"}, open, m, cols, "", "stage_not_allowed"},
		{"stage backward", domain.TrackerAction{Kind: domain.TrackerStage, Stage: "Develop"},
			domain.BoardIssue{State: "Review"}, m, cols, "", "backward_refused"},
		{"reopen", domain.TrackerAction{Kind: domain.TrackerStage, Stage: "Review"}, done, m, domain.BoardSchema{}, "", "reopen_refused"},
		{"same", domain.TrackerAction{Kind: domain.TrackerStage, Stage: "Develop"}, open, m, cols, "", "unchanged"},
		{"no columns", domain.TrackerAction{Kind: domain.TrackerStage, Stage: "Review"}, open, m, domain.BoardSchema{}, "Review", ""},
		{"comment", domain.TrackerAction{Kind: domain.TrackerComment}, done, nil, domain.BoardSchema{}, "", ""},
	}
	for _, c := range cases {
		target, code := domain.TrackerTransition(c.a, c.i, c.m, c.s)
		if target != c.target || code != c.code {
			t.Errorf("%s: got %q %q, want %q %q", c.name, target, code, c.target, c.code)
		}
	}
}

// KIN-477: the comment says it comes from the agent of the task and names the evidence.
func TestTrackerComment(t *testing.T) {
	t.Parallel()
	a := domain.TrackerAction{Kind: domain.TrackerClose, Issue: "KIN-1", Commit: trackerSHA, Text: "all tests pass"}
	got := domain.TrackerNote(a, "task-1", "dev", "Done")
	for _, want := range []string{"task-1", trackerSHA, "dev", "Done", "all tests pass"} {
		if !strings.Contains(got, want) {
			t.Errorf("comment %q lacks %q", got, want)
		}
	}
}
