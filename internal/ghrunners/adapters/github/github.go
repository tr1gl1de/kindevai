// Package github adapts the integrations context's GitHub App client (KIN-211) to the ghrunners outbox workers:
// every runner call uses an installation token restricted to the runner's repository (by its stable id) with the
// runner-only permission set; registration and remove tokens are fetched just in time and never kept.
package github

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/ghrunners/app"
	"github.com/tr1gl1de/kindevai/internal/ghrunners/domain"
	iapp "github.com/tr1gl1de/kindevai/internal/integrations/app"
	idomain "github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/protocol"
)

// API is the part of the GitHub client (integrations/adapters/github.Client) the runners need.
type API interface {
	Installations(ctx context.Context, creds iapp.AppCredentials) ([]idomain.Installation, error)
	InstallationRepositories(ctx context.Context, creds iapp.AppCredentials, installationID int64, query string) ([]idomain.InstalledRepository, error)
	RunnerToken(ctx context.Context, creds iapp.AppCredentials, installationID, repoID int64) (idomain.Secret, error)
	Runners(ctx context.Context, tok idomain.Secret, owner, name string) ([]idomain.ActionsRunner, error)
	RegistrationToken(ctx context.Context, tok idomain.Secret, owner, name string) (idomain.RunnerToken, error)
	RemoveToken(ctx context.Context, tok idomain.Secret, owner, name string) (idomain.RunnerToken, error)
	SetRunnerLabels(ctx context.Context, tok idomain.Secret, owner, name string, id int64, set []string) ([]idomain.RunnerLabel, error)
	RemoveRunnerLabels(ctx context.Context, tok idomain.Secret, owner, name string, id int64) ([]idomain.RunnerLabel, error)
	DeleteRunner(ctx context.Context, tok idomain.Secret, owner, name string, id int64) error
}

// Adapter implements app.GitHub.
type Adapter struct {
	API API
	// Credentials loads the App's credentials (integrations GitHubService.AppCredentials).
	Credentials func(ctx context.Context) (iapp.AppCredentials, error)
	Now         func() time.Time
}

var _ app.GitHub = (*Adapter)(nil)

// mapErr turns the client's typed failures into the port's errors (the message never carries credentials).
func mapErr(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, idomain.ErrNotConfigured):
		return app.ErrGitHubNotSetUp
	case errors.Is(err, idomain.ErrGitHubSuspended):
		return fmt.Errorf("%w: %w", app.ErrGitHubSuspended, err)
	case errors.Is(err, idomain.ErrGitHubPermissionMissing):
		return fmt.Errorf("%w: %w", app.ErrGitHubPermission, err)
	case errors.Is(err, idomain.ErrGitHubForbidden):
		return fmt.Errorf("%w: %w", app.ErrGitHubRefused, err)
	case errors.Is(err, idomain.ErrGitHubUnauthorized):
		return fmt.Errorf("%w: %w", app.ErrGitHubPermission, err)
	case errors.Is(err, idomain.ErrGitHubNotFound), errors.Is(err, idomain.ErrNotInstalled):
		return fmt.Errorf("%w: %w", app.ErrGitHubNotFound, err)
	case errors.Is(err, idomain.ErrGitHubRateLimited):
		return fmt.Errorf("%w: %w", app.ErrGitHubRateLimited, err)
	case errors.Is(err, idomain.ErrGitHubAnswerTooLarge):
		return fmt.Errorf("%w: %w", app.ErrGitHubAnswerTooLarge, err)
	}
	return fmt.Errorf("%w: %w", app.ErrGitHubUnavailable, err)
}

func split(full string) (owner, name string, err error) {
	owner, name, ok := strings.Cut(full, "/")
	if !ok || owner == "" || name == "" {
		return "", "", fmt.Errorf("%w: repository name %q", app.ErrGitHubNotFound, full)
	}
	return owner, name, nil
}

// App implements app.GitHub.
func (a *Adapter) App(ctx context.Context) (int64, error) {
	creds, err := a.Credentials(ctx)
	if errors.Is(err, idomain.ErrNotConfigured) {
		return 0, app.ErrGitHubNotSetUp
	}
	return creds.AppID, err
}

// refusal is why GitHub lastingly refuses one installation, "" for any other failure. A rate limit is a 403 too, but
// the client tells it apart before this.
func refusal(err error) string {
	switch {
	case errors.Is(err, idomain.ErrGitHubIPAllowList):
		return domain.RefusalIPAllowList
	case errors.Is(err, idomain.ErrGitHubPermissionMissing):
		return domain.RefusalPermission
	case errors.Is(err, idomain.ErrGitHubForbidden):
		return domain.RefusalForbidden
	}
	return ""
}

// Repositories implements app.GitHub: every installation's repositories. An installation that is suspended (KIN-619)
// or that GitHub refuses (KIN-621) is returned apart instead of failing the listing; any other failure fails it, and
// the installations found by then are returned with it.
func (a *Adapter) Repositories(ctx context.Context) ([]domain.Repository, domain.Suspensions, error) {
	creds, err := a.Credentials(ctx)
	if err != nil {
		return nil, nil, mapErr(err)
	}
	insts, err := a.API.Installations(ctx, creds)
	if err != nil {
		return nil, nil, mapErr(err)
	}
	var out []domain.Repository
	var suspended domain.Suspensions
	suspend := func(i idomain.Installation, why string) {
		suspended = append(suspended, domain.Suspension{InstallationID: i.ID, Account: i.Account, Refusal: why})
	}
	for _, inst := range insts {
		if inst.Suspended {
			suspend(inst, "")
		}
	}
	read, refused := 0, []string{}
	for _, inst := range insts {
		if inst.Suspended {
			continue
		}
		rs, err := a.API.InstallationRepositories(ctx, creds, inst.ID, "")
		// Suspended since the installations were listed: GitHub says so in its refusal.
		if errors.Is(err, idomain.ErrGitHubSuspended) {
			suspend(inst, "")
			continue
		}
		if why := refusal(err); why != "" {
			suspend(inst, why)
			refused = append(refused, inst.Account+" ("+why+")")
			continue
		}
		if err != nil {
			return nil, suspended, mapErr(err)
		}
		read++
		for _, r := range rs {
			out = append(out, domain.Repository{ID: r.ID, InstallationID: inst.ID, FullName: r.FullName,
				Private: r.Private, Archived: r.Archived})
		}
	}
	if read == 0 && len(refused) > 0 {
		slices.Sort(refused) // the same refusals read the same: one dead letter (KIN-630)
		return out, suspended, fmt.Errorf("%w: %s", app.ErrGitHubNothingRead, strings.Join(refused, ", "))
	}
	return out, suspended, nil
}

// token returns the runner-only installation token of the repository with its owner and name.
func (a *Adapter) token(ctx context.Context, repo domain.Repository) (idomain.Secret, string, string, error) {
	owner, name, err := split(repo.FullName)
	if err != nil {
		return idomain.Secret{}, "", "", err
	}
	creds, err := a.Credentials(ctx)
	if err != nil {
		return idomain.Secret{}, "", "", mapErr(err)
	}
	if repo.InstallationID == 0 { // another App took over; the next sync finds its installation (KIN-613)
		return idomain.Secret{}, "", "", messaging.NotReady(fmt.Errorf("%w: the app's installation is not known yet", app.ErrGitHubUnavailable))
	}
	tok, err := a.API.RunnerToken(ctx, creds, repo.InstallationID, repo.ID)
	if errors.Is(err, idomain.ErrGitHubNotFound) || errors.Is(err, idomain.ErrNotInstalled) {
		// Not this App's installation, or no longer: that says nothing about the repository's runners, and nothing about
		// GitHub being down. The next sync corrects the installation or marks the repository gone.
		return idomain.Secret{}, "", "", messaging.NotReady(fmt.Errorf("%w: unknown installation", app.ErrGitHubUnavailable))
	}
	if err != nil {
		return idomain.Secret{}, "", "", mapErr(err)
	}
	return tok, owner, name, nil
}

// Runners implements app.GitHub.
func (a *Adapter) Runners(ctx context.Context, repo domain.Repository) ([]app.GitHubRunner, error) {
	tok, owner, name, err := a.token(ctx, repo)
	if err != nil {
		return nil, err
	}
	rs, err := a.API.Runners(ctx, tok, owner, name)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]app.GitHubRunner, 0, len(rs))
	for _, r := range rs {
		out = append(out, app.GitHubRunner{ID: r.ID, Name: r.Name})
	}
	return out, nil
}

// Token implements app.GitHub.
func (a *Adapter) Token(ctx context.Context, repo domain.Repository, kind string) (string, time.Time, error) {
	tok, owner, name, err := a.token(ctx, repo)
	if err != nil {
		return "", time.Time{}, err
	}
	var t idomain.RunnerToken
	switch kind {
	case protocol.TokenRegistration:
		t, err = a.API.RegistrationToken(ctx, tok, owner, name)
	case protocol.TokenRemove:
		t, err = a.API.RemoveToken(ctx, tok, owner, name)
	default:
		return "", time.Time{}, fmt.Errorf("%w: token kind %q", app.ErrGitHubUnavailable, kind)
	}
	if err != nil {
		return "", time.Time{}, mapErr(err)
	}
	return t.Token.Reveal(), t.ExpiresAt, nil
}

// SetLabels implements app.GitHub.
func (a *Adapter) SetLabels(ctx context.Context, repo domain.Repository, id int64, labels []string) error {
	tok, owner, name, err := a.token(ctx, repo)
	if err != nil {
		return err
	}
	_, err = a.API.SetRunnerLabels(ctx, tok, owner, name, id, labels)
	return mapErr(err)
}

// RemoveLabels implements app.GitHub.
func (a *Adapter) RemoveLabels(ctx context.Context, repo domain.Repository, id int64) error {
	tok, owner, name, err := a.token(ctx, repo)
	if err != nil {
		return err
	}
	_, err = a.API.RemoveRunnerLabels(ctx, tok, owner, name, id)
	return mapErr(err)
}

// DeleteRunner implements app.GitHub (the client takes 404 as done).
func (a *Adapter) DeleteRunner(ctx context.Context, repo domain.Repository, id int64) error {
	tok, owner, name, err := a.token(ctx, repo)
	if err != nil {
		return err
	}
	return mapErr(a.API.DeleteRunner(ctx, tok, owner, name, id))
}
