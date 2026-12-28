package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/youtrack/youtracktest"
	chatops "github.com/tr1gl1de/kindevai/internal/operations/adapters/chat"
	"github.com/tr1gl1de/kindevai/internal/operations/adapters/panel"
	operations "github.com/tr1gl1de/kindevai/internal/operations/app"
	orchapp "github.com/tr1gl1de/kindevai/internal/orchestrator/app"
	orchdomain "github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	projectsdb "github.com/tr1gl1de/kindevai/internal/projects/adapters/sqlite"
	projectsapp "github.com/tr1gl1de/kindevai/internal/projects/app"
)

// KIN-651: every write of the catalogue names the orchestrator's action whose gate rule covers it.
func TestEveryWriteOfTheCatalogueHasAGateRule(t *testing.T) {
	t.Parallel()
	e := newAcceptanceEnv(t, 0)
	svc := &operations.Service{Extensions: append(panelExtensions(e.trk, e.integ), chatops.New(&orchapp.Runs{}, nil, time.Now).Extensions()...)}
	writes := 0
	for _, o := range svc.Operations(operations.Subject{CanAct: true}) {
		if !o.Action {
			if o.GateAs != "" {
				t.Errorf("%s reads, it needs no rule", o.Name)
			}
			continue
		}
		writes++
		if !slices.Contains(orchdomain.ActionTypes(), orchdomain.ActionType(o.GateAs)) {
			t.Errorf("%s: no gate rule %q", o.Name, o.GateAs)
		}
	}
	if writes < 10 {
		t.Fatalf("%d writes", writes)
	}
}

// KIN-651: on a YouTrack project the catalogue reads, writes through the outbox and starts as the board's card does.
func TestCatalogueWorksWithAYouTrackProject(t *testing.T) {
	t.Parallel()
	e := newAcceptanceEnv(t, 0)
	shopBoard(t, e, "members", youtracktest.Issue{ID: "SHOP-1", Summary: "Pay by card", State: "Open", Description: "With a form.",
		Updated: time.Now().UnixMilli()})
	svc := &operations.Service{Extensions: panelExtensions(e.trk, e.integ), Audit: &recordedCalls{},
		Panel: &panel.Panel{Workflow: e.cp.wf,
			ProjectsService: &projectsapp.Service{Repo: projectsdb.New(e.cp.inst.DB), Now: time.Now}}}
	me := operations.Subject{Principal: ownerP, CanAct: true, AllProjects: true,
		Origin: operations.Origin{Via: "MCP", Ref: "t1", Name: "laptop"}}
	run := func(name, args string) string {
		t.Helper()
		out, err := svc.Run(t.Context(), me, name, json.RawMessage(args))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		b, _ := json.Marshal(out)
		return string(b)
	}
	if out := run("tracker_task", `{"projectId":"p1","key":"SHOP-1"}`); !strings.Contains(out, "With a form.") {
		t.Fatal(out)
	}
	var started struct{ TaskID string }
	if out := run("start_task", `{"projectId":"p1","key":"SHOP-1"}`); json.Unmarshal([]byte(out), &started) != nil || started.TaskID == "" {
		t.Fatal(out)
	}
	if out := run("tracker_comment", `{"projectId":"p1","key":"SHOP-1","text":"Noted"}`); !strings.Contains(out, `"status":"applied"`) {
		t.Fatal(out)
	}
	if out := run("list_waiting", `{}`) + run("list_running", `{}`); !strings.Contains(out, started.TaskID) {
		t.Fatalf("the started task is nowhere: %s", out)
	}
}
