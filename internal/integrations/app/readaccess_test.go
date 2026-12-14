package app_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
)

// KIN-329: off by default, changed by the Owner only, every change audited once.
func TestReadAccessSwitch(t *testing.T) {
	t.Parallel()
	e := newGitHubEnv(t)
	ctx := t.Context()
	v, err := e.svc.ReadAccess(ctx, owner, "p1")
	if err != nil || v.Enabled || !v.At.IsZero() {
		t.Fatalf("default: %+v %v", v, err)
	}
	admin := auth.Principal{UserID: "u2", Login: "admin"}
	if _, err := e.svc.SetReadAccess(ctx, admin, "p1", true); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("someone else turned it on: %v", err)
	}
	if _, err := e.svc.ReadAccess(ctx, admin, "p1"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("someone else read it: %v", err)
	}
	if _, err := e.svc.SetReadAccess(ctx, owner, "nope", true); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown project: %v", err)
	}
	for _, on := range []bool{true, true, false, false} {
		if v, err = e.svc.SetReadAccess(ctx, owner, "p1", on); err != nil || v.Enabled != on || v.By != owner.Login {
			t.Fatalf("set %v: %+v %v", on, v, err)
		}
	}
	if got := e.audit.kinds(); !slices.Equal(got, []string{app.KindReadAccessOn, app.KindReadAccessOff}) {
		t.Fatalf("audit: %v", got)
	}
}

// KIN-329: the Owner is told which repositories are public when others are not.
func TestReadAccessNamesPublicRepositoriesNextToPrivateOnes(t *testing.T) {
	t.Parallel()
	e := newGitHubEnv(t)
	yes, no := true, false
	for _, name := range []string{"api", "site"} {
		e.addRepo(t, "p1", "acme", name)
	}
	public := func(api, site *bool) []string {
		t.Helper()
		for id, r := range e.store.repos {
			r.GitHub.Public = map[string]*bool{"api": api, "site": site}[r.Name]
			e.store.repos[id] = r
		}
		v, err := e.svc.ReadAccess(t.Context(), owner, "p1")
		if err != nil || v.Repositories != 2 {
			t.Fatalf("%+v %v", v, err)
		}
		return v.Public
	}
	if got := public(&no, &yes); !slices.Equal(got, []string{"acme/site"}) {
		t.Errorf("mixed: %v", got)
	}
	if got := public(nil, &yes); !slices.Equal(got, []string{"acme/site"}) {
		t.Errorf("one not known: %v", got)
	}
	if got := public(&yes, &yes); got != nil {
		t.Errorf("all public: %v", got)
	}
}

// KIN-329: the server issues a credential for another repository only while the project's switch is on, only for a
// repository registered in that same project, and only one that can read.
func TestReadSourceStaysInsideTheProject(t *testing.T) {
	t.Parallel()
	e := newGitHubEnv(t)
	e.configure(t)
	ctx := t.Context()
	e.addRepo(t, "p1", "acme", "api")
	e.addRepo(t, "p2", "acme", "secret")
	e.api.read = domain.SyncResult{CheckResult: domain.CheckResult{OK: true}, State: domain.RepoState{InstallationID: 7, DefaultBranch: "dev"}}
	e.deliver(t, app.TopicRepositorySync)

	if _, err := e.gh.ReadSource(ctx, "p1", "acme/api"); !errors.Is(err, domain.ErrReadAccessOff) {
		t.Fatalf("off by default: %v", err)
	}
	set := func(project string, on bool) {
		t.Helper()
		if _, err := e.svc.SetReadAccess(ctx, owner, project, on); err != nil {
			t.Fatal(err)
		}
	}
	set("p1", true)
	src, err := e.gh.ReadSource(ctx, "p1", "acme/api")
	if err != nil || src.Branch != "dev" || src.Token.Reveal() != "ghs_read-only-for-api" {
		t.Fatalf("on: %+v %v", src, err)
	}
	set("p2", true) // the other project's own switch changes nothing for this one
	for _, name := range []string{"acme/secret", "ACME/Secret", "acme/unregistered", "acme", "", "../acme/api", "acme/api/x"} {
		if src, err := e.gh.ReadSource(ctx, "p1", name); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("%q: %+v %v", name, src, err)
		}
	}
	set("p1", false)
	if _, err := e.gh.ReadSource(ctx, "p1", "acme/api"); !errors.Is(err, domain.ErrReadAccessOff) {
		t.Fatalf("turned off: %v", err)
	}
	for _, c := range e.api.calls {
		if c == "token api" || c == "token secret" || c == "read token secret" {
			t.Errorf("a token that must not exist: %q in %v", c, e.api.calls)
		}
	}
}

// KIN-345: taking the access away tells the runners to delete what they keep, once, naming what is gone; giving it does not.
func TestTakingReadAccessAwayForgetsTheCopies(t *testing.T) {
	t.Parallel()
	e := newGitHubEnv(t)
	ctx := t.Context()
	var got []string
	e.svc.ForgetReads = func(_ context.Context, project, repository string) error {
		got = append(got, project+" "+repository)
		return nil
	}
	r := e.addRepo(t, "p1", "acme", "lib")
	for _, on := range []bool{true, false, false} {
		if _, err := e.svc.SetReadAccess(ctx, owner, "p1", on); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.svc.RemoveRepository(ctx, owner, "p1", r.ID); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, []string{"p1 ", "p1 acme/lib"}) {
		t.Fatalf("%q", got)
	}
	e.svc.ForgetReads = func(context.Context, string, string) error { return errors.New("db") }
	if _, err := e.svc.SetReadAccess(ctx, owner, "p1", true); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.SetReadAccess(ctx, owner, "p1", false); err == nil {
		t.Fatal("the switch and the order to the runners are one change")
	}
}
