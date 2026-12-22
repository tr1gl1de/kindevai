package app

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
)

// KIN-613: the GitHub App's side of youtrackcandidate.go. A new App or key is tested beside the App in use and takes over
// once GitHub accepts it. One thing is different: another App has its own installations, so an accepted one that would take
// repositories away waits for the Owner, who installs it there and tests again, uses it all the same or gives it up.

// The test has an adapter name of its own, as for YouTrack (AdapterYouTrackCandidate).
const (
	AdapterGitHubCandidate    = "github_candidate"
	TopicGitHubCandidateCheck = "github_candidate.check_app"
)

// GitHubCandidateStore keeps the App under test; every method runs on the caller's transaction.
type GitHubCandidateStore interface {
	GitHubCandidate(ctx context.Context) (domain.GitHubCandidate, error) // domain.ErrNotConfigured
	SaveGitHubCandidate(ctx context.Context, c domain.GitHubCandidate) error
	DeleteGitHubCandidate(ctx context.Context) error
}

// GitHubCandidateView is the new App as the Owner sees it.
type GitHubCandidateView struct {
	domain.GitHubCandidate
	WebhookSecret bool // a webhook secret waits with it
	Losing        []LosingRepository
}

// LosingRepository is a repository the App in use reaches and the new one does not, or not fully.
type LosingRepository struct {
	FullName string
	Project  string // "" for one that only GitHub Actions runners serve
	Reason   domain.AccessLoss
	Missing  []string // permissions, with domain.LossPermission
	New      bool     // found after the Owner agreed to the others
}

type appUse struct {
	domain.AppUse
	project string
}

// appUses lists the repositories the App in use reaches, or may reach as far as is known, by name.
func (s *GitHubService) appUses(ctx context.Context) ([]appUse, error) {
	repos, err := s.Store.AllRepositories(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing repositories: %w", err)
	}
	byName := map[string]*appUse{}
	for _, r := range repos {
		if r.OutOfReach() {
			continue
		}
		p, err := s.Projects.Lookup(ctx, r.ProjectID)
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return nil, fmt.Errorf("looking up the project of a repository: %w", err)
		}
		byName[strings.ToLower(r.FullName())] = &appUse{domain.AppUse{FullName: r.FullName(), InstallationID: r.GitHub.InstallationID, Agents: true}, p.Name}
	}
	if s.RunnerRepositories != nil {
		served, err := s.RunnerRepositories(ctx)
		if err != nil {
			return nil, fmt.Errorf("listing repositories with runners: %w", err)
		}
		for _, u := range served {
			if known := byName[strings.ToLower(u.FullName)]; known != nil {
				known.Runners = true
				if known.InstallationID == 0 {
					known.InstallationID = u.InstallationID
				}
				continue
			}
			byName[strings.ToLower(u.FullName)] = &appUse{AppUse: domain.AppUse{FullName: u.FullName, InstallationID: u.InstallationID, Runners: true}}
		}
	}
	out := make([]appUse, 0, len(byName))
	for _, u := range byName {
		out = append(out, *u)
	}
	slices.SortFunc(out, func(a, b appUse) int { return cmp.Compare(strings.ToLower(a.FullName), strings.ToLower(b.FullName)) })
	return out, nil
}

// losing compares the candidate with the App in use as things are now.
func (s *GitHubService) losing(ctx context.Context, current domain.GitHubApp, c domain.GitHubCandidate) ([]LosingRepository, error) {
	uses, err := s.appUses(ctx)
	if err != nil {
		return nil, err
	}
	var out []LosingRepository
	for _, u := range uses {
		if why, missing := c.Loss(current, u.AppUse); why != domain.LossNone {
			out = append(out, LosingRepository{FullName: u.FullName, Project: u.project, Reason: why, Missing: missing})
		}
	}
	return out, nil
}

// candidate loads the App under test, nil when there is none.
func (s *GitHubService) candidate(ctx context.Context) (*domain.GitHubCandidate, error) {
	c, err := s.Store.GitHubCandidate(ctx)
	if errors.Is(err, domain.ErrNotConfigured) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("loading github candidate: %w", err)
	}
	return &c, nil
}

func (s *GitHubService) candidateView(ctx context.Context, current domain.GitHubApp) (*GitHubCandidateView, error) {
	c, err := s.candidate(ctx)
	if err != nil || c == nil {
		return nil, err
	}
	v := &GitHubCandidateView{GitHubCandidate: c.At(s.Now())}
	hook, err := s.Vault.Meta(ctx, domain.SecretGitHubCandidateWebhookSecret)
	if err != nil {
		return nil, fmt.Errorf("loading webhook secret metadata: %w", err)
	}
	v.WebhookSecret = hook.Set
	if v.AcceptedAt != nil { // also while it is tested again
		if v.Losing, err = s.losing(ctx, current, v.GitHubCandidate); err != nil {
			return nil, err
		}
		for i, l := range v.Losing {
			v.Losing[i].New = v.Outdated() && !v.Consent.Covers(l.FullName, l.Reason, l.Missing)
		}
	}
	return v, nil
}

func (s *GitHubService) deleteCandidateSecrets(ctx context.Context) error {
	for _, name := range []domain.SecretName{domain.SecretGitHubCandidateKey, domain.SecretGitHubCandidateWebhookSecret} {
		if err := s.Vault.Delete(ctx, name); err != nil {
			return fmt.Errorf("deleting %s: %w", name, err)
		}
	}
	return nil
}

func (s *GitHubService) dropCandidate(ctx context.Context) error {
	if err := s.Store.DeleteGitHubCandidate(ctx); err != nil {
		return err
	}
	return s.deleteCandidateSecrets(ctx)
}

// settleCandidate reports whether a new App is being tested; a refused one is forgotten, a waiting one stays.
func (s *GitHubService) settleCandidate(ctx context.Context) (testing bool, err error) {
	c, err := s.candidate(ctx)
	if err != nil || c == nil {
		return false, err
	}
	switch c.At(s.Now()).State() {
	case domain.CandidateTesting:
		return true, nil
	case domain.CandidateRefused:
		return false, s.dropCandidate(ctx)
	}
	return false, nil
}

// putCandidate stores c with its credentials in place of an earlier one, whose secrets go and whose test is dropped.
func (s *GitHubService) putCandidate(ctx context.Context, c domain.GitHubCandidate, key, hook domain.Secret, by string) error {
	if err := s.deleteCandidateSecrets(ctx); err != nil {
		return err
	}
	if err := s.Vault.Put(ctx, domain.SecretGitHubCandidateKey, key, by); err != nil {
		return err
	}
	if !hook.IsZero() {
		if err := s.Vault.Put(ctx, domain.SecretGitHubCandidateWebhookSecret, hook, by); err != nil {
			return err
		}
	}
	return s.Store.SaveGitHubCandidate(ctx, c)
}

// stageCandidate stores a new App or key beside the one in use and queues its test, in the caller's transaction.
func (s *GitHubService) stageCandidate(ctx context.Context, c domain.GitHubCandidate, key, hook domain.Secret, by string) error {
	id := s.NewID()
	c.App.Check.Start(id, s.Now())
	if err := s.putCandidate(ctx, c, key, hook, by); err != nil {
		return err
	}
	return enqueueCheck(ctx, s.Outbox, AdapterGitHubCandidate, TopicGitHubCandidateCheck, githubCheckKey, id)
}

// stageManifestApp lets an App that GitHub just created wait while repositories work with the App in use: GitHub itself
// gave the key, so there is nothing to test, and it is installed nowhere yet. waits is false when nothing would be lost.
func (s *GitHubService) stageManifestApp(ctx context.Context, m domain.GitHubManifest, conv domain.AppConversion) (waits bool, err error) {
	current, err := s.Store.GitHubApp(ctx)
	if errors.Is(err, domain.ErrNotConfigured) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("loading github app: %w", err)
	}
	uses, err := s.appUses(ctx)
	if err != nil || len(uses) == 0 || !current.MayWork() {
		return false, err
	}
	now := s.Now()
	c := domain.GitHubCandidate{App: domain.NewGitHubApp(conv.AppID, now), ClearWebhook: conv.WebhookSecret.IsZero()}
	c.App.Slug, c.App.Installations = conv.Slug, []domain.InstallationState{}
	c.App.Check = domain.Check{Status: domain.CheckOK, ID: s.NewID(), Detail: conv.Slug, CheckedAt: &now}
	for _, u := range uses {
		c.Access = append(c.Access, domain.RepositoryAccess{FullName: u.FullName})
	}
	c.Wait(now)
	if err := s.putCandidate(ctx, c, conv.PrivateKey, conv.WebhookSecret, m.UserID); err != nil {
		return false, err
	}
	if err := s.record(ctx, auditapp.User(m.UserID, m.UserLogin), KindGitHubChangeRequested, "", githubSubject, map[string]string{
		"appId": strconv.FormatInt(conv.AppID, 10), "replacesAppId": strconv.FormatInt(current.AppID, 10), "via": "manifest",
		"flow": m.ID}); err != nil {
		return false, err
	}
	return true, s.finishManifest(ctx, m, "")
}

// candidateProbe is what a test of the candidate found.
type candidateProbe struct {
	result        domain.CheckResult
	installations []domain.InstallationState
	access        []domain.RepositoryAccess
}

// HandleGitHubCandidateCheck is the outbox handler of TopicGitHubCandidateCheck. An accepted App takes over unless
// repositories would lose access; a refused one leaves the App in use as it is and loses its key. A superseded or
// finished test is dropped.
func (s *GitHubService) HandleGitHubCandidateCheck(ctx context.Context, d messaging.Delivery) error {
	var p checkPayload
	if err := json.Unmarshal(d.Payload, &p); err != nil || p.CheckID == "" {
		return messaging.Permanent(errors.New("malformed app test payload"))
	}
	var creds AppCredentials
	var uses []appUse
	var left time.Duration // of the time the Owner was told
	// ID and key are read together: a key must never sign for the App of other settings.
	err := s.inTx(ctx, func(ctx context.Context) error {
		c, err := s.candidate(ctx)
		if err != nil || c == nil || c.App.Check.ID != p.CheckID || !c.App.Check.Running(s.Now()) {
			return err
		}
		current, err := s.Store.GitHubApp(ctx)
		if err != nil {
			return err
		}
		if current.AppID != c.App.AppID { // the same App reaches what it reached
			if uses, err = s.appUses(ctx); err != nil {
				return err
			}
		}
		left, creds.AppID = domain.CheckTimeout-s.Now().Sub(*c.App.Check.RequestedAt), c.App.AppID
		creds.PrivateKey, err = s.Vault.Credential(ctx, domain.SecretGitHubCandidateKey)
		return err
	})
	if err != nil {
		return err
	}
	found := candidateProbe{result: candidateTimeout}
	if left > 0 {
		probeCtx, cancel := context.WithTimeout(ctx, left)
		found = s.probeCandidate(probeCtx, creds, uses)
		cancel()
	}
	return s.finishCandidate(ctx, p.CheckID, found)
}

func (s *GitHubService) probeCandidate(ctx context.Context, creds AppCredentials, uses []appUse) candidateProbe {
	var out candidateProbe
	out.result, out.installations = s.checkApp(ctx, creds)
	if out.result = scrub(out.result); !out.result.OK {
		return out
	}
	for _, u := range uses {
		a := domain.RepositoryAccess{FullName: u.FullName}
		owner, name, _ := strings.Cut(u.FullName, "/")
		id, err := s.API.RepositoryInstallation(ctx, creds, owner, name)
		switch {
		case errors.Is(err, domain.ErrNotInstalled):
		case errors.Is(err, domain.ErrGitHubUnavailable), errors.Is(err, domain.ErrGitHubRateLimited):
			out.result = domain.CheckResult{Code: installationsCode(err)}
			return out
		case err != nil: // renamed, or refused for this repository alone
			a.Unknown = true
		default:
			i := slices.IndexFunc(out.installations, func(i domain.InstallationState) bool { return i.ID == id })
			if a.Unknown = i < 0; !a.Unknown {
				a.Installation = out.installations[i]
			}
		}
		out.access = append(out.access, a)
	}
	return out
}

// finishCandidate records the result of the test checkID, unless it is no longer the one awaited.
func (s *GitHubService) finishCandidate(ctx context.Context, checkID string, found candidateProbe) error {
	applied, used := false, false
	var check domain.Check
	err := s.inTx(ctx, func(ctx context.Context) error {
		c, err := s.candidate(ctx)
		if err != nil || c == nil {
			return err // disconnected or given up meanwhile
		}
		now := s.Now()
		if !c.Finish(checkID, found.result, now) {
			return nil // superseded or finished meanwhile
		}
		applied, check = true, c.App.Check
		details := map[string]string{"checkId": checkID, "status": string(check.Status), "code": check.Code,
			"appId": strconv.FormatInt(c.App.AppID, 10)}
		if check.Status != domain.CheckOK {
			if err := s.Store.SaveGitHubCandidate(ctx, *c); err != nil {
				return err
			}
			if c.At(now).State() == domain.CandidateRefused {
				if err := s.deleteCandidateSecrets(ctx); err != nil {
					return err
				}
			}
			return s.record(ctx, auditapp.System(), KindGitHubChecked, "", githubSubject, details)
		}
		c.App.Installations, c.Access = found.installations, found.access
		if domain.ValidAppSlug(check.Detail) {
			c.App.Slug = check.Detail
		}
		current, err := s.Store.GitHubApp(ctx)
		if err != nil {
			return err
		}
		losing, err := s.losing(ctx, current, *c)
		if err != nil {
			return err
		}
		more := c.Consent == nil // a loss the Owner did not agree to
		for _, l := range losing {
			more = more || !c.Consent.Covers(l.FullName, l.Reason, l.Missing)
		}
		if len(losing) > 0 && (more || c.Outdated()) {
			if !more {
				c.Consent = nil // nothing new is left to tell
			} else if c.Consent != nil {
				c.Consent.Outdated = true
			}
			c.Wait(now)
			err = s.Store.SaveGitHubCandidate(ctx, *c)
			auditapp.AddList(details, "losing", lostNames(losing))
		} else {
			used, err = true, s.useCandidate(ctx, current, *c, losing)
		}
		if err != nil {
			return err
		}
		return s.record(ctx, auditapp.System(), KindGitHubChecked, "", githubSubject, details)
	})
	if err != nil || !applied {
		return err
	}
	if used {
		s.appReplaced()
	}
	s.logger().Info("new github app settings tested", "check", checkID, "ok", check.Status == domain.CheckOK, "code", check.Code, "in_use", used)
	return nil
}

func lostNames(losing []LosingRepository) []string {
	out := make([]string, 0, len(losing))
	for _, l := range losing {
		out = append(out, l.FullName+" ("+string(l.Reason)+")")
	}
	return out
}

// useCandidate makes the accepted App the one in use, in the caller's transaction; call appReplaced after the commit.
// losing are the losses the Owner agreed to.
func (s *GitHubService) useCandidate(ctx context.Context, current domain.GitHubApp, c domain.GitHubCandidate, losing []LosingRepository) error {
	meta, err := s.Vault.Meta(ctx, domain.SecretGitHubCandidateKey)
	if err != nil {
		return err
	}
	key, err := s.Vault.Credential(ctx, domain.SecretGitHubCandidateKey)
	if err != nil {
		return err
	}
	if err := s.Vault.Put(ctx, domain.SecretGitHubAppPrivateKey, key, meta.UpdatedBy); err != nil {
		return err
	}
	hook, err := s.Vault.Credential(ctx, domain.SecretGitHubCandidateWebhookSecret)
	hookChanged := err == nil || c.ClearWebhook
	switch {
	case err == nil:
		err = s.Vault.Put(ctx, domain.SecretGitHubWebhookSecret, hook, meta.UpdatedBy)
	case !errors.Is(err, domain.ErrSecretNotSet):
	case c.ClearWebhook:
		err = s.Vault.Delete(ctx, domain.SecretGitHubWebhookSecret)
	default:
		err = nil
	}
	if err != nil {
		return err
	}
	a, sameApp := c.App, c.App.AppID == current.AppID
	a.UpdatedAt = s.Now()
	a.Replace(current)
	if sameApp {
		a.LastDeliveryAt, a.LastEvent = current.LastDeliveryAt, current.LastEvent
	}
	if err := s.Store.SaveGitHubApp(ctx, a); err != nil {
		return fmt.Errorf("saving github app: %w", err)
	}
	if err := s.dropCandidate(ctx); err != nil {
		return err
	}
	if sameApp {
		err = s.resyncRepositories(ctx, func(r domain.Repository) int64 { return r.GitHub.InstallationID })
	} else { // the test found them: work goes on before the repositories are read again
		err = s.moveRepositories(ctx, c.InstallationOn)
	}
	if err != nil {
		return err
	}
	if s.InstallationsRead != nil {
		if err := s.InstallationsRead(ctx); err != nil {
			return err
		}
	}
	details := map[string]string{"appId": strconv.FormatInt(a.AppID, 10), "replacedAppId": strconv.FormatInt(current.AppID, 10),
		"privateKeyChanged": "true", "webhookSecretChanged": strconv.FormatBool(hookChanged), "requestedBy": meta.UpdatedBy}
	if len(losing) > 0 && c.Consent != nil {
		details["acceptedBy"] = c.Consent.By
		auditapp.AddList(details, "losing", lostNames(losing))
	}
	return s.record(ctx, auditapp.System(), KindGitHubConfigured, "", githubSubject, details)
}

// appReplaced forgets what belongs to the App or key that was in use: the circuit its failures opened and the lists of
// repositories. Its installation tokens are never used again, they are cached by App and key. Call it after the commit.
func (s *GitHubService) appReplaced() {
	if s.API != nil {
		s.API.ForgetRepositories()
	}
	if s.Health != nil {
		s.Health.Success(AdapterGitHub)
	}
}

// waitingCandidate loads the App that waits for the Owner, also while it is tested again; domain.ErrCandidateChanged when
// none does.
func (s *GitHubService) waitingCandidate(ctx context.Context, appID int64) (domain.GitHubCandidate, error) {
	c, err := s.candidate(ctx)
	if err != nil {
		return domain.GitHubCandidate{}, err
	}
	if c == nil || c.App.AppID != appID || c.At(s.Now()).AcceptedAt == nil {
		return domain.GitHubCandidate{}, domain.ErrCandidateChanged
	}
	return c.At(s.Now()), nil
}

// retest starts another test of the waiting App, in the caller's transaction; one that runs is superseded.
func (s *GitHubService) retest(ctx context.Context, c domain.GitHubCandidate) (checkID string, err error) {
	id := s.NewID()
	c.App.Check.Start(id, s.Now())
	if err := s.Store.SaveGitHubCandidate(ctx, c); err != nil {
		return "", err
	}
	return id, enqueueCheck(ctx, s.Outbox, AdapterGitHubCandidate, TopicGitHubCandidateCheck, githubCheckKey, id)
}

// UseGitHubCandidate agrees to use the waiting App appID although repositories lose access (Owner only): the ones in
// accepted, as the Owner saw them. A page that shows less than is known is domain.ErrCandidateChanged. What is known may
// be a day old, so the App is tested first; finishCandidate puts it in use if nothing else would be lost.
func (s *GitHubService) UseGitHubCandidate(ctx context.Context, actor auth.Principal, appID int64, accepted []domain.AcceptedLoss) (GitHubView, error) {
	return s.changeCandidate(ctx, actor, func(ctx context.Context, current domain.GitHubApp) error {
		c, err := s.waitingCandidate(ctx, appID)
		if err != nil {
			return err
		}
		losing, err := s.losing(ctx, current, c)
		if err != nil {
			return err
		}
		c.Consent = &domain.Consent{By: actor.UserID}
		for _, l := range losing { // only what is known now, not whatever a request names
			i := slices.IndexFunc(accepted, func(a domain.AcceptedLoss) bool {
				return strings.EqualFold(a.FullName, l.FullName) && a.Reason == l.Reason && slices.Equal(a.Missing, l.Missing)
			})
			if i < 0 {
				return domain.ErrCandidateChanged
			}
			c.Consent.Losses = append(c.Consent.Losses, accepted[i])
		}
		id, err := s.retest(ctx, c)
		if err != nil {
			return err
		}
		details := map[string]string{"appId": strconv.FormatInt(appID, 10), "replacesAppId": strconv.FormatInt(current.AppID, 10), "checkId": id}
		auditapp.AddList(details, "losing", lostNames(losing))
		return s.record(ctx, auditapp.UserActor(actor), KindGitHubChangeRequested, "", githubSubject, details)
	})
}

// CheckGitHubCandidate tests the waiting App appID again (Owner only), e.g. after installing it: it takes over by itself
// once nothing would be lost. A test on its way goes on.
func (s *GitHubService) CheckGitHubCandidate(ctx context.Context, actor auth.Principal, appID int64) (GitHubView, error) {
	return s.changeCandidate(ctx, actor, func(ctx context.Context, _ domain.GitHubApp) error {
		c, err := s.waitingCandidate(ctx, appID)
		if err != nil || c.State() == domain.CandidateTesting {
			return err
		}
		id, err := s.retest(ctx, c)
		if err != nil {
			return err
		}
		return s.record(ctx, auditapp.UserActor(actor), KindGitHubCheckRequested, "", githubSubject,
			map[string]string{"checkId": id, "appId": strconv.FormatInt(appID, 10)})
	})
}

// DiscardGitHubCandidate gives the waiting App appID up and deletes its key (Owner only); the App in use stays.
func (s *GitHubService) DiscardGitHubCandidate(ctx context.Context, actor auth.Principal, appID int64) (GitHubView, error) {
	return s.changeCandidate(ctx, actor, func(ctx context.Context, _ domain.GitHubApp) error {
		if _, err := s.waitingCandidate(ctx, appID); err != nil {
			return err
		}
		if err := s.dropCandidate(ctx); err != nil {
			return err
		}
		return s.record(ctx, auditapp.UserActor(actor), KindGitHubChangeDiscarded, "", githubSubject,
			map[string]string{"appId": strconv.FormatInt(appID, 10)})
	})
}

func (s *GitHubService) changeCandidate(ctx context.Context, actor auth.Principal, change func(ctx context.Context, current domain.GitHubApp) error) (GitHubView, error) {
	if err := ownerOnly(actor); err != nil {
		return GitHubView{}, err
	}
	var view *GitHubView
	err := s.inTx(ctx, func(ctx context.Context) error {
		current, err := s.Store.GitHubApp(ctx)
		if err != nil {
			return err
		}
		if err := change(ctx, current); err != nil {
			return err
		}
		view, err = s.view(ctx)
		return err
	})
	if err != nil {
		return GitHubView{}, err
	}
	return *view, nil
}

// ExpireGitHubCandidate ends a test or a wait whose time is over, wherever its message is: the key does not wait for it.
// An App that still waits is tested again every domain.CandidateRecheck.
func (s *GitHubService) ExpireGitHubCandidate(ctx context.Context) error {
	now := s.Now()
	if c, err := s.candidate(ctx); err != nil || c == nil || !c.Overdue(now) && !c.RecheckDue(now) {
		return err // most of the time: no write transaction
	}
	return s.inTx(ctx, func(ctx context.Context) error {
		c, err := s.candidate(ctx)
		if err != nil || c == nil {
			return err
		}
		if !c.Overdue(now) {
			if c.RecheckDue(now) {
				_, err = s.retest(ctx, *c)
			}
			return err
		}
		ended := c.At(s.Now())
		if err := s.Store.SaveGitHubCandidate(ctx, ended); err != nil {
			return err
		}
		if ended.State() == domain.CandidateRefused {
			if err := s.deleteCandidateSecrets(ctx); err != nil {
				return err
			}
		}
		return s.record(ctx, auditapp.System(), KindGitHubChecked, "", githubSubject, map[string]string{"checkId": ended.App.Check.ID,
			"status": string(ended.App.Check.Status), "code": ended.App.Check.Code, "appId": strconv.FormatInt(ended.App.AppID, 10)})
	})
}

// RunCandidateExpiry ends overdue tests and waits of new GitHub App settings until ctx ends.
func (s *GitHubService) RunCandidateExpiry(ctx context.Context) {
	runCandidateExpiry(ctx, s.logger(), "github", s.ExpireGitHubCandidate)
}
