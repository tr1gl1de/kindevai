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

// KIN-649: an agent's writes go to the same tracker.

func TestAgentWritesToAYouTrackProjectThroughTheOutbox(t *testing.T) {
	t.Parallel()
	e := newAcceptanceEnv(t, 0)
	yt := shopBoard(t, e, "members", youtracktest.Issue{ID: "SHOP-1", Summary: "Pay by card", State: "Open", Updated: time.Now().UnixMilli()})
	e.start()
	w := e.trk.TaskReads.Writes
	created, err := w.Create(t.Context(), ownerP, "p1", "Add refunds", "Full and partial.", "")
	if err != nil || created.Status != integrations.AgentApplied || created.Key != "SHOP-2" {
		t.Fatalf("%+v %v", created, err)
	}
	commented, err := w.Comment(t.Context(), ownerP, "p1", "SHOP-1", "Checked.", "")
	if err != nil || commented.Status != integrations.AgentApplied || len(yt.Issue("SHOP-1").Comments) != 1 {
		t.Fatalf("%+v %v", commented, err)
	}
	moved, err := w.SetStage(t.Context(), ownerP, "p1", "SHOP-1", "In Progress")
	if err != nil || moved.Status != integrations.AgentApplied || yt.Issue("SHOP-1").State != "In Progress" {
		t.Fatalf("%+v %v", moved, err)
	}
}

func TestAgentWritesToTheBuiltInBoard(t *testing.T) {
	t.Parallel()
	e := newAcceptanceEnv(t, 0)
	w := e.trk.TaskReads.Writes
	created, err := w.Create(t.Context(), ownerP, "p1", "Fix the cart", "Totals are wrong.", "")
	if err != nil || created.Status != integrations.AgentApplied || created.Key == "" {
		t.Fatalf("%+v %v", created, err)
	}
	for range 2 { // the same requests again add nothing
		again, err := w.Create(t.Context(), ownerP, "p1", "Fix the cart", "Totals are wrong.", "")
		if err != nil || !again.Repeated || again.Key != created.Key {
			t.Fatalf("%+v %v", again, err)
		}
		if c, err := w.Comment(t.Context(), ownerP, "p1", strings.ToLower(created.Key), "Looking.", ""); err != nil || c.Status != integrations.AgentApplied {
			t.Fatalf("%+v %v", c, err)
		}
	}
	list, err := e.trk.TaskReads.List(t.Context(), ownerP, "p1", integrationsapp.TaskQuery{})
	if err != nil || list.Total != 1 {
		t.Fatalf("%+v %v", list, err)
	}
	v, err := e.trk.TaskReads.Task(t.Context(), ownerP, "p1", created.Key)
	if err != nil || len(v.Comments) != 1 {
		t.Fatalf("%+v %v", v, err)
	}
	other := list.Stages[1]
	if moved, err := w.SetStage(t.Context(), ownerP, "p1", created.Key, strings.ToUpper(other)); err != nil || moved.Stage != other || moved.Repeated {
		t.Fatalf("%+v %v", moved, err)
	}
	var invalid *integrations.ValidationError
	if _, err := w.SetStage(t.Context(), ownerP, "p1", created.Key, list.Stages[len(list.Stages)-1]); !errors.As(err, &invalid) || invalid.Code != "closes_task" {
		t.Fatalf("closing: %v (%v)", err, list.Stages)
	}
	if _, err := w.Comment(t.Context(), ownerP, "p1", "OTHER-1", "x", ""); !errors.Is(err, integrations.ErrOtherProject) {
		t.Fatal(err)
	}
	if _, err := w.Create(t.Context(), auth.Principal{UserID: "eve"}, "p1", "x", "", ""); !errors.Is(err, integrations.ErrNotFound) {
		t.Fatal(err)
	}
}
