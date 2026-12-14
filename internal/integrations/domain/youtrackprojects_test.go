package domain

import (
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestYouTrackProjectsKeepsWhatCanBeLinked(t *testing.T) {
	t.Parallel()
	got := YouTrackProjects([]YouTrackProject{
		{ID: "0-1", ShortName: "shop", Name: "  Web\nshop\u202e ", Archived: true},
		{ID: "0-2", ShortName: "SHOP", Name: "the same name again"},
		{ID: "0-3", ShortName: "not a name", Name: "x"},
		{ID: "", ShortName: "NOID", Name: "x"},
		{ID: "0-4", ShortName: "LONG", Name: strings.Repeat("я", MaxYouTrackProjectName)},
		{ID: "0-5", ShortName: "BARE"},
		{ID: "0-5", ShortName: "SAMEID"},
	})
	if len(got) != 3 || got[0] != (YouTrackProject{ID: "0-1", ShortName: "SHOP", Name: "Web shop", Archived: true}) {
		t.Fatalf("projects = %+v", got)
	}
	if n := len(got[1].Name); n > MaxYouTrackProjectName || !strings.HasPrefix(got[1].Name, "яя") {
		t.Fatalf("long name has %d bytes", n)
	}
	if got[2].Name != "BARE" {
		t.Fatalf("a project without a name is shown by its short name, got %q", got[2].Name)
	}
	many := make([]YouTrackProject, MaxYouTrackProjects+5)
	for i := range many {
		many[i] = YouTrackProject{ID: strconv.Itoa(i), ShortName: "P" + strconv.Itoa(i)}
	}
	if n := len(YouTrackProjects(many)); n != MaxYouTrackProjects {
		t.Fatalf("%d projects kept", n)
	}
}

// What the list says about a name: only a complete, finished reading can call it unknown.
func TestProjectListVerdict(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	read := now.Add(-time.Hour)
	ago := func(d time.Duration) *time.Time { at := now.Add(-d); return &at }
	for name, tc := range map[string]struct {
		list  YouTrackProjectList
		found bool
		want  LinkVerdict
	}{
		"found":                      {YouTrackProjectList{Check: Check{Status: CheckOK}, ReadAt: &read}, true, LinkFound},
		"found, then YouTrack fails": {YouTrackProjectList{Check: Check{Status: CheckFailed}, ReadAt: &read}, true, LinkFound},
		"not in a complete list":     {YouTrackProjectList{Check: Check{Status: CheckOK}, ReadAt: &read}, false, LinkMissing},
		"not in a cut list":          {YouTrackProjectList{Check: Check{Status: CheckOK}, ReadAt: &read, Truncated: true}, false, LinkUnverified},
		"never read":                 {YouTrackProjectList{}, false, LinkUnverified},
		"last reading failed":        {YouTrackProjectList{Check: Check{Status: CheckFailed}, ReadAt: &read}, false, LinkUnverified},
		"being read":                 {YouTrackProjectList{Check: Check{Status: CheckPending, RequestedAt: ago(time.Second)}, ReadAt: &read}, false, LinkPending},
		"the reading got lost":       {YouTrackProjectList{Check: Check{Status: CheckPending, RequestedAt: ago(time.Hour)}}, false, LinkUnverified},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got := tc.list.Verdict(tc.found, now); got != tc.want {
				t.Fatalf("verdict = %q, want %q", got, tc.want)
			}
		})
	}
}
