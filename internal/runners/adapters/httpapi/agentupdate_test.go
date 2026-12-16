package httpapi

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/stepuptest"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runners/domain"
)

// reports stores a capability report for the runner (agent version, advertised kinds, last update outcome).
func (e *env) reports(t *testing.T, id, session, version string, kinds []string, upd *domain.AgentUpdateResult) {
	t.Helper()
	c, _ := domain.NewCapabilities("linux", "amd64", false, false, nil, *e.now.Load())
	c, err := c.WithAgent(version, kinds)
	if err != nil {
		t.Fatal(err)
	}
	c.Update = upd
	if err := e.tel.Capabilities(t.Context(), id, session, c); err != nil {
		t.Fatal(err)
	}
}

// KIN-232 AC: "Update agent" is Owner-only, needs a step-up, queues agent.update with the Control Plane's version
// only and is refused for agents that cannot take it.
func TestAgentUpdateAPI(t *testing.T) {
	t.Parallel()
	e := newEnv(t, 100)
	id := e.approvedRunner(t)
	path := "/api/runners/" + id + "/agent-update"
	if w := e.do(t, "bob", "POST", path, nil); w.Code != http.StatusForbidden || strings.Contains(w.Body.String(), "step_up") {
		t.Fatalf("member = %d %s", w.Code, w.Body)
	}
	if w := e.do(t, "owner", "POST", path, nil); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"agent_current"`) {
		t.Fatalf("never connected = %d %s", w.Code, w.Body)
	}
	e.reports(t, id, "s1", "1.4.0", []string{protocol.CommandAssign}, nil)
	if w := e.do(t, "owner", "POST", path, nil); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"agent_update_required"`) {
		t.Fatalf("without --self-update = %d %s", w.Code, w.Body)
	}
	e.reports(t, id, "s2", "1.4.0", []string{protocol.CommandAssign, protocol.CommandAgentUpdate}, nil)
	w := e.do(t, "owner", "POST", path, nil)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), `"scope":"agent_update:`+id+`"`) {
		t.Fatalf("without step-up = %d %s", w.Code, w.Body)
	}
	stepuptest.Covers(t, "POST /api/runners/{id}/agent-update", "agent_update:id")
	if len(e.cmds.kinds) != 0 {
		t.Fatal("queued without a step-up")
	}
	e.stepUps.Add(1)
	w = e.do(t, "owner", "POST", path, nil)
	if w.Code != http.StatusAccepted {
		t.Fatalf("update = %d %s", w.Code, w.Body)
	}
	v := decode[AgentUpdateView](t, w)
	if v.RunnerID != id || v.From != "1.4.0" || v.To != "1.5.0" || v.RequestID == "" {
		t.Fatalf("view %+v", v)
	}
	if body, ok := e.cmds.bodies[0].(protocol.AgentUpdate); e.cmds.kinds[0] != protocol.CommandAgentUpdate || !ok ||
		body != (protocol.AgentUpdate{RequestID: v.RequestID, Version: "1.5.0"}) {
		t.Fatalf("command %v %+v", e.cmds.kinds, e.cmds.bodies)
	}
	// The outcome arrives with the next capability report and shows on the runner.
	e.reports(t, id, "s3", "1.5.0", []string{protocol.CommandAgentUpdate}, &domain.AgentUpdateResult{RequestID: v.RequestID,
		Version: "1.5.0", From: "1.4.0", Status: protocol.UpdateUpdated, At: *e.now.Load()})
	rv := decode[RunnerView](t, e.do(t, "owner", "GET", "/api/runners/"+id, nil))
	if rv.AgentStatus != "current" || rv.Capabilities.Update == nil || rv.Capabilities.Update.Status != "updated" {
		t.Fatalf("runner after the update %+v %+v", rv.AgentStatus, rv.Capabilities.Update)
	}
	if w := e.do(t, "owner", "POST", path, nil); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"agent_current"`) {
		t.Fatalf("current = %d %s", w.Code, w.Body)
	}
}

func TestAgentUpdateAPIDevControlPlane(t *testing.T) {
	t.Parallel()
	e := newEnv(t, 100)
	e.updates.Version = "dev"
	id := e.approvedRunner(t)
	if w := e.do(t, "owner", "POST", "/api/runners/"+id+"/agent-update", nil); w.Code != http.StatusConflict ||
		!strings.Contains(w.Body.String(), `"no_release_version"`) {
		t.Fatalf("dev = %d %s", w.Code, w.Body)
	}
}

// KIN-232 AC: the bulk action updates the outdated runners it can and reports the others.
func TestAgentUpdateBulkAPI(t *testing.T) {
	t.Parallel()
	e := newEnv(t, 100)
	a, b := e.approvedRunner(t), e.approvedRunner(t)
	e.reports(t, a, "s1", "1.4.0", []string{protocol.CommandAgentUpdate}, nil)
	e.reports(t, b, "s1", "1.4.0", nil, nil) // legacy: no agent.update
	path := "/api/runners/agent-update"
	if w := e.do(t, "owner", "POST", path, AgentUpdateBulkRequest{}); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("empty = %d %s", w.Code, w.Body)
	}
	if w := e.do(t, "bob", "POST", path, AgentUpdateBulkRequest{RunnerIDs: []string{a}}); w.Code != http.StatusForbidden {
		t.Fatalf("member = %d", w.Code)
	}
	w := e.do(t, "owner", "POST", path, AgentUpdateBulkRequest{RunnerIDs: []string{a, b}})
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), `"scope":"agent_update:all"`) {
		t.Fatalf("without step-up = %d %s", w.Code, w.Body)
	}
	stepuptest.Covers(t, "POST /api/runners/agent-update", "agent_update:all")
	e.stepUps.Add(1)
	w = e.do(t, "owner", "POST", path, AgentUpdateBulkRequest{RunnerIDs: []string{a, b}})
	if w.Code != http.StatusAccepted {
		t.Fatalf("bulk = %d %s", w.Code, w.Body)
	}
	res := decode[AgentUpdateBulkResult](t, w)
	if len(res.Results) != 2 || res.Results[0].Status != "requested" || res.Results[0].To != "1.5.0" ||
		res.Results[1].Status != "refused" || res.Results[1].Error != "agent_update_required" {
		t.Fatalf("results %+v", res.Results)
	}
	if len(e.cmds.kinds) != 1 {
		t.Fatalf("commands %v", e.cmds.kinds)
	}
}

// KIN-257 AC: while an update runs (requested, no outcome yet), a second request is refused with 409
// agent_update_running before the step-up, the bulk action reports it per runner, and the runner shows it pending.
func TestAgentUpdateAPIRefusesWhileOneRuns(t *testing.T) {
	t.Parallel()
	e := newEnv(t, 100)
	id := e.approvedRunner(t)
	path := "/api/runners/" + id + "/agent-update"
	e.reports(t, id, "s1", "1.4.0", []string{protocol.CommandAgentUpdate}, nil)
	e.stepUps.Add(1)
	w := e.do(t, "owner", "POST", path, nil)
	if w.Code != http.StatusAccepted {
		t.Fatalf("update = %d %s", w.Code, w.Body)
	}
	v := decode[AgentUpdateView](t, w)
	rv := decode[RunnerView](t, e.do(t, "owner", "GET", "/api/runners/"+id, nil))
	if rv.AgentUpdatePending == nil || rv.AgentUpdatePending.RequestID != v.RequestID || rv.AgentUpdatePending.To != "1.5.0" {
		t.Fatalf("pending %+v", rv.AgentUpdatePending)
	}
	list := decode[[]RunnerView](t, e.do(t, "owner", "GET", "/api/runners", nil))
	if len(list) != 1 || list[0].AgentUpdatePending == nil {
		t.Fatalf("list %+v", list)
	}
	if w := e.do(t, "owner", "POST", path, nil); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"agent_update_running"`) {
		t.Fatalf("second = %d %s", w.Code, w.Body)
	}
	e.stepUps.Add(1)
	w = e.do(t, "owner", "POST", "/api/runners/agent-update", AgentUpdateBulkRequest{RunnerIDs: []string{id}})
	if res := decode[AgentUpdateBulkResult](t, w); w.Code != http.StatusAccepted || len(res.Results) != 1 ||
		res.Results[0].Error != "agent_update_running" {
		t.Fatalf("bulk = %d %s", w.Code, w.Body)
	}
	if len(e.cmds.kinds) != 1 {
		t.Fatalf("commands %v", e.cmds.kinds)
	}
	// A failure before the swap arrives without a restart (same session): the runner is free again.
	later := e.now.Load().Add(time.Minute)
	e.now.Store(&later)
	e.reports(t, id, "s1", "1.4.0", []string{protocol.CommandAgentUpdate}, &domain.AgentUpdateResult{RequestID: v.RequestID,
		Version: "1.5.0", From: "1.4.0", Status: protocol.UpdateFailed, Error: "HTTP 404", At: *e.now.Load()})
	if rv := decode[RunnerView](t, e.do(t, "owner", "GET", "/api/runners/"+id, nil)); rv.AgentUpdatePending != nil {
		t.Fatalf("still pending %+v", rv.AgentUpdatePending)
	}
	e.stepUps.Add(1)
	if w := e.do(t, "owner", "POST", path, nil); w.Code != http.StatusAccepted {
		t.Fatalf("after the outcome = %d %s", w.Code, w.Body)
	}
}
