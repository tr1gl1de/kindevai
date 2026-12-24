package youtrack_test

import (
	"errors"
	"net/http"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/youtrack"
	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/youtrack/youtracktest"
	"github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
)

// KIN-641: a state reaches YouTrack whatever its words and language, for every kind of field a board uses.
func TestSetState(t *testing.T) {
	t.Parallel()
	states := []youtracktest.State{{Name: "Open"}, {Name: "On the test server", Localized: "На тестовом окружении"}, {Name: "Done", Resolved: true}}
	for _, tc := range []struct {
		name, fieldType, field, state string
		refuse                        string
		want                          string // the issue's state afterwards
		command                       bool   // sent as a command
		unsent                        bool
		status                        int // of a refusal
	}{
		{name: "several words", field: "Stage", state: "On the test server", want: "On the test server"},
		{name: "translated name", field: "Stage", state: "на тестовом окружении", want: "On the test server"},
		{name: "enum field", fieldType: "SingleEnumIssueCustomField", field: "Stage", state: "Done", want: "Done"},
		{name: "field not known", state: "Done", want: "Done"},
		{name: "rule refuses", field: "Stage", state: "Done", refuse: "Set the Fix version first", want: "Open", status: 400},
		{name: "unknown value", field: "Stage", state: "Nowhere", want: "Open", unsent: true, status: 400},
		{name: "no such field", field: "Phase", state: "Done", want: "Open", unsent: true, status: 400},
		{name: "state machine", fieldType: "StateMachineIssueCustomField", field: "Stage", state: "On the test server", want: "On the test server", command: true},
		{name: "state machine refuses", fieldType: "StateMachineIssueCustomField", field: "Stage", state: "Done", refuse: "Not from here", want: "Open", command: true, status: 400},
		{name: "state machine, no second command", fieldType: "StateMachineIssueCustomField", field: "Stage", state: "Done Assignee me", want: "Open", unsent: true, status: 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			yt := youtracktest.New(t, "SHOP", states...)
			yt.Do(func(s *youtracktest.Server) {
				s.Field, s.FieldType = "Stage", tc.fieldType
				if tc.refuse != "" {
					s.Refuse = func(*youtracktest.Issue, string) string { return tc.refuse }
				}
			})
			yt.Add(youtracktest.Issue{ID: "SHOP-1", State: "Open", Updated: 1})
			tr := &http.Transport{}
			t.Cleanup(tr.CloseIdleConnections)
			c := &youtrack.Client{HTTP: &http.Client{Transport: tr}}
			token, _ := domain.NewYouTrackToken(yt.Token)
			err := c.SetState(t.Context(), yt.URL, token, "SHOP-1", tc.field, tc.state)
			var se *app.StatusError
			switch {
			case tc.status == 0 && err != nil:
				t.Fatal(err)
			case tc.status != 0 && (!errors.As(err, &se) || se.Status != tc.status || se.Detail == ""):
				t.Fatalf("err = %v", err)
			}
			if errors.Is(err, app.ErrStateUnsent) != tc.unsent {
				t.Fatalf("unsent = %v: %v", !tc.unsent, err)
			}
			if tc.refuse != "" && se.Detail != tc.refuse {
				t.Fatalf("detail = %q", se.Detail)
			}
			if got := yt.Issue("SHOP-1").State; got != tc.want {
				t.Fatalf("state = %q", got)
			}
			if tc.unsent && yt.Seen("POST ") != 0 {
				t.Fatal("something was sent to YouTrack")
			}
			if sent := yt.Seen("POST /api/commands ") > 0; sent != tc.command {
				t.Fatalf("command sent = %v", sent)
			}
		})
	}
}
