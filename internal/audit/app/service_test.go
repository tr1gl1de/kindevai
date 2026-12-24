package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/audit/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/redact"
)

type memRepo struct {
	mu     sync.Mutex
	events []domain.Event
	last   domain.Filter
}

func (m *memRepo) Append(_ context.Context, e domain.Event) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e.ID = int64(len(m.events) + 1)
	m.events = append(m.events, e)
	return e.ID, nil
}

// Query honours only Before and Limit; the SQLite adapter tests cover the other filters.
func (m *memRepo) Query(_ context.Context, f domain.Filter) ([]domain.Event, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.last = f
	var out []domain.Event
	for i := len(m.events) - 1; i >= 0 && len(out) < f.Limit; i-- {
		if f.Before == 0 || m.events[i].ID < f.Before {
			out = append(out, m.events[i])
		}
	}
	return out, nil
}

func (m *memRepo) Kinds(context.Context) ([]string, error) { return []string{"user.created"}, nil }

var (
	owner = auth.Principal{UserID: "u-owner", Login: "owner", Owner: true}
	bob   = auth.Principal{UserID: "u-bob", Login: "bob"}
	now   = time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
)

func newService() (*Service, *memRepo) {
	r := &memRepo{}
	return &Service{Repo: r, Now: func() time.Time { return now }}, r
}

func TestRecordStoresEventWithTimeAndActor(t *testing.T) {
	t.Parallel()
	s, r := newService()
	err := s.Record(t.Context(), Entry{Actor: UserActor(owner), Kind: "invitation.created", ProjectID: "p1",
		Subject: "invitation:i1", Details: map[string]string{"role": "member"}})
	if err != nil {
		t.Fatal(err)
	}
	e := r.events[0]
	if !e.At.Equal(now) || e.Actor != (Actor{Type: domain.ActorUser, ID: "u-owner", Label: "owner"}) ||
		e.Kind != "invitation.created" || e.ProjectID != "p1" || e.Details["role"] != "member" {
		t.Fatalf("event = %+v", e)
	}
	if err := s.Record(t.Context(), Entry{Actor: UserActor(owner), Kind: "bad"}); !errors.Is(err, domain.ErrInvalidEvent) {
		t.Fatalf("invalid kind = %v", err)
	}
}

func TestRecordRedactsSecretLikeValues(t *testing.T) {
	t.Parallel()
	s, r := newService()
	ghToken := "ghp_" + strings.Repeat("aB3", 12)
	err := s.Record(t.Context(), Entry{Actor: System(), Kind: "integration.configured", Details: map[string]string{
		"password":    "correct horse battery staple",
		"api_key":     "plain-looking",
		"header":      "Bearer abc.def.ghi",
		"token_value": ghToken,
		"note":        "rotated to " + ghToken + " by owner",
		"botToken":    "123456789:AAHdqTcvCH1vGWJxfSeofSAs0K5PALDsaw0",
		"remote":      "https://x:secret-pass@github.com/a/b.git",
		"login":       "alice",
		"repo":        "https://github.com/a/b",
	}, Subject: "credential:" + ghToken})
	if err != nil {
		t.Fatal(err)
	}
	e := r.events[0]
	for _, k := range []string{"password", "api_key", "header", "token_value", "botToken", "remote"} {
		if e.Details[k] != redact.Placeholder {
			t.Errorf("details[%s] = %q, want redacted", k, e.Details[k])
		}
	}
	if strings.Contains(e.Details["note"], ghToken) || !strings.HasPrefix(e.Details["note"], "rotated to ") {
		t.Errorf("note = %q", e.Details["note"])
	}
	if strings.Contains(e.Subject, ghToken) {
		t.Errorf("subject = %q", e.Subject)
	}
	if e.Details["login"] != "alice" || e.Details["repo"] != "https://github.com/a/b" {
		t.Errorf("plain values changed: %+v", e.Details)
	}
}

func TestQueryIsOwnerOnlyAndPaginates(t *testing.T) {
	t.Parallel()
	s, r := newService()
	for range 5 {
		if err := s.Record(t.Context(), Entry{Actor: UserActor(owner), Kind: "user.created"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Query(t.Context(), bob, domain.Filter{}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("non-owner query = %v", err)
	}
	if _, err := s.Kinds(t.Context(), bob); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("non-owner kinds = %v", err)
	}
	p, err := s.Query(t.Context(), owner, domain.Filter{Limit: 2})
	if err != nil || len(p.Events) != 2 || p.Events[0].ID != 5 || p.Next != 4 {
		t.Fatalf("page 1 = %+v, %v", p, err)
	}
	p, _ = s.Query(t.Context(), owner, domain.Filter{Limit: 2, Before: p.Next})
	if len(p.Events) != 2 || p.Events[0].ID != 3 || p.Next != 2 {
		t.Fatalf("page 2 = %+v", p)
	}
	p, _ = s.Query(t.Context(), owner, domain.Filter{Limit: 2, Before: p.Next})
	if len(p.Events) != 1 || p.Next != 0 {
		t.Fatalf("last page = %+v", p)
	}
	if _, err := s.Query(t.Context(), owner, domain.Filter{Limit: -1}); !errors.Is(err, domain.ErrInvalidFilter) {
		t.Fatalf("bad filter = %v", err)
	}
	if r.last.Limit != 3 {
		t.Fatalf("repository asked for %d rows, want limit+1 = 3", r.last.Limit)
	}
}

type fakeNames struct {
	calls map[string]int
	asked map[string][]string
}

func (f *fakeNames) lookup(kind string, ids []string, known map[string]string) (map[string]string, error) {
	if f.calls == nil {
		f.calls, f.asked = map[string]int{}, map[string][]string{}
	}
	f.calls[kind]++
	f.asked[kind] = ids
	out := map[string]string{}
	for _, id := range ids {
		if n, ok := known[id]; ok {
			out[id] = n
		}
	}
	return out, nil
}

func (f *fakeNames) RunnerNames(_ context.Context, ids []string) (map[string]string, error) {
	return f.lookup("runner", ids, map[string]string{"R1": "build-01"})
}

func (f *fakeNames) TaskTitles(_ context.Context, ids []string) (map[string]string, error) {
	return f.lookup("task", ids, map[string]string{"T1": "Export CSV"})
}

func (f *fakeNames) ApprovalTitles(_ context.Context, ids []string) (map[string]string, error) {
	return f.lookup("approval", ids, map[string]string{"A1": "Export CSV"})
}

// KIN-204: a page names the runners, tasks and approvals its events refer to, one lookup per kind per page;
// an id that is gone stays unnamed.
func TestQueryNamesReferencedObjectsInOneLookupPerKind(t *testing.T) {
	t.Parallel()
	s, _ := newService()
	names := &fakeNames{}
	s.Names = names
	for _, e := range []Entry{
		{Actor: Runner("R1", "R1"), Kind: "workflow.artifact_stored", Subject: "task:T1"},
		{Actor: System(), Kind: "workflow.merge_held", Subject: "task:T1", Details: map[string]string{"runnerId": "R9"}},
		{Actor: UserActor(owner), Kind: "approval.approved", Subject: "approval:A1"},
	} {
		if err := s.Record(t.Context(), e); err != nil {
			t.Fatal(err)
		}
	}
	p, err := s.Query(t.Context(), owner, domain.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"runner:R1": "build-01", "task:T1": "Export CSV", "approval:A1": "Export CSV"}
	if len(p.Names) != len(want) {
		t.Fatalf("Names = %v, want %v", p.Names, want)
	}
	for k, v := range want {
		if p.Names[k] != v {
			t.Errorf("Names[%q] = %q, want %q", k, p.Names[k], v)
		}
	}
	for _, kind := range []string{"runner", "task", "approval"} {
		if names.calls[kind] != 1 {
			t.Errorf("%s lookups = %d, want 1", kind, names.calls[kind])
		}
	}
	if got := names.asked["runner"]; len(got) != 2 {
		t.Errorf("runner ids asked = %v, want R1 and R9", got)
	}
}

func TestQueryWithoutNamesLeavesIDs(t *testing.T) {
	t.Parallel()
	s, _ := newService()
	if err := s.Record(t.Context(), Entry{Actor: Runner("R1", ""), Kind: "workflow.push_refused", Subject: "task:T1"}); err != nil {
		t.Fatal(err)
	}
	p, err := s.Query(t.Context(), owner, domain.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Names) != 0 {
		t.Fatalf("Names = %v, want none", p.Names)
	}
}

// KIN-367: a project of fifty repositories fits an entry whole, with names that could never be keys.
func TestAddListKeepsEveryItemOfALongList(t *testing.T) {
	t.Parallel()
	var items []string
	for i := range 50 {
		items = append(items, fmt.Sprintf("acme/a-service-with-a-long-name-%02d feature/KIN-%d-change %040x", i, i, 0xabcdef<<20+i))
	}
	d := map[string]string{"project": "ask"}
	AddList(d, "repositories", items)
	AddList(d, "none", nil)
	e := Entry{Actor: domain.Actor{Type: domain.ActorUser, ID: "u1", Label: "maria"}, Kind: "approvals.autonomy_updated", ProjectID: "p1", Subject: "project:p1", Details: d}
	ev, err := e.event(time.Unix(0, 0))
	if err != nil {
		t.Fatal(err)
	}
	var all []string
	for _, v := range ev.Details {
		all = append(all, strings.Split(v, "; ")...)
	}
	for _, item := range items {
		if !slices.Contains(all, item) {
			t.Errorf("lost: %s", item)
		}
	}
	if len(all) != len(items)+1 {
		t.Errorf("%d values, want %d", len(all), len(items)+1)
	}
	e.Details = map[string]string{"repository acme/shop": "ask"}
	if e.Check() == nil {
		t.Error("a name as a key was taken")
	}
}

func TestListValueSaysHowManyItemsItLeavesOut(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("ж", 400) // 800 bytes
	for _, tt := range []struct {
		items []string
		want  string
	}{
		{nil, ""},
		{[]string{"a", "b"}, "a; b"},
		{[]string{"a", long, "b"}, "a (+2 more)"},
		{[]string{long, "b"}, strings.Repeat("ж", 249) + "… (+1 more)"},
	} {
		if got := ListValue(tt.items); got != tt.want || len(got) > domain.MaxDetailLen {
			t.Errorf("ListValue = %q (%d), want %q", got, len(got), tt.want)
		}
	}
}
