package app_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
)

type lister struct {
	calls int
	ps    []domain.YouTrackProject
	more  bool
	err   error
	// during runs while the listing is "on the wire".
	during func()
}

func (l *lister) Projects(_ context.Context, _ string, _ domain.Secret, limit int) ([]domain.YouTrackProject, bool, error) {
	l.calls++
	if l.during != nil {
		l.during()
	}
	if limit != domain.MaxYouTrackProjects {
		return nil, false, fmt.Errorf("unbounded listing: %d", limit)
	}
	return l.ps, l.more, l.err
}

// deliver runs the last queued project listing.
func (e *env) deliver(t *testing.T) {
	t.Helper()
	m := e.out.msgs[len(e.out.msgs)-1]
	if m.Adapter != app.AdapterYouTrack || m.Topic != app.TopicYouTrackProjects {
		t.Fatalf("last message %+v", m)
	}
	noLeak(t, "payload", string(m.Payload))
	if err := e.svc.HandleYouTrackProjects(t.Context(), messaging.Delivery{Payload: m.Payload, Key: m.Key, Attempt: 1}); err != nil {
		t.Fatal(err)
	}
}

func listingEnv(t *testing.T) (*env, *lister) {
	t.Helper()
	e := newEnv(t)
	l := &lister{ps: []domain.YouTrackProject{{ID: "0-1", ShortName: "SHOP", Name: "Web shop"}, {ID: "0-2", ShortName: "OPS", Name: "Operations"}}}
	e.svc.YouTrackLister = l
	if _, err := e.svc.ConfigureYouTrack(t.Context(), owner, "https://acme.youtrack.cloud", token); err != nil {
		t.Fatal(err)
	}
	return e, l
}

func TestYouTrackProjectsAreReadThroughTheOutboxAndSearched(t *testing.T) {
	t.Parallel()
	e, l := listingEnv(t)
	ctx := t.Context()
	if _, err := e.svc.RefreshYouTrackProjects(ctx, bob); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("non-owner refresh: %v", err)
	}
	if _, err := e.svc.YouTrackProjects(ctx, bob, ""); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("non-owner: %v", err)
	}
	v, err := e.svc.RefreshYouTrackProjects(ctx, owner)
	if err != nil || v.List.Check.Status != domain.CheckPending || l.calls != 0 {
		t.Fatalf("refresh: %+v %v, %d direct calls", v, err, l.calls)
	}
	if _, err := e.svc.RefreshYouTrackProjects(ctx, owner); err != nil || len(e.out.msgs) != 1 {
		t.Fatalf("a running reading was queued again: %v %d", err, len(e.out.msgs))
	}
	e.deliver(t)
	e.deliver(t) // a redelivery reads nothing
	if l.calls != 1 {
		t.Fatalf("%d listings", l.calls)
	}
	if _, err := e.svc.BindYouTrackProject(ctx, owner, "p2", "OPS", ""); err != nil {
		t.Fatal(err)
	}
	v, err = e.svc.YouTrackProjects(ctx, owner, "")
	if err != nil || v.Total != 2 || v.List.ReadAt == nil || v.Choices[0].LinkedTo != nil {
		t.Fatalf("list: %+v %v", v, err)
	}
	for _, q := range []string{"operat", " ops "} {
		v, _ = e.svc.YouTrackProjects(ctx, owner, q)
		if v.Total != 1 || v.Choices[0].ShortName != "OPS" || v.Choices[0].LinkedTo == nil || v.Choices[0].LinkedTo.Name != "Beta" {
			t.Fatalf("search %q: %+v", q, v)
		}
	}
}

func TestYouTrackProjectsAnswerIsBounded(t *testing.T) {
	t.Parallel()
	e, l := listingEnv(t)
	l.ps = nil
	for i := range app.MaxProjectChoices + 20 {
		l.ps = append(l.ps, domain.YouTrackProject{ID: fmt.Sprint(i), ShortName: fmt.Sprintf("P%d", i)})
	}
	_, _ = e.svc.RefreshYouTrackProjects(t.Context(), owner)
	e.deliver(t)
	if v, err := e.svc.YouTrackProjects(t.Context(), owner, ""); err != nil || len(v.Choices) != app.MaxProjectChoices || v.Total != app.MaxProjectChoices+20 {
		t.Fatalf("%d of %d, %v", len(v.Choices), v.Total, err)
	}
}

// A typo is refused only when the list can tell.
func TestBindRefusesAProjectYouTrackDoesNotHave(t *testing.T) {
	t.Parallel()
	e, l := listingEnv(t)
	ctx := t.Context()
	// Never read: the link is saved and says so.
	if pi, err := e.svc.BindYouTrackProject(ctx, owner, "p1", "SHPO", ""); err != nil || pi.YouTrackLink != domain.LinkUnverified {
		t.Fatalf("never read: %+v %v", pi, err)
	}
	_, _ = e.svc.RefreshYouTrackProjects(ctx, owner)
	if _, err := e.svc.BindYouTrackProject(ctx, owner, "p1", "SHOPP", ""); !errors.Is(err, domain.ErrYouTrackProjectsPending) {
		t.Fatalf("being read: %v", err)
	}
	e.deliver(t)
	// The typo saved before shows up, a new one is refused, the old link can be corrected.
	if pi, err := e.svc.ProjectIntegrations(ctx, owner, "p1"); err != nil || pi.YouTrackLink != domain.LinkMissing {
		t.Fatalf("old typo: %+v %v", pi, err)
	}
	if _, err := e.svc.BindYouTrackProject(ctx, owner, "p1", "SHOPP", ""); !errors.Is(err, domain.ErrYouTrackProjectUnknown) {
		t.Fatalf("typo: %v", err)
	}
	if pi, err := e.svc.BindYouTrackProject(ctx, owner, "p1", "shop", ""); err != nil || pi.YouTrackLink != domain.LinkFound {
		t.Fatalf("existing: %+v %v", pi, err)
	}
	// YouTrack is down: what was read stays, an unknown name cannot be judged.
	l.err = &app.StatusError{Status: 502}
	_, _ = e.svc.RefreshYouTrackProjects(ctx, owner)
	e.deliver(t)
	v, _ := e.svc.YouTrackProjects(ctx, owner, "")
	if c := v.List.Check; v.Total != 2 || c.Status != domain.CheckFailed || c.Code != "unexpected_status" || c.Detail != "HTTP 502" {
		t.Fatalf("after a failure: %+v", v)
	}
	if pi, err := e.svc.BindYouTrackProject(ctx, owner, "p2", "NEWONE", ""); err != nil || pi.YouTrackLink != domain.LinkUnverified {
		t.Fatalf("unjudged: %+v %v", pi, err)
	}
	if pi, err := e.svc.BindYouTrackProject(ctx, owner, "p2", "", ""); err != nil || pi.YouTrackLink != "" {
		t.Fatalf("unlink: %+v %v", pi, err)
	}
}

func TestYouTrackProjectsFollowTheConnection(t *testing.T) {
	t.Parallel()
	e, l := listingEnv(t)
	ctx := t.Context()
	// A successful connection test reads them at once.
	e.probe.result = domain.CheckResult{OK: true, Detail: "robot"}
	_, _ = e.svc.CheckYouTrack(ctx, owner)
	m := e.out.msgs[0]
	if err := e.svc.HandleYouTrackCheck(ctx, messaging.Delivery{Payload: m.Payload, Key: m.Key, Attempt: 1}); err != nil {
		t.Fatal(err)
	}
	e.deliver(t)
	if v, err := e.svc.YouTrackProjects(ctx, owner, ""); err != nil || v.Total != 2 {
		t.Fatalf("after the test: %+v %v", v, err)
	}
	// Another token may see other projects; a reading made with the old one is dropped.
	e.now = e.now.Add(time.Minute)
	_, _ = e.svc.RefreshYouTrackProjects(ctx, owner)
	stale := e.out.msgs[len(e.out.msgs)-1]
	if err := e.replaceConnection(ctx, "https://acme.youtrack.cloud", token); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.HandleYouTrackProjects(ctx, messaging.Delivery{Payload: stale.Payload, Key: stale.Key, Attempt: 1}); err != nil {
		t.Fatal(err)
	}
	if v, err := e.svc.YouTrackProjects(ctx, owner, ""); err != nil || v.Total != 0 || v.List.ReadAt != nil || l.calls != 1 {
		t.Fatalf("after a new token: %+v %v (%d listings)", v, err, l.calls)
	}
	e.deliver(t) // the new token's own reading, queued when it was accepted
	if err := e.svc.DisconnectYouTrack(ctx, owner); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.YouTrackProjects(ctx, owner, ""); !errors.Is(err, domain.ErrNotConfigured) || len(e.store.ytProj) != 0 {
		t.Fatalf("after disconnecting: %v, %d projects left", err, len(e.store.ytProj))
	}
	if err := e.svc.HandleYouTrackProjects(ctx, messaging.Delivery{Payload: []byte("{")}); err == nil {
		t.Fatal("malformed payload accepted")
	}
}

func TestProjectListingFailuresAreNamedWithoutSecrets(t *testing.T) {
	t.Parallel()
	for code, err := range map[string]error{
		"unauthorized": &app.StatusError{Status: 403},
		"redirected":   &app.StatusError{Status: 302},
		"not_found":    domain.ErrNotFound,
		"bad_response": fmt.Errorf("%w: x", app.ErrYouTrackResponse),
		"unreachable":  errors.New("youtrack: timeout Authorization: Bearer " + token),
	} {
		t.Run(code, func(t *testing.T) {
			t.Parallel()
			e, l := listingEnv(t)
			l.err = err
			_, _ = e.svc.RefreshYouTrackProjects(t.Context(), owner)
			e.deliver(t)
			v, _ := e.svc.YouTrackProjects(t.Context(), owner, "")
			if c := v.List.Check; c.Status != domain.CheckFailed || c.Code != code {
				t.Fatalf("check %+v", c)
			}
			noLeak(t, "detail", v.List.Check.Detail)
		})
	}
}

// The token changes while the projects are being listed with the old one: its answer is dropped.
func TestProjectsListedWithAReplacedTokenAreDropped(t *testing.T) {
	t.Parallel()
	e, l := listingEnv(t)
	_, _ = e.svc.RefreshYouTrackProjects(t.Context(), owner)
	l.during = func() {
		if err := e.replaceConnection(t.Context(), "https://acme.youtrack.cloud", token); err != nil {
			t.Error(err)
		}
	}
	e.deliver(t)
	if v, err := e.svc.YouTrackProjects(t.Context(), owner, ""); err != nil || l.calls != 1 || v.Total != 0 || v.List.ReadAt != nil || v.List.Check.Status == domain.CheckOK {
		t.Fatalf("%+v %v, %d listings", v, err, l.calls)
	}
}
