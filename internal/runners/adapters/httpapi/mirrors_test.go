package httpapi

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/platform/stepuptest"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runners/domain"
)

type keepRepos []string

func (k keepRepos) Repositories(context.Context, domain.Runner) ([]string, error) { return k, nil }

// KIN-168: the runner page lists the per-mirror usage (Owner only, names only) and the Storage page carries it.
func TestRunnerMirrorsAPI(t *testing.T) {
	t.Parallel()
	e := newEnv(t, 100)
	id := e.approvedRunner(t)
	if v := decode[RunnerMirrors](t, e.do(t, "owner", "GET", "/api/runners/"+id+"/mirrors", nil)); v.MeasuredAt != nil ||
		len(v.Mirrors) != 0 || v.Prune != nil || v.Mirrors == nil {
		t.Fatalf("never measured = %+v", v)
	}
	_ = e.tel.Heartbeat(t.Context(), id, "s1")
	vol, _ := domain.NewVolume("/", domain.RoleWorkspaces, "/srv/runner", 100<<30, 40<<30, 41<<30, *e.now.Load())
	if err := e.tel.Storage(t.Context(), id, "s1", []domain.Volume{vol}); err != nil {
		t.Fatal(err)
	}
	if err := e.tel.SpaceConsumers(t.Context(), id, "s1", []domain.SpaceConsumer{{Category: domain.ConsumerRepos, Bytes: 400}},
		domain.Mirror{Repository: "acme/api", Bytes: 100}, domain.Mirror{Repository: "acme/old", Bytes: 300, Partial: true}); err != nil {
		t.Fatal(err)
	}
	v := decode[RunnerMirrors](t, e.do(t, "owner", "GET", "/api/runners/"+id+"/mirrors", nil))
	if v.MeasuredAt == nil || len(v.Mirrors) != 2 || v.Mirrors[0] != (MirrorView{Repository: "acme/old", Bytes: 300, Partial: true}) {
		t.Fatalf("mirrors = %+v", v)
	}
	if w := e.do(t, "bob", "GET", "/api/runners/"+id+"/mirrors", nil); w.Code != http.StatusForbidden {
		t.Fatalf("member read = %d", w.Code)
	}
	sm := decode[StorageMachineDetail](t, e.do(t, "owner", "GET", "/api/storage/machines/"+id, nil))
	if sm.Consumers == nil || len(sm.Consumers.Mirrors) != 2 || sm.Consumers.Mirrors[1].Repository != "acme/api" {
		t.Fatalf("storage machine = %+v", sm.Consumers)
	}
}

func TestPruneMirrorsAPINeedsOwnerOnlineRunnerAndStepUp(t *testing.T) {
	t.Parallel()
	e := newEnv(t, 100)
	id := e.approvedRunner(t)
	prune := "/api/runners/" + id + "/mirrors/prune"
	if w := e.do(t, "bob", "POST", prune, nil); w.Code != http.StatusForbidden || strings.Contains(w.Body.String(), "step_up") {
		t.Fatalf("member = %d %s", w.Code, w.Body)
	}
	if w := e.do(t, "owner", "POST", prune, nil); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "runner_offline") {
		t.Fatalf("offline = %d %s", w.Code, w.Body)
	}
	e.online.Store(id, true)
	w := e.do(t, "owner", "POST", prune, nil)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), `"scope":"mirrors_prune:`+id+`"`) {
		t.Fatalf("without step-up = %d %s", w.Code, w.Body)
	}
	stepuptest.Covers(t, "POST /api/runners/{id}/mirrors/prune", "mirrors_prune:id")
	if len(e.cmds.kinds) != 0 {
		t.Fatal("a prune without step-up queued a command")
	}
	e.stepUps.Add(1)
	w = e.do(t, "owner", "POST", prune, nil)
	if w.Code != http.StatusAccepted {
		t.Fatalf("prune = %d %s", w.Code, w.Body)
	}
	p := decode[MirrorPruneView](t, w)
	if p.Status != "pending" || p.ID == "" {
		t.Fatalf("prune view %+v", p)
	}
	body, ok := e.cmds.bodies[0].(protocol.MirrorsPrune)
	if e.cmds.kinds[0] != protocol.CommandMirrorsPrune || !ok || len(body.Keep) != 1 || body.Keep[0] != "acme/api" {
		t.Fatalf("command %v %+v", e.cmds.kinds, e.cmds.bodies)
	}
	e.stepUps.Add(1)
	if w := e.do(t, "owner", "POST", prune, nil); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "prune_running") {
		t.Fatalf("second prune = %d %s", w.Code, w.Body)
	}
	if e.stepUps.Load() != 1 {
		t.Fatal("a refused prune used up the step-up grant")
	}
	if err := e.mirrors.Record(t.Context(), id, protocol.MirrorsPruneResult{PruneID: p.ID, FreedBytes: 300,
		Removed: []protocol.MirrorUsage{{Repository: "acme/old", Bytes: 300}}}); err != nil {
		t.Fatal(err)
	}
	v := decode[RunnerMirrors](t, e.do(t, "owner", "GET", "/api/runners/"+id+"/mirrors", nil))
	if v.Prune == nil || v.Prune.Status != "done" || v.Prune.FreedBytes != 300 || len(v.Prune.Removed) != 1 || v.Prune.CompletedAt == nil {
		t.Fatalf("after the result %+v", v.Prune)
	}
}
