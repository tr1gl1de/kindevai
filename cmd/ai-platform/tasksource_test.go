package main

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/youtrack/youtracktest"
	integrationsapp "github.com/tr1gl1de/kindevai/internal/integrations/app"
	integrations "github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	tracker "github.com/tr1gl1de/kindevai/internal/tracker/adapters/httpapi"
)

// KIN-647: an agent's reads go to the tracker the project uses.

func TestAgentReadsAYouTrackTaskThroughTheOutbox(t *testing.T) {
	t.Parallel()
	e := newAcceptanceEnv(t, 0)
	shopBoard(t, e, "members", youtracktest.Issue{ID: "SHOP-1", Summary: "Pay by card", State: "Open", Description: "With a form.",
		Updated: time.Now().UnixMilli(), Comments: []youtracktest.Comment{{Text: "Soon"}}})
	v, err := e.trk.TaskReads.Task(t.Context(), ownerP, "p1", "SHOP-1")
	if err != nil || v.Reading || v.Description != "With a form." || len(v.Comments) != 1 {
		t.Fatalf("%+v %v", v, err)
	}
	if _, err := e.trk.TaskReads.Article(t.Context(), ownerP, "p1", "OTHER-A-1"); !errors.Is(err, integrations.ErrOtherProject) {
		t.Fatal(err)
	}
}

func TestAgentReadsTheBuiltInBoard(t *testing.T) {
	t.Parallel()
	e := newAcceptanceEnv(t, 0)
	var card tracker.IssueView
	e.call(t, ownerP, http.MethodPost, "/api/projects/p1/issues", map[string]any{"title": "Fix the cart",
		"description": "token: ghp_" + strings.Repeat("a1B2", 9)}, http.StatusCreated, &card)
	e.call(t, ownerP, http.MethodPost, "/api/issues/"+card.Key+"/comments", map[string]any{"body": "Look at totals"}, http.StatusCreated, nil)
	r := e.trk.TaskReads

	v, err := r.Task(t.Context(), ownerP, "p1", strings.ToLower(card.Key))
	if err != nil || v.Title != "Fix the cart" || v.Stage == "" || len(v.Comments) != 1 || v.Comments[0].Text != "Look at totals" ||
		strings.Contains(v.Description, "ghp_") {
		t.Fatalf("%+v %v", v, err)
	}
	list, err := r.List(t.Context(), ownerP, "p1", integrationsapp.TaskQuery{Query: "cart", Stage: strings.ToUpper(v.Stage)})
	if err != nil || list.Total != 1 || list.Tasks[0].Key != card.Key || len(list.Stages) == 0 {
		t.Fatalf("%+v %v", list, err)
	}
	if list, err = r.List(t.Context(), ownerP, "p1", integrationsapp.TaskQuery{Stage: "no such stage"}); err != nil || list.Total != 0 {
		t.Fatalf("%+v %v", list, err)
	}
	for name, c := range map[string]struct {
		who  auth.Principal
		key  string
		want error
	}{
		"another project's key": {ownerP, "OTHER-1", integrations.ErrOtherProject},
		"unknown":               {ownerP, strings.Split(card.Key, "-")[0] + "-999", integrations.ErrIssueNotFound},
		"outsider":              {auth.Principal{UserID: "eve"}, card.Key, integrations.ErrNotFound},
	} {
		if _, err := r.Task(t.Context(), c.who, "p1", c.key); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	if _, err := r.Article(t.Context(), ownerP, "p1", "SHOP-A-1"); !errors.Is(err, integrations.ErrLocalTracker) {
		t.Fatal(err)
	}
}
