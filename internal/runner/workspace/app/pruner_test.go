package app

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
)

type pruneSender struct {
	out chan protocol.MirrorsPruneResult
}

func (s pruneSender) Send(_ context.Context, typ string, payload any) error {
	if typ != protocol.TypeMirrorsPruneResult {
		return errors.New("unexpected type " + typ)
	}
	s.out <- payload.(protocol.MirrorsPruneResult)
	return nil
}

func pruneCommand(t *testing.T, body any) protocol.Command {
	t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return protocol.Command{ID: "c1", Kind: protocol.CommandMirrorsPrune, Body: b}
}

func serve(t *testing.T, p *Pruner) chan protocol.MirrorsPruneResult {
	t.Helper()
	s := pruneSender{out: make(chan protocol.MirrorsPruneResult, 4)}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- p.Serve(ctx, s) }()
	t.Cleanup(func() { cancel(); <-done })
	return s.out
}

func next(t *testing.T, out chan protocol.MirrorsPruneResult) protocol.MirrorsPruneResult {
	t.Helper()
	select {
	case r := <-out:
		return r
	case <-time.After(5 * time.Second):
		t.Fatal("no prune result")
		return protocol.MirrorsPruneResult{}
	}
}

// KIN-168: mirrors.prune runs on the runner's own decision and reports what it freed, names only.
func TestPrunerReportsWhatItDeleted(t *testing.T) {
	t.Parallel()
	m, _, st := pruneManager(map[string]int64{"acme/api": 10, "acme/old": 300})
	st.mirrors["seeded/repo"] = 5
	p := &Pruner{Manager: m, Seeds: []string{"/r/seeded/repo.git"}}
	out := serve(t, p)
	if err := p.Command(t.Context(), pruneCommand(t, protocol.MirrorsPrune{PruneID: "p1", Keep: []string{"acme/api"}})); err != nil {
		t.Fatal(err)
	}
	r := next(t, out)
	if r.PruneID != "p1" || r.Code != "" || r.FreedBytes != 300 || r.Skipped != 1 ||
		!slices.Equal(r.Removed, []protocol.MirrorUsage{{Repository: "acme/old", Bytes: 300}}) {
		t.Fatalf("result %+v", r)
	}
}

func TestPrunerRefusesAnOversizedKeepSetAndOtherKinds(t *testing.T) {
	t.Parallel()
	m, _, st := pruneManager(map[string]int64{"acme/old": 1})
	p := &Pruner{Manager: m}
	out := serve(t, p)
	keep := make([]string, protocol.MaxPruneKeep+1)
	for i := range keep {
		keep[i] = "o/r"
	}
	if err := p.Command(t.Context(), pruneCommand(t, protocol.MirrorsPrune{PruneID: "p2", Keep: keep})); err != nil {
		t.Fatal(err)
	}
	if r := next(t, out); r.PruneID != "p2" || r.Code != protocol.PruneFailed || len(st.removed) != 0 {
		t.Fatalf("result %+v, removed %v", r, st.removed)
	}
	if err := p.Command(t.Context(), protocol.Command{Kind: protocol.CommandAssign}); !errors.Is(err, ErrNotPruneCommand) {
		t.Fatalf("other kind: %v", err)
	}
	if err := p.Command(t.Context(), protocol.Command{Kind: protocol.CommandMirrorsPrune, Body: []byte("{")}); err != nil {
		t.Fatalf("malformed body must be acknowledged: %v", err)
	}
}
