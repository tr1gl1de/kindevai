package httpapi

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
)

const (
	deadServer = "https://dead.example"
	goodServer = "https://good.example"
)

type byAddress struct{}

func (byAddress) Probe(_ context.Context, baseURL string, _ domain.Secret) domain.CheckResult {
	if baseURL == goodServer {
		return domain.CheckResult{OK: true, Detail: "robot"}
	}
	return domain.CheckResult{Code: "unauthorized"}
}

// KIN-589: the server in use is dead, its circuit open and its queue due. The test of new settings runs all the same; once
// accepted, what waited goes to the new server, and refused ones say nothing about the old one.
func TestNewYouTrackSettingsAreTestedWhileTheOldServerIsDead(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := t.Context()
	var mu sync.Mutex
	now := time.Now()
	clock := func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	pass := func(d time.Duration) { mu.Lock(); defer mu.Unlock(); now = now.Add(d) }
	ob := messaging.NewOutbox(e.db, messaging.Config{Now: clock, BreakerThreshold: 3})
	e.svc.Outbox, e.svc.Health, e.svc.Probe, e.svc.Now = ob, ob.Health(), byAddress{}, clock
	var delivered []string
	ob.Handle(app.TopicYouTrackCandidateCheck, e.svc.HandleYouTrackCandidateCheck)
	ob.Handle(app.TopicYouTrackProjects, func(context.Context, messaging.Delivery) error { return nil })
	ob.Handle(app.TopicYouTrackWrite, func(ctx context.Context, d messaging.Delivery) error {
		s, err := e.svc.YouTrackSettings(ctx)
		if err != nil {
			return err
		}
		if s.BaseURL == deadServer {
			return errors.New("connection refused")
		}
		mu.Lock()
		defer mu.Unlock()
		delivered = append(delivered, d.Key)
		return nil
	})
	poll := func(n int) {
		t.Helper()
		for range n {
			if _, err := ob.Poll(ctx); err != nil {
				t.Fatal(err)
			}
		}
	}
	owner := principals["owner"]
	if _, err := e.svc.ConfigureYouTrack(ctx, owner, deadServer, "perm-old.token"); err != nil {
		t.Fatal(err)
	}
	for i := range 4 {
		if err := ob.Enqueue(ctx, messaging.Message{Adapter: app.AdapterYouTrack, Topic: app.TopicYouTrackWrite, Key: "w" + strconv.Itoa(i), Payload: []byte(`{}`)}); err != nil {
			t.Fatal(err)
		}
	}
	poll(3)
	pass(20 * time.Second) // the retries are due, the circuit is still open
	state := func() messaging.State { return ob.Health().Status(app.AdapterYouTrack).State }
	if state() != messaging.StateCircuitOpen {
		t.Fatalf("health %s", state())
	}

	if _, err := e.svc.ConfigureYouTrack(ctx, owner, "https://wrong.example", "perm-wrong.token"); err != nil {
		t.Fatal(err)
	}
	poll(1)
	v, err := e.svc.YouTrack(ctx, owner)
	if err != nil || v.Connection.BaseURL != deadServer || v.Candidate == nil || v.Candidate.Check.Code != "unauthorized" {
		t.Fatalf("refused: %+v %v", v, err)
	}
	if state() != messaging.StateCircuitOpen {
		t.Fatal("a refused candidate closed the circuit of the server in use")
	}

	if _, err := e.svc.ConfigureYouTrack(ctx, owner, goodServer, "perm-good.token"); err != nil {
		t.Fatal(err)
	}
	poll(1)
	if v, err = e.svc.YouTrack(ctx, owner); err != nil || v.Connection.BaseURL != goodServer || v.Candidate != nil {
		t.Fatalf("accepted: %+v %v", v, err)
	}
	if state() != messaging.StateOK {
		t.Fatalf("the new server starts as %s", state())
	}
	poll(5)
	if len(delivered) != 4 {
		t.Fatalf("delivered to the new server: %v", delivered)
	}
}
