package app

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/agentsettings/domain"
	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/platform/redact"
)

type fakeStore struct {
	mu  sync.Mutex
	obs map[string]domain.Observation
	aps map[string]domain.Approval
}

func (f *fakeStore) SaveObservation(_ context.Context, o domain.Observation) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.obs[o.ProjectID+"|"+o.Repository+"|"+o.RunnerID] = o
	return nil
}

func (f *fakeStore) Observations(_ context.Context, projectID string, _ int) ([]domain.Observation, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []domain.Observation
	for _, o := range f.obs {
		if o.ProjectID == projectID {
			out = append(out, o)
		}
	}
	return out, nil
}

func (f *fakeStore) Approvals(_ context.Context, projectID string) ([]domain.Approval, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []domain.Approval
	for _, a := range f.aps {
		if a.ProjectID == projectID {
			out = append(out, a)
		}
	}
	return out, nil
}

func (f *fakeStore) SaveApproval(_ context.Context, a domain.Approval) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.aps[a.ProjectID+"|"+a.Repository+"|"+a.Path] = a
	return nil
}

func (f *fakeStore) DeleteApproval(_ context.Context, projectID, repository, path string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := projectID + "|" + repository + "|" + path
	_, ok := f.aps[k]
	delete(f.aps, k)
	return ok, nil
}

type fakeProjects struct{ admins []string }

func (f fakeProjects) Manages(_ context.Context, a Actor, projectID string) (bool, error) {
	if projectID != "p1" {
		return false, domain.ErrNotFound
	}
	return a.Owner || slices.Contains(f.admins, a.Login), nil
}

type fakeAudit struct {
	mu      sync.Mutex
	entries []auditapp.Entry
}

func (f *fakeAudit) Record(_ context.Context, e auditapp.Entry) error {
	if err := e.Check(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.entries = append(f.entries, e)
	return nil
}

type noTx struct{}

func (noTx) InTx(ctx context.Context, fn func(ctx context.Context) error) error { return fn(ctx) }

var (
	hashA = strings.Repeat("a", 64)
	hashB = strings.Repeat("b", 64)
	owner = Actor{UserID: "u1", Login: "owner", Owner: true}
	admin = Actor{UserID: "u2", Login: "admin"}
	other = Actor{UserID: "u3", Login: "dev"}
)

func newService() (*Service, *fakeStore, *fakeAudit, *time.Time) {
	st := &fakeStore{obs: map[string]domain.Observation{}, aps: map[string]domain.Approval{}}
	au := &fakeAudit{}
	now := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	s := &Service{Store: st, Projects: fakeProjects{admins: []string{"admin"}}, Audit: au, Tx: noTx{},
		Now: func() time.Time { return now }}
	return s, st, au, &now
}

func report(runner, hash string, dropped ...string) domain.Observation {
	return domain.Observation{ProjectID: "p1", Repository: "acme/app", RunnerID: runner,
		Files: []domain.File{{Path: domain.ClaudeSettings, SHA256: hash}}, Dropped: dropped}
}

// AC (KIN-425): Owner and project admins see the effective rules; others do not; only the Owner approves, the approval
// is audited and goes with the repository's assignments.
func TestViewAndApprove(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s, _, au, _ := newService()
	if err := s.Observe(ctx, report("r1", hashA, "Bash(make lint)", "Bash(curl:*)")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.View(ctx, other, "p1"); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("member view: %v", err)
	}
	v, err := s.View(ctx, admin, "p1")
	if err != nil || v.CanApprove || len(v.Repositories) != 1 || len(v.Repositories[0].Dropped) != 2 {
		t.Fatalf("admin view %+v, %v", v, err)
	}
	req := ApproveRequest{Repository: "acme/app", Path: domain.ClaudeSettings, SHA256: hashA, Allow: []string{"Bash(make lint)"}}
	if err := s.Approve(ctx, admin, "p1", req); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("admin approves: %v", err)
	}
	if err := s.Approve(ctx, owner, "p1", ApproveRequest{Repository: "acme/app", Path: domain.ClaudeSettings, SHA256: hashA,
		Allow: []string{"Bash"}}); !errors.Is(err, domain.ErrNotDropped) {
		t.Errorf("line not offered: %v", err)
	}
	if err := s.Approve(ctx, owner, "p1", req); err != nil {
		t.Fatal(err)
	}
	if len(au.entries) != 1 || au.entries[0].Kind != KindWideningApproved || au.entries[0].Details["sha256"] != hashA {
		t.Errorf("audit = %+v", au.entries)
	}
	got, err := s.Sendable(ctx, "p1", "acme/app")
	if err != nil || len(got) != 1 || !slices.Equal(got[0].Allow, req.Allow) || got[0].By != "owner" {
		t.Fatalf("sendable %+v, %v", got, err)
	}
	if err := s.Revoke(ctx, owner, "p1", "acme/app", domain.ClaudeSettings); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Sendable(ctx, "p1", "acme/app"); len(got) != 0 || au.entries[1].Kind != KindWideningRevoked {
		t.Errorf("after revoke: %+v, audit %+v", got, au.entries)
	}
	if err := s.Revoke(ctx, owner, "p1", "acme/app", domain.ClaudeSettings); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("revoke twice: %v", err)
	}
}

// AC (KIN-425): an approval with a stale hash is ignored — once a runner reports the file with new content the approval
// is no longer sent, and the new content cannot be approved under the old hash.
func TestStaleApprovalIsIgnored(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s, _, _, now := newService()
	_ = s.Observe(ctx, report("r1", hashA, "Bash(make lint)"))
	req := ApproveRequest{Repository: "acme/app", Path: domain.ClaudeSettings, SHA256: hashA, Allow: []string{"Bash(make lint)"}}
	if err := s.Approve(ctx, owner, "p1", req); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(time.Minute)
	_ = s.Observe(ctx, report("r1", hashB, "Bash(make lint)"))
	if got, _ := s.Sendable(ctx, "p1", "acme/app"); len(got) != 0 {
		t.Errorf("stale approval sent: %+v", got)
	}
	v, _ := s.View(ctx, owner, "p1")
	if !v.Repositories[0].Stale || v.Repositories[0].Dropped[0].Approved {
		t.Errorf("view %+v", v.Repositories[0])
	}
	if err := s.Approve(ctx, owner, "p1", ApproveRequest{Repository: "acme/app", Path: domain.ClaudeSettings,
		SHA256: strings.Repeat("c", 64), Allow: req.Allow}); !errors.Is(err, domain.ErrStaleHash) {
		t.Errorf("unknown hash: %v", err)
	}
}

// Review (KIN-425): the Control Plane masks secrets in every reported line itself (whatever runner sent it), so neither
// the stored observation nor the view holds one; a masked repository line is shown but cannot be approved.
func TestObserveMasksSecretsInEveryLine(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s, st, _, _ := newService()
	raw := "Bash(curl -H 'Authorization: Bearer abcdef0123456789abcdef0123456789':*)"
	o := report("r1", hashA, raw, "Bash(make lint)")
	o.Repo = domain.Layer{Allow: []string{raw}, Deny: []string{"Bash(export TOKEN=fake-test-value-not-a-credential-0001)"}}
	o.Machine = domain.Layer{Allow: []string{raw}, Ask: []string{raw}}
	if err := s.Observe(ctx, o); err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(st.obs); strings.Contains(string(b), "abcdef0123456789") || strings.Contains(string(b), "fake-test-value") {
		t.Fatalf("a secret was kept: %s", b)
	}
	v, err := s.View(ctx, owner, "p1")
	if err != nil {
		t.Fatal(err)
	}
	r := v.Repositories[0]
	if len(r.Dropped) != 2 || !r.Dropped[0].Secret || len(v.Runners[0].Machine.Allow) != 1 || !domain.Masked(v.Runners[0].Machine.Allow[0]) ||
		len(r.Repo.Deny) != 1 || !domain.Masked(r.Repo.Deny[0]) {
		t.Fatalf("view %+v %+v", r, v.Runners)
	}
	if err := s.Approve(ctx, owner, "p1", ApproveRequest{Repository: "acme/app", Path: domain.ClaudeSettings, SHA256: hashA,
		Allow: []string{r.Dropped[0].Line}}); err == nil {
		t.Error("a masked line was approved")
	}
	if redact.Placeholder != domain.Redacted {
		t.Errorf("the domain's mark %q is not the redaction's %q", domain.Redacted, redact.Placeholder)
	}
}
