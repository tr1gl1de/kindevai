package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
)

// One-click GitHub App (KIN-280, GitHub's App manifest flow): StartManifest opens a flow after a step-up, LeaveForGitHub
// gives the server's hand-over page its manifest and a fresh single-use state, ReturnFromGitHub takes the code back,
// HandleManifestExchange (outbox) trades it for the App's credentials, which go straight into the vault.

// Audit event kinds of the manifest flow; a connected App is KindGitHubConfigured with via=manifest.
const (
	KindGitHubManifestStarted  = "integration.github_manifest_started"
	KindGitHubManifestRejected = "integration.github_manifest_rejected"
	KindGitHubManifestFailed   = "integration.github_manifest_failed"
)

// TopicManifestExchange exchanges the code of a manifest flow.
const TopicManifestExchange = "github.exchange_manifest"

// Storing the App after a successful exchange is tried again this often, waiting 50, 100, 200, ... ms in between.
const (
	connectRetries   = 5
	connectRetryWait = 50 * time.Millisecond
)

// GitHubWebURL is where App manifests are sent.
const GitHubWebURL = "https://github.com"

// ManifestStore keeps the installation's one manifest flow. Every method runs on the caller's transaction (db.Conn).
type ManifestStore interface {
	GitHubManifest(ctx context.Context) (domain.GitHubManifest, error) // domain.ErrNotFound
	SaveGitHubManifest(ctx context.Context, m domain.GitHubManifest) error
	DeleteGitHubManifest(ctx context.Context) error
}

// ManifestConfig enables the manifest flow.
type ManifestConfig struct {
	Store ManifestStore
	// WebURL is GitHub's web address (GitHubWebURL); "" turns the flow off, Reason says why ("enterprise", "demo").
	WebURL string
	Reason string
	// PublicOrigin is the panel's public address for webhooks, "" when GitHub cannot reach the panel.
	PublicOrigin string
	NewState     func() string // at least 128 bits of randomness
}

// ManifestView is the one-click way as the Owner sees it.
type ManifestView struct {
	Available bool
	Reason    string
	Webhook   bool                   // the App can have a webhook
	Flow      *domain.GitHubManifest // the last flow, nil when there is none
}

// StartManifestInput are the Owner's choices; ReplaceAppID names the connected App they agreed to replace.
type StartManifestInput struct {
	domain.ManifestOptions
	ReplaceAppID int64
	Origin, Host string // the request's Origin and Host headers
	SessionHash  []byte
}

// ManifestHandover is what the hand-over page posts to GitHub.
type ManifestHandover struct {
	Action   string
	Manifest string // JSON
}

func (s *GitHubService) manifestReady() bool {
	return s.Manifests.Store != nil && s.Manifests.WebURL != "" && s.Manifests.NewState != nil
}

func (s *GitHubService) manifestView(ctx context.Context) (ManifestView, error) {
	v := ManifestView{Available: s.manifestReady(), Reason: s.Manifests.Reason, Webhook: s.Manifests.PublicOrigin != ""}
	if s.Manifests.Store == nil {
		return v, nil
	}
	m, err := s.Manifests.Store.GitHubManifest(ctx)
	if errors.Is(err, domain.ErrNotFound) {
		return v, nil
	}
	if err != nil {
		return v, fmt.Errorf("loading github manifest: %w", err)
	}
	m = m.At(s.Now())
	v.Flow = &m
	return v, nil
}

// Manifest returns the state of the one-click way (Owner only).
func (s *GitHubService) Manifest(ctx context.Context, actor auth.Principal) (ManifestView, error) {
	if err := ownerOnly(actor); err != nil {
		return ManifestView{}, err
	}
	return s.manifestView(ctx)
}

// CheckManifestStart refuses a start that cannot succeed, so it does not use up a step-up grant. StartManifest checks
// the same again.
func (s *GitHubService) CheckManifestStart(ctx context.Context, actor auth.Principal, in StartManifestInput) error {
	_, err := s.newManifest(ctx, actor, in)
	return err
}

func (s *GitHubService) newManifest(ctx context.Context, actor auth.Principal, in StartManifestInput) (domain.GitHubManifest, error) {
	none := domain.GitHubManifest{}
	if err := ownerOnly(actor); err != nil {
		return none, err
	}
	if !s.manifestReady() {
		return none, domain.ErrManifestUnavailable
	}
	origin, err := domain.ReturnOrigin(in.Origin, in.Host)
	if err != nil {
		return none, err
	}
	if len(in.SessionHash) == 0 {
		return none, domain.ErrForbidden
	}
	last, err := s.Manifests.Store.GitHubManifest(ctx)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return none, fmt.Errorf("loading github manifest: %w", err)
	}
	if err == nil && last.Busy(s.Now()) {
		return none, domain.ErrManifestBusy
	}
	current, err := s.connectedAppID(ctx)
	if err != nil {
		return none, err
	}
	if current != in.ReplaceAppID {
		return none, domain.ErrAppConnected
	}
	o := in.ManifestOptions
	o.Webhook = o.Webhook && s.Manifests.PublicOrigin != ""
	m, err := domain.NewGitHubManifest(s.NewID(), actor.UserID, in.SessionHash, o, origin, current, s.Now())
	m.UserLogin = actor.Login
	return m, err
}

// connectedAppID is the connected App's ID, 0 when there is none.
func (s *GitHubService) connectedAppID(ctx context.Context) (int64, error) {
	a, err := s.Store.GitHubApp(ctx)
	if errors.Is(err, domain.ErrNotConfigured) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("loading github app: %w", err)
	}
	return a.AppID, nil
}

// StartManifest opens a flow (Owner only, after a step-up); it supersedes one the Owner did not finish.
func (s *GitHubService) StartManifest(ctx context.Context, actor auth.Principal, in StartManifestInput) (domain.GitHubManifest, error) {
	var m domain.GitHubManifest
	err := s.inTx(ctx, func(ctx context.Context) error {
		var err error
		if m, err = s.newManifest(ctx, actor, in); err != nil {
			return err
		}
		// The code of a superseded, overdue exchange is of no use any more.
		if err := s.Vault.Delete(ctx, domain.SecretGitHubManifestCode); err != nil {
			return err
		}
		if err := s.Manifests.Store.SaveGitHubManifest(ctx, m); err != nil {
			return err
		}
		return s.record(ctx, auditapp.UserActor(actor), KindGitHubManifestStarted, "", githubSubject, map[string]string{
			"flow": m.ID, "organization": m.Organization, "administration": strconv.FormatBool(m.Administration),
			"webhook": strconv.FormatBool(m.Webhook), "replacesAppId": strconv.FormatInt(m.ReplacesAppID, 10)})
	})
	return m, err
}

// LeaveForGitHub gives the hand-over page of flow id what to post to GitHub, with a fresh state (Owner only, the
// session that started the flow). domain.ErrManifestState when the flow is not open in this session.
func (s *GitHubService) LeaveForGitHub(ctx context.Context, actor auth.Principal, sessionHash []byte, id string) (ManifestHandover, error) {
	if err := ownerOnly(actor); err != nil {
		return ManifestHandover{}, err
	}
	if !s.manifestReady() {
		return ManifestHandover{}, domain.ErrManifestUnavailable
	}
	var out ManifestHandover
	err := s.inTx(ctx, func(ctx context.Context) error {
		m, err := s.Manifests.Store.GitHubManifest(ctx)
		if errors.Is(err, domain.ErrNotFound) || err == nil && m.ID != id {
			return domain.ErrManifestState
		}
		if err != nil {
			return fmt.Errorf("loading github manifest: %w", err)
		}
		state := s.Manifests.NewState()
		if err := m.Leave(actor.UserID, sessionHash, state, s.Now()); err != nil {
			return err
		}
		b, err := json.Marshal(m.Manifest(s.Manifests.PublicOrigin))
		if err != nil {
			return fmt.Errorf("encoding manifest: %w", err)
		}
		out = ManifestHandover{Action: m.ManifestURL(s.Manifests.WebURL, state), Manifest: string(b)}
		return s.Manifests.Store.SaveGitHubManifest(ctx, m)
	})
	return out, err
}

type exchangePayload struct {
	FlowID string `json:"flowId"`
}

// ReturnFromGitHub takes the code GitHub sent the Owner back with (Owner only). The state must be the one given out
// last, unused, in the same session; the code is encrypted and exchanged through the outbox.
func (s *GitHubService) ReturnFromGitHub(ctx context.Context, actor auth.Principal, sessionHash []byte, code, state string) (ManifestView, error) {
	if err := ownerOnly(actor); err != nil {
		return ManifestView{}, err
	}
	if !s.manifestReady() {
		return ManifestView{}, domain.ErrManifestUnavailable
	}
	secret, err := domain.NewManifestCode(code)
	if err != nil {
		return ManifestView{}, err
	}
	var view ManifestView
	err = s.inTx(ctx, func(ctx context.Context) error {
		m, err := s.Manifests.Store.GitHubManifest(ctx)
		if errors.Is(err, domain.ErrNotFound) {
			return domain.ErrManifestState
		}
		if err != nil {
			return fmt.Errorf("loading github manifest: %w", err)
		}
		if err := m.Return(actor.UserID, sessionHash, state, s.Now()); err != nil {
			return err
		}
		if err := s.Vault.Put(ctx, domain.SecretGitHubManifestCode, secret, actor.UserID); err != nil {
			return err
		}
		if err := s.Manifests.Store.SaveGitHubManifest(ctx, m); err != nil {
			return err
		}
		payload, err := json.Marshal(exchangePayload{FlowID: m.ID})
		if err != nil {
			return fmt.Errorf("encoding exchange: %w", err)
		}
		if err := s.Outbox.Enqueue(ctx, messaging.Message{Adapter: AdapterGitHub, Topic: TopicManifestExchange,
			Key: "github-manifest/" + m.ID, Payload: payload}); err != nil {
			return fmt.Errorf("enqueueing manifest exchange: %w", err)
		}
		view, err = s.manifestView(ctx)
		return err
	})
	if errors.Is(err, domain.ErrManifestState) {
		s.logger().Warn("github manifest return refused", "by", actor.UserID)
		if aerr := s.inTx(ctx, func(ctx context.Context) error {
			return s.record(ctx, auditapp.UserActor(actor), KindGitHubManifestRejected, "", githubSubject, nil)
		}); aerr != nil {
			return ManifestView{}, aerr
		}
	}
	return view, err
}

// CancelManifest forgets the last flow (Owner only): a late return is refused. A running exchange cannot be cancelled.
func (s *GitHubService) CancelManifest(ctx context.Context, actor auth.Principal) error {
	if err := ownerOnly(actor); err != nil {
		return err
	}
	if s.Manifests.Store == nil {
		return nil
	}
	return s.inTx(ctx, func(ctx context.Context) error {
		m, err := s.Manifests.Store.GitHubManifest(ctx)
		if errors.Is(err, domain.ErrNotFound) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("loading github manifest: %w", err)
		}
		if m.Busy(s.Now()) {
			return domain.ErrManifestBusy
		}
		if err := s.Vault.Delete(ctx, domain.SecretGitHubManifestCode); err != nil {
			return err
		}
		return s.Manifests.Store.DeleteGitHubManifest(ctx)
	})
}

// exchanging loads flow id while its exchange is wanted; ok is false for a superseded or finished one.
func (s *GitHubService) exchanging(ctx context.Context, id string) (m domain.GitHubManifest, ok bool, err error) {
	m, err = s.Manifests.Store.GitHubManifest(ctx)
	if errors.Is(err, domain.ErrNotFound) {
		return m, false, nil
	}
	if err != nil {
		return m, false, fmt.Errorf("loading github manifest: %w", err)
	}
	return m, m.ID == id && m.Status == domain.ManifestExchanging, nil
}

// HandleManifestExchange is the outbox handler of TopicManifestExchange. An outage is retried while the code can still
// be valid; everything else ends the flow with a code the Owner can act on.
func (s *GitHubService) HandleManifestExchange(ctx context.Context, d messaging.Delivery) error {
	var p exchangePayload
	if err := json.Unmarshal(d.Payload, &p); err != nil || p.FlowID == "" {
		return messaging.Permanent(errors.New("malformed manifest exchange payload"))
	}
	m, ok, err := s.exchanging(ctx, p.FlowID)
	if err != nil || !ok {
		return err
	}
	if m.At(s.Now()).Status != domain.ManifestExchanging { // overdue: the Owner was told it failed
		return s.failManifest(ctx, p.FlowID, domain.ManifestUnreachable)
	}
	code, err := s.Vault.Credential(ctx, domain.SecretGitHubManifestCode)
	if errors.Is(err, domain.ErrSecretNotSet) {
		return s.failManifest(ctx, p.FlowID, domain.ManifestCodeRefused)
	}
	if err != nil {
		return err
	}
	conv, err := s.API.ConvertManifest(ctx, code)
	switch {
	case errors.Is(err, domain.ErrGitHubUnavailable), errors.Is(err, domain.ErrGitHubRateLimited):
		return fmt.Errorf("exchanging the manifest code: %w", err)
	case errors.Is(err, domain.ErrGitHubNotFound), errors.Is(err, domain.ErrGitHubUnprocessable):
		return s.failManifest(ctx, p.FlowID, domain.ManifestCodeRefused)
	case err != nil:
		return s.failManifest(ctx, p.FlowID, domain.ManifestBadAnswer)
	}
	// The code is used up and GitHub never shows the key again: a busy database must not lose the App.
	for attempt := 0; ; attempt++ {
		if err = s.connectManifestApp(ctx, p.FlowID, conv); err == nil || attempt >= connectRetries {
			return err
		}
		s.logger().Warn("storing the new github app failed", "flow", p.FlowID, "attempt", attempt+1, "err", err)
		select {
		case <-ctx.Done():
			return err
		case <-time.After(connectRetryWait << attempt):
		}
	}
}

// ManifestExchangeDead is the dead-letter hook of TopicManifestExchange: the flow fails instead of waiting for ever.
func (s *GitHubService) ManifestExchangeDead(ctx context.Context, d messaging.Delivery, _ error) error {
	var p exchangePayload
	if err := json.Unmarshal(d.Payload, &p); err != nil || p.FlowID == "" {
		return nil
	}
	return s.failManifest(ctx, p.FlowID, domain.ManifestUnreachable)
}

// failManifest ends flow id with a failure code and deletes its temporary code; a superseded or finished flow is left
// alone.
func (s *GitHubService) failManifest(ctx context.Context, id, code string) error {
	return s.inTx(ctx, func(ctx context.Context) error {
		m, ok, err := s.exchanging(ctx, id)
		if err != nil || !ok {
			return err
		}
		return s.finishManifest(ctx, m, code)
	})
}

func (s *GitHubService) finishManifest(ctx context.Context, m domain.GitHubManifest, code string) error {
	m.Finish(code)
	if err := s.Vault.Delete(ctx, domain.SecretGitHubManifestCode); err != nil {
		return err
	}
	if err := s.Manifests.Store.SaveGitHubManifest(ctx, m); err != nil {
		return err
	}
	if code == "" {
		return nil
	}
	s.logger().Warn("github app manifest failed", "flow", m.ID, "code", code)
	return s.record(ctx, auditapp.System(), KindGitHubManifestFailed, "", githubSubject, map[string]string{"flow": m.ID, "code": code})
}

// connectManifestApp stores the new App and its credentials, replacing only the App the Owner agreed to replace, then
// tests it and re-reads every registered repository. While repositories work with the App in use, the new one, which is
// installed nowhere yet, only waits (stageManifestApp). An answer that arrives just after the deadline still counts: the App
// exists on GitHub and its key cannot be fetched again.
func (s *GitHubService) connectManifestApp(ctx context.Context, id string, conv domain.AppConversion) error {
	return s.inTx(ctx, func(ctx context.Context) error {
		m, ok, err := s.exchanging(ctx, id)
		if err != nil || !ok {
			return err
		}
		current, err := s.connectedAppID(ctx)
		if err != nil {
			return err
		}
		if current != m.ReplacesAppID {
			return s.finishManifest(ctx, m, domain.ManifestAppChanged)
		}
		if waits, err := s.stageManifestApp(ctx, m, conv); err != nil || waits {
			return err
		}
		if err := s.Vault.Put(ctx, domain.SecretGitHubAppPrivateKey, conv.PrivateKey, m.UserID); err != nil {
			return err
		}
		if conv.WebhookSecret.IsZero() { // never keep the replaced App's secret
			err = s.Vault.Delete(ctx, domain.SecretGitHubWebhookSecret)
		} else {
			err = s.Vault.Put(ctx, domain.SecretGitHubWebhookSecret, conv.WebhookSecret, m.UserID)
		}
		if err != nil {
			return err
		}
		a := domain.NewGitHubApp(conv.AppID, s.Now())
		a.Slug = conv.Slug
		if old, err := s.Store.GitHubApp(ctx); err == nil {
			a.Replace(old)
		} else if !errors.Is(err, domain.ErrNotConfigured) {
			return fmt.Errorf("loading github app: %w", err)
		}
		if err := s.startCheck(ctx, &a); err != nil {
			return err
		}
		if err := s.dropCandidate(ctx); err != nil {
			return err
		}
		if err := s.moveRepositories(ctx, unknownInstallation); err != nil {
			return err
		}
		if err := s.record(ctx, auditapp.System(), KindGitHubConfigured, "", githubSubject, map[string]string{
			"appId": strconv.FormatInt(conv.AppID, 10), "via": "manifest", "flow": m.ID, "startedBy": m.UserID,
			"replacedAppId": strconv.FormatInt(m.ReplacesAppID, 10), "privateKeyChanged": "true",
			"webhookSecretChanged": "true"}); err != nil {
			return err
		}
		return s.finishManifest(ctx, m, "")
	})
}
