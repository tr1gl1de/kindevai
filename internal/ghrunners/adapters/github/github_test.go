package github

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/ghrunners/app"
	"github.com/tr1gl1de/kindevai/internal/ghrunners/domain"
	iapp "github.com/tr1gl1de/kindevai/internal/integrations/app"
	idomain "github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/protocol"
)

type fakeAPI struct {
	err       error
	mintErr   error // of RunnerToken alone
	tokenRepo int64
	tokenInst int64
	got       string
}

func (f *fakeAPI) Installations(context.Context, iapp.AppCredentials) ([]idomain.Installation, error) {
	return []idomain.Installation{{ID: 5, Account: "acme"}}, f.err
}

func (f *fakeAPI) InstallationRepositories(_ context.Context, _ iapp.AppCredentials, inst int64, _ string) ([]idomain.InstalledRepository, error) {
	return []idomain.InstalledRepository{{ID: 42, FullName: "acme/app", Private: true}}, f.err
}

func (f *fakeAPI) RunnerToken(_ context.Context, _ iapp.AppCredentials, inst, repo int64) (idomain.Secret, error) {
	f.tokenInst, f.tokenRepo = inst, repo
	s, _ := idomain.NewSecret("ghs_installation")
	if f.mintErr != nil {
		return idomain.Secret{}, f.mintErr
	}
	return s, f.err
}

func (f *fakeAPI) Runners(_ context.Context, _ idomain.Secret, owner, name string) ([]idomain.ActionsRunner, error) {
	f.got = owner + "/" + name
	return []idomain.ActionsRunner{{ID: 7, Name: "kdv-x"}}, f.err
}

func (f *fakeAPI) RegistrationToken(context.Context, idomain.Secret, string, string) (idomain.RunnerToken, error) {
	f.got = "registration"
	s, _ := idomain.NewSecret("REGTOKEN")
	return idomain.RunnerToken{Token: s, ExpiresAt: time.Unix(100, 0)}, f.err
}

func (f *fakeAPI) RemoveToken(context.Context, idomain.Secret, string, string) (idomain.RunnerToken, error) {
	f.got = "remove"
	s, _ := idomain.NewSecret("RMTOKEN")
	return idomain.RunnerToken{Token: s, ExpiresAt: time.Unix(100, 0)}, f.err
}

func (f *fakeAPI) SetRunnerLabels(context.Context, idomain.Secret, string, string, int64, []string) ([]idomain.RunnerLabel, error) {
	return nil, f.err
}

func (f *fakeAPI) RemoveRunnerLabels(context.Context, idomain.Secret, string, string, int64) ([]idomain.RunnerLabel, error) {
	return nil, f.err
}

func (f *fakeAPI) DeleteRunner(_ context.Context, _ idomain.Secret, owner, name string, id int64) error {
	f.got = fmt.Sprintf("delete %s/%s %d", owner, name, id)
	return f.err
}

func adapter(api *fakeAPI, credErr error) *Adapter {
	return &Adapter{API: api, Credentials: func(context.Context) (iapp.AppCredentials, error) {
		return iapp.AppCredentials{AppID: 1}, credErr
	}}
}

func TestRepositoriesAndTokens(t *testing.T) {
	t.Parallel()
	api := &fakeAPI{}
	a := adapter(api, nil)
	rs, _, err := a.Repositories(t.Context())
	if err != nil || len(rs) != 1 || rs[0] != (domain.Repository{ID: 42, InstallationID: 5, FullName: "acme/app", Private: true}) {
		t.Fatalf("repositories %+v %v", rs, err)
	}
	repo := rs[0]
	tok, exp, err := a.Token(t.Context(), repo, protocol.TokenRegistration)
	if err != nil || tok != "REGTOKEN" || exp.Unix() != 100 || api.tokenRepo != 42 || api.tokenInst != 5 {
		t.Fatalf("token %q %v %v (repo %d inst %d)", tok, exp, err, api.tokenRepo, api.tokenInst)
	}
	if tok, _, _ := a.Token(t.Context(), repo, protocol.TokenRemove); tok != "RMTOKEN" {
		t.Fatalf("remove token %q", tok)
	}
	if _, _, err := a.Token(t.Context(), repo, "admin"); err == nil {
		t.Fatal("unknown token kind accepted")
	}
	runners, err := a.Runners(t.Context(), repo)
	if err != nil || len(runners) != 1 || runners[0].ID != 7 || api.got != "acme/app" {
		t.Fatalf("runners %+v %v %s", runners, err, api.got)
	}
}

// KIN-217: a removed runner's leftover registration is deleted with the runner-only installation token.
func TestDeleteRunner(t *testing.T) {
	t.Parallel()
	api := &fakeAPI{}
	repo := domain.Repository{ID: 42, InstallationID: 5, FullName: "acme/app"}
	if err := adapter(api, nil).DeleteRunner(t.Context(), repo, 9); err != nil || api.got != "delete acme/app 9" ||
		api.tokenRepo != 42 || api.tokenInst != 5 {
		t.Fatalf("delete: %v %q %d/%d", err, api.got, api.tokenInst, api.tokenRepo)
	}
	if err := adapter(&fakeAPI{err: idomain.ErrGitHubRateLimited}, nil).DeleteRunner(t.Context(), repo, 9); !errors.Is(err, app.ErrGitHubRateLimited) {
		t.Fatalf("rate limited: %v", err)
	}
}

func TestErrorMapping(t *testing.T) {
	t.Parallel()
	repo := domain.Repository{ID: 42, InstallationID: 5, FullName: "acme/app"}
	cases := []struct {
		err  error
		want error
	}{
		{idomain.ErrGitHubPermissionMissing, app.ErrGitHubPermission},
		{idomain.ErrGitHubSuspended, app.ErrGitHubSuspended},
		{idomain.ErrGitHubSuspended, app.ErrGitHubPermission},
		{idomain.ErrGitHubRateLimited, app.ErrGitHubRateLimited},
		{idomain.ErrGitHubUnavailable, app.ErrGitHubUnavailable},
		{messaging.Permanent(idomain.ErrGitHubAnswerTooLarge), app.ErrGitHubAnswerTooLarge},
	}
	for _, c := range cases {
		a := adapter(&fakeAPI{err: c.err}, nil)
		if err := a.SetLabels(t.Context(), repo, 1, []string{"x"}); !errors.Is(err, c.want) {
			t.Errorf("%v -> %v", c.err, err)
		} else if messaging.IsPermanent(err) != messaging.IsPermanent(c.err) || errors.Is(err, app.ErrGitHubUnavailable) != errors.Is(c.err, idomain.ErrGitHubUnavailable) {
			t.Errorf("%v -> %v: wrong kind", c.err, err)
		}
	}
	if _, _, err := adapter(&fakeAPI{}, idomain.ErrNotConfigured).Repositories(t.Context()); !errors.Is(err, app.ErrGitHubNotSetUp) {
		t.Fatalf("not configured: %v", err)
	}
	if err := adapter(&fakeAPI{}, nil).RemoveLabels(t.Context(), domain.Repository{FullName: "bad"}, 1); !errors.Is(err, app.ErrGitHubNotFound) {
		t.Fatalf("bad name: %v", err)
	}
}

// KIN-613: GitHub does not know the installation of the App (another one took over, or it was uninstalled). That says
// nothing about the runner: the call is made again once the next sync knows more, and opens no circuit.
func TestAnUnknownInstallationIsNotAMissingRunner(t *testing.T) {
	t.Parallel()
	repo := domain.Repository{ID: 42, InstallationID: 5, FullName: "acme/app"}
	for name, c := range map[string]struct {
		inst int64
		err  error
	}{"not found": {5, idomain.ErrGitHubNotFound}, "not known yet": {0, nil}} {
		repo.InstallationID = c.inst
		api := &fakeAPI{mintErr: c.err}
		err := adapter(api, nil).DeleteRunner(t.Context(), repo, 9)
		if errors.Is(err, app.ErrGitHubNotFound) || !errors.Is(err, app.ErrGitHubUnavailable) || !messaging.IsNotReady(err) || api.got != "" {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// KIN-619: a listing that fails still returns the suspensions, those listed after the failing installation too.
func TestAFailedListingKeepsTheSuspensions(t *testing.T) {
	t.Parallel()
	a := adapter(&fakeAPI{}, nil)
	a.API = failingListing{&fakeAPI{}}
	repos, suspended, err := a.Repositories(t.Context())
	if !errors.Is(err, app.ErrGitHubUnavailable) || repos != nil || len(suspended) != 1 || suspended[0] != (domain.Suspension{InstallationID: 6, Account: "beta"}) {
		t.Fatalf("%v %v %v", repos, suspended, err)
	}
}

// failingListing has acme's repositories unreadable and beta suspended.
type failingListing struct{ *fakeAPI }

func (failingListing) Installations(context.Context, iapp.AppCredentials) ([]idomain.Installation, error) {
	return []idomain.Installation{{ID: 5, Account: "acme"}, {ID: 6, Account: "beta", Suspended: true}}, nil
}

func (failingListing) InstallationRepositories(context.Context, iapp.AppCredentials, int64, string) ([]idomain.InstalledRepository, error) {
	return nil, idomain.ErrGitHubUnavailable
}
