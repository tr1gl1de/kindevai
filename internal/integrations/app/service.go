// Package app holds the integrations use cases: the Owner configures the installation's YouTrack connection (its
// token kept in the encrypted Vault), tests it asynchronously through the outbox, binds projects to YouTrack
// projects and keeps each project's repository registry (KIN-26). Later adapters read settings and credentials
// through the ports YouTrackSettings, YouTrackProjectOf, RepositoriesOf and Credentials.
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/platform/redact"
)

// Audit event kinds. Credentials never appear in events; a changed token is recorded as tokenChanged=true.
const (
	KindYouTrackConfigured      = "integration.youtrack_configured"
	KindYouTrackDisconnected    = "integration.youtrack_disconnected"
	KindYouTrackChangeRequested = "integration.youtrack_change_requested" // new settings are tested before they are used (KIN-589)
	KindYouTrackTokenRejected   = "integration.youtrack_token_rejected"   // the value was the saver's own password (KIN-388)
	KindYouTrackCheckRequested  = "integration.youtrack_check_requested"
	KindYouTrackChecked         = "integration.youtrack_checked"
	KindYouTrackProjectBound    = "integration.youtrack_project_bound"
	KindYouTrackProjectUnbound  = "integration.youtrack_project_unbound"
	KindYouTrackBoardAccess     = "integration.youtrack_board_access" // who sees the YouTrack board (KIN-377)
	KindRepositoryAdded         = "integration.repository_added"
	KindRepositoryUpdated       = "integration.repository_updated"
	KindRepositoryRemoved       = "integration.repository_removed"
)

// Outbox adapter and topic of the connection test.
const (
	AdapterYouTrack    = "youtrack"
	TopicYouTrackCheck = "youtrack.check_connection"
)

// Store keeps the integration settings. Every method runs on the caller's transaction (db.Conn).
type Store interface {
	YouTrack(ctx context.Context) (domain.YouTrackConnection, error) // domain.ErrNotConfigured
	SaveYouTrack(ctx context.Context, c domain.YouTrackConnection) error
	DeleteYouTrack(ctx context.Context) error
	YouTrackCandidateStore

	ProjectYouTrack(ctx context.Context, projectID string) (string, error) // "" when unbound
	// SetProjectYouTrack binds the project ("" unbinds); domain.ErrShortNameTaken if another project has it. Another short
	// name drops the copy of the issues and closes the board to all but the Owner (KIN-377).
	SetProjectYouTrack(ctx context.Context, projectID, shortName string, at time.Time) error
	// BoardAccess returns who sees the project's board; domain.ErrNotFound when unbound.
	BoardAccess(ctx context.Context, projectID string) (domain.BoardAccess, error)
	// SetBoardAccess says who sees the project's board; domain.ErrNotFound when unbound.
	SetBoardAccess(ctx context.Context, projectID string, a domain.BoardAccess, at time.Time) error
	// ClearBoards removes every copy of YouTrack issues: they were read by another user or from another server.
	ClearBoards(ctx context.Context) error

	Repositories(ctx context.Context, projectID string) ([]domain.Repository, error)
	Repository(ctx context.Context, projectID, id string) (domain.Repository, error) // domain.ErrNotFound
	CreateRepository(ctx context.Context, r domain.Repository) error                 // domain.ErrRepositoryExists
	SaveRepository(ctx context.Context, r domain.Repository) error
	DeleteRepository(ctx context.Context, projectID, id string) error // domain.ErrNotFound
	// ClearMainRepository leaves the project without a main repository (there is at most one).
	ClearMainRepository(ctx context.Context, projectID string) error

	YouTrackProjectStore
	ReadAccessStore
}

// TxRunner runs fn in one database transaction; repositories called with fn's ctx join it.
type TxRunner interface {
	InTx(ctx context.Context, fn func(ctx context.Context) error) error
}

// AuditLog is the audit context's API; Record joins the caller's transaction.
type AuditLog interface {
	Record(ctx context.Context, e auditapp.Entry) error
}

// Outbox stores outgoing messages in the caller's transaction (messaging.Outbox).
type Outbox interface {
	Enqueue(ctx context.Context, m messaging.Message) error
}

// ProjectRef is how the integrations context sees a project (owned by the projects context).
type ProjectRef struct {
	ID   string
	Name string
}

// Projects is the projects context's API as integrations need it.
type Projects interface {
	Lookup(ctx context.Context, projectID string) (ProjectRef, error) // domain.ErrNotFound if missing
}

// Trackers is the tracker context's API as integrations need it: which tracker a project uses (KIN-248, RFC KB
// KIN-A-34 §3.3 and §9).
type Trackers interface {
	// UsesYouTrack: false while the project uses the built-in board.
	UsesYouTrack(ctx context.Context, projectID string) (bool, error)
	// UseYouTrack makes YouTrack the project's tracker; domain.ErrActiveTasks while agent tasks are active.
	UseYouTrack(ctx context.Context, actor auth.Principal, projectID string) error
	// CheckUseYouTrack answers UseYouTrack's refusals without switching (KIN-452: they come before the step-up).
	CheckUseYouTrack(ctx context.Context, actor auth.Principal, projectID string) error
}

// YouTrackProbe tests a YouTrack connection. It reports failures as a result with a stable code and a short
// detail that must not contain the token or a response body.
type YouTrackProbe interface {
	Probe(ctx context.Context, baseURL string, token domain.Secret) domain.CheckResult
}

// PasswordMatcher answers whether a candidate equals the user's own password (KIN-388). It is implemented by the
// identity context with its Argon2id hasher (the shared concurrency cap bounds the cost); an account without a
// password never matches. The candidate is never logged or stored.
type PasswordMatcher interface {
	Matches(ctx context.Context, userID, candidate string) (bool, error)
}

// youTrackShaped reports a permanent YouTrack token ("perm:" in older servers, "perm-" in newer ones, the prefixes
// internal/platform/redact also treats as tokens): such a value is never compared with the password, so ordinary
// saves spend no attempts and no Argon2 work.
func youTrackShaped(t string) bool {
	l := strings.ToLower(t)
	return strings.HasPrefix(l, "perm:") || strings.HasPrefix(l, "perm-")
}

// Service implements the integrations use cases.
type Service struct {
	// Passwords rejects a token that equals the saver's own password (KIN-388); nil turns the check off.
	Passwords PasswordMatcher
	Vault     *Vault
	Store     Store
	Projects  Projects
	Tx        TxRunner
	Audit     AuditLog
	Outbox    Outbox
	Probe     YouTrackProbe
	// Health is what the outbox knows about the YouTrack server; new settings start without the old server's failures.
	// nil: nothing is tracked.
	Health AdapterHealth
	// YouTrackLister reads the projects the token can see (KIN-321).
	YouTrackLister YouTrackProjectSource
	Now            func() time.Time
	NewID          func() string
	Logger         *slog.Logger
	// RepositoryAdded runs inside the transaction that registers a repository (GitHubService.RepositoryAdded reads
	// it from GitHub); nil does nothing.
	RepositoryAdded func(ctx context.Context, r domain.Repository) error
	// Trackers: nil means every linked project uses YouTrack.
	Trackers Trackers
	// ReadRunners lists the runners that work for a project (KIN-329); nil: none is shown.
	ReadRunners func(ctx context.Context, projectID string) ([]ReadAccessRunner, error)
	// ForgetReads tells the runners to delete what they keep of the project's repositories for reading (repository "": of all
	// of them; KIN-345), inside the transaction that takes the access away; nil does nothing.
	ForgetReads func(ctx context.Context, projectID, repository string) error
}

// usesYouTrack reports whether the project's tracker is YouTrack.
func (s *Service) usesYouTrack(ctx context.Context, projectID string) (bool, error) {
	if s.Trackers == nil {
		return true, nil
	}
	return s.Trackers.UsesYouTrack(ctx, projectID)
}

// YouTrackView is the connection as the Owner sees it: the token only as metadata.
type YouTrackView struct {
	Connection domain.YouTrackConnection
	Token      domain.SecretMeta
	// Candidate are new settings that YouTrack has not accepted (yet); nil when there are none. The connection is in use
	// until then.
	Candidate *domain.YouTrackConnection
	// Projects are linked to a YouTrack project: a change of the connection touches them.
	Projects []YouTrackLinkedProject
}

// YouTrackSettings is what the YouTrack adapter (KIN-27) needs to call the API.
type YouTrackSettings struct {
	BaseURL string
	Token   domain.Secret
}

// ProjectIntegrations are a project's integration settings.
type ProjectIntegrations struct {
	Project         ProjectRef
	YouTrackProject string // "" when unbound
	// YouTrackLink is what the list of YouTrack's projects says about it; "" when unbound.
	YouTrackLink domain.LinkVerdict
	BoardAccess  domain.BoardAccess // who sees the issues on the board (KIN-377); "" when unbound
	Repositories []domain.Repository
}

// RepositoryInput registers a repository; an empty IntegrationBranch means "dev".
type RepositoryInput struct {
	Owner             string
	Name              string
	IntegrationBranch string
	Role              string
}

// RepositoryChange is what the Owner changes about a repository; nil keeps a value.
type RepositoryChange struct {
	IntegrationBranch string
	TestCommand       *string
	Role              *string
	Description       *string
	Main              *bool
}

var errNotConfigured = errors.New("integrations: audit log, outbox or transactions not configured")

func (s *Service) logger() *slog.Logger {
	if s.Logger == nil {
		return slog.New(slog.DiscardHandler)
	}
	return s.Logger
}

// CheckOwner refuses everyone but the Owner, who alone changes integrations, their secrets and repositories. Handlers
// call it before a step-up (KIN-441), so a member gets the plain refusal and never a confirmation prompt.
func CheckOwner(p auth.Principal) error { return ownerOnly(p) }

func ownerOnly(p auth.Principal) error {
	if !p.Owner {
		return domain.ErrForbidden
	}
	return nil
}

// inTx runs fn in one transaction; a wiring mistake must not silently drop the audit record.
func (s *Service) inTx(ctx context.Context, fn func(ctx context.Context) error) error {
	if s.Audit == nil || s.Tx == nil || s.Outbox == nil {
		return errNotConfigured
	}
	return s.Tx.InTx(ctx, fn)
}

func (s *Service) record(ctx context.Context, actor auditapp.Actor, kind, projectID, subject string, details map[string]string) error {
	return s.Audit.Record(ctx, auditapp.Entry{Actor: actor, Kind: kind, ProjectID: projectID, Subject: subject, Details: details})
}

const youtrackSubject = "integration:youtrack"

func (s *Service) youtrackView(ctx context.Context) (*YouTrackView, error) {
	c, err := s.Store.YouTrack(ctx)
	if errors.Is(err, domain.ErrNotConfigured) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("loading youtrack connection: %w", err)
	}
	meta, err := s.Vault.Meta(ctx, domain.SecretYouTrackToken)
	if err != nil {
		return nil, fmt.Errorf("loading youtrack token metadata: %w", err)
	}
	c.Check = c.CheckAt(s.Now())
	v := &YouTrackView{Connection: c, Token: meta}
	if v.Candidate, err = s.shownCandidate(ctx); err != nil {
		return nil, err
	}
	if v.Projects, err = s.linkedProjects(ctx); err != nil {
		return nil, err
	}
	return v, nil
}

// YouTrack returns the connection (Owner only); nil when none is configured.
func (s *Service) YouTrack(ctx context.Context, actor auth.Principal) (*YouTrackView, error) {
	if err := ownerOnly(actor); err != nil {
		return nil, err
	}
	return s.youtrackView(ctx)
}

// CheckConfigureYouTrack refuses a YouTrack configuration before a step-up (KIN-441): not the Owner, a bad URL or
// token. Whether a token is required for the stored connection is checked by ConfigureYouTrack.
func (s *Service) CheckConfigureYouTrack(actor auth.Principal, baseURL, token string) error {
	_, _, err := parseYouTrack(actor, baseURL, token)
	return err
}

func parseYouTrack(actor auth.Principal, baseURL, token string) (string, domain.Secret, error) {
	if err := ownerOnly(actor); err != nil {
		return "", domain.Secret{}, err
	}
	u, err := domain.NewBaseURL(baseURL)
	if err != nil {
		return "", domain.Secret{}, err
	}
	var tok domain.Secret
	if token != "" {
		if tok, err = domain.NewYouTrackToken(token); err != nil {
			return "", domain.Secret{}, err
		}
	}
	return u, tok, nil
}

// CheckDisconnectYouTrack refuses disconnecting YouTrack before a step-up (KIN-441): not the Owner, or nothing to
// disconnect (domain.ErrNotConfigured).
func (s *Service) CheckDisconnectYouTrack(ctx context.Context, actor auth.Principal) error {
	if err := ownerOnly(actor); err != nil {
		return err
	}
	_, err := s.Store.YouTrack(ctx)
	return err
}

// checksPassword reports whether saving token is compared with the saver's password. The rate limit lives in the
// PasswordMatcher the service is given (LimitedPasswordMatcher), so every caller of ConfigureYouTrack is limited.
func (s *Service) checksPassword(token string) bool {
	t := strings.TrimSpace(token)
	return s.Passwords != nil && t != "" && !youTrackShaped(t)
}

// rejectOwnPassword refuses a token equal to the actor's password, before any write or request to YouTrack. The
// value is compared as sent and trimmed; neither it nor the outcome of a non-match is logged or audited.
func (s *Service) rejectOwnPassword(ctx context.Context, actor auth.Principal, token string) error {
	if !s.checksPassword(token) {
		return nil
	}
	candidates := []string{token}
	if t := strings.TrimSpace(token); t != token {
		candidates = append(candidates, t)
	}
	for _, c := range candidates {
		ok, err := s.Passwords.Matches(ctx, actor.UserID, c)
		if err != nil {
			return fmt.Errorf("checking token against password: %w", err)
		}
		if !ok {
			continue
		}
		if err := s.inTx(ctx, func(ctx context.Context) error {
			return s.record(ctx, auditapp.UserActor(actor), KindYouTrackTokenRejected, "", youtrackSubject,
				map[string]string{"reason": "matches_password"})
		}); err != nil {
			return err
		}
		return &domain.ValidationError{Field: "token", Code: "token_is_password"}
	}
	return nil
}

// ConfigureYouTrack sets the base URL and, when token is non-empty, the token (Owner only). The first configuration needs
// a token. A new URL or token for a connection that may work is only tested (KIN-589): it replaces the stored one when
// YouTrack accepts it (HandleYouTrackCandidateCheck). A connection known to be broken is replaced at once and its test forgotten.
func (s *Service) ConfigureYouTrack(ctx context.Context, actor auth.Principal, baseURL, token string) (YouTrackView, error) {
	if err := ownerOnly(actor); err != nil {
		return YouTrackView{}, err
	}
	if err := s.rejectOwnPassword(ctx, actor, token); err != nil {
		return YouTrackView{}, err
	}
	u, tok, err := parseYouTrack(actor, baseURL, token)
	if err != nil {
		return YouTrackView{}, err
	}
	var view *YouTrackView
	var staged bool
	err = s.inTx(ctx, func(ctx context.Context) error {
		now := s.Now()
		c, err := s.Store.YouTrack(ctx)
		switch {
		case errors.Is(err, domain.ErrNotConfigured):
			if tok.IsZero() {
				return &domain.ValidationError{Field: "token", Code: "required"}
			}
			c = domain.NewYouTrackConnection(u, now)
		case err != nil:
			return fmt.Errorf("loading youtrack connection: %w", err)
		default:
			// The stored token is never sent to another host: a new URL needs the token again.
			if c.BaseURL != u && tok.IsZero() {
				return &domain.ValidationError{Field: "token", Code: "token_required_for_url"}
			}
			if !tok.IsZero() { // a new URL comes with a token
				if staged = c.MayWork(); staged {
					view, err = s.testCandidate(ctx, actor, u, tok)
					return err
				}
				c.ResetCheck()
				if err := s.forgetYouTrackReads(ctx); err != nil {
					return err
				}
				if err := s.dropCandidate(ctx); err != nil {
					return err
				}
			}
			c.BaseURL, c.UpdatedAt = u, now
		}
		if !tok.IsZero() {
			if err := s.Vault.Put(ctx, domain.SecretYouTrackToken, tok, actor.UserID); err != nil {
				return err
			}
		}
		if err := s.Store.SaveYouTrack(ctx, c); err != nil {
			return fmt.Errorf("saving youtrack connection: %w", err)
		}
		if view, err = s.youtrackView(ctx); err != nil {
			return err
		}
		return s.record(ctx, auditapp.UserActor(actor), KindYouTrackConfigured, "", youtrackSubject,
			map[string]string{"baseUrl": u, "tokenChanged": strconv.FormatBool(!tok.IsZero())})
	})
	if err != nil {
		return YouTrackView{}, err
	}
	if staged {
		s.logger().Info("new youtrack settings are tested before use", "base_url", u, "by", actor.UserID)
		return *view, nil
	}
	if !tok.IsZero() {
		s.youtrackReplaced()
	}
	s.logger().Info("youtrack connection configured", "base_url", u, "token_changed", !tok.IsZero(), "by", actor.UserID)
	return *view, nil
}

// DisconnectYouTrack removes the connection and its token (Owner only); project bindings stay.
func (s *Service) DisconnectYouTrack(ctx context.Context, actor auth.Principal) error {
	if err := ownerOnly(actor); err != nil {
		return err
	}
	return s.inTx(ctx, func(ctx context.Context) error {
		if _, err := s.Store.YouTrack(ctx); err != nil {
			return err
		}
		if err := s.Store.DeleteYouTrack(ctx); err != nil {
			return fmt.Errorf("deleting youtrack connection: %w", err)
		}
		if err := s.forgetYouTrackReads(ctx); err != nil {
			return err
		}
		if err := s.dropCandidate(ctx); err != nil {
			return err
		}
		if err := s.Vault.Delete(ctx, domain.SecretYouTrackToken); err != nil {
			return fmt.Errorf("deleting youtrack token: %w", err)
		}
		return s.record(ctx, auditapp.UserActor(actor), KindYouTrackDisconnected, "", youtrackSubject, nil)
	})
}

// youtrackReplaced forgets the failures of the server that was in use: the circuit they opened must not hold back what waits
// for the new one. Call it after the commit.
func (s *Service) youtrackReplaced() {
	if s.Health != nil {
		s.Health.Success(AdapterYouTrack)
	}
}

type checkPayload struct {
	CheckID string `json:"checkId"`
}

// Prefixes of the outbox keys of connection tests.
const (
	youtrackCheckKey = "youtrack-check/"
	githubCheckKey   = "github-check/"
)

// enqueueCheck puts the test id in the outbox, in the caller's transaction.
func enqueueCheck(ctx context.Context, out Outbox, adapter, topic, keyPrefix, id string) error {
	payload, err := json.Marshal(checkPayload{CheckID: id})
	if err != nil {
		return fmt.Errorf("encoding check: %w", err)
	}
	if err := out.Enqueue(ctx, messaging.Message{Adapter: adapter, Topic: topic, Key: keyPrefix + id, Payload: payload}); err != nil {
		return fmt.Errorf("enqueueing connection test: %w", err)
	}
	return nil
}

// CheckYouTrack starts a connection test (Owner only): the connection is marked pending and the test is enqueued
// in the outbox in the same transaction; HandleYouTrackCheck runs it.
func (s *Service) CheckYouTrack(ctx context.Context, actor auth.Principal) (YouTrackView, error) {
	if err := ownerOnly(actor); err != nil {
		return YouTrackView{}, err
	}
	id := s.NewID()
	var view *YouTrackView
	err := s.inTx(ctx, func(ctx context.Context) error {
		c, err := s.Store.YouTrack(ctx)
		if err != nil {
			return err
		}
		if c.CheckRunning(s.Now()) { // a test is already on its way; do not queue another
			view, err = s.youtrackView(ctx)
			return err
		}
		running, err := s.settleCandidate(ctx)
		if err != nil {
			return err
		}
		if running { // new settings are being tested: their result comes first
			view, err = s.youtrackView(ctx)
			return err
		}
		c.StartCheck(id, s.Now())
		if err := s.Store.SaveYouTrack(ctx, c); err != nil {
			return fmt.Errorf("saving youtrack connection: %w", err)
		}
		if err := enqueueCheck(ctx, s.Outbox, AdapterYouTrack, TopicYouTrackCheck, youtrackCheckKey, id); err != nil {
			return err
		}
		if view, err = s.youtrackView(ctx); err != nil {
			return err
		}
		return s.record(ctx, auditapp.UserActor(actor), KindYouTrackCheckRequested, "", youtrackSubject, map[string]string{"checkId": id})
	})
	if err != nil {
		return YouTrackView{}, err
	}
	return *view, nil
}

// HandleYouTrackCheck is the outbox handler of TopicYouTrackCheck: it probes YouTrack with the stored token and
// records the result. A test that was superseded (new test, changed settings, disconnect) or already finished is
// dropped. A failed probe is a result shown to the Owner, not a delivery error, so it is not retried.
func (s *Service) HandleYouTrackCheck(ctx context.Context, d messaging.Delivery) error {
	var p checkPayload
	if err := json.Unmarshal(d.Payload, &p); err != nil || p.CheckID == "" {
		return messaging.Permanent(errors.New("malformed connection test payload"))
	}
	c, err := s.Store.YouTrack(ctx)
	if errors.Is(err, domain.ErrNotConfigured) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("loading youtrack connection: %w", err)
	}
	if c.Check.Status != domain.CheckPending || c.Check.ID != p.CheckID {
		return nil
	}
	var res domain.CheckResult
	settings, err := s.YouTrackSettings(ctx)
	switch {
	case errors.Is(err, domain.ErrNotConfigured):
		return nil // disconnected meanwhile: nothing left to report on
	case errors.Is(err, domain.ErrSecretNotSet):
		res = domain.CheckResult{Code: "not_configured"}
	case err != nil:
		return err
	default:
		res = s.Probe.Probe(ctx, settings.BaseURL, settings.Token)
	}
	// Safety net: the probe must not put credentials into the detail; mask anything that looks like one.
	res.Detail = redact.Text(res.Detail)
	res.Code = redact.Text(res.Code)
	var applied bool
	err = s.inTx(ctx, func(ctx context.Context) error {
		c, err := s.Store.YouTrack(ctx)
		if errors.Is(err, domain.ErrNotConfigured) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("loading youtrack connection: %w", err)
		}
		if applied = c.FinishCheck(p.CheckID, res, s.Now()); !applied {
			return nil
		}
		if err := s.Store.SaveYouTrack(ctx, c); err != nil {
			return fmt.Errorf("saving youtrack connection: %w", err)
		}
		if res.OK { // the Owner links projects next: have them ready to choose from
			if err := s.readYouTrackProjects(ctx); err != nil {
				return err
			}
		}
		return s.record(ctx, auditapp.System(), KindYouTrackChecked, "", youtrackSubject,
			map[string]string{"checkId": p.CheckID, "status": string(c.Check.Status), "code": c.Check.Code})
	})
	if err != nil {
		return err
	}
	if applied {
		s.logger().Info("youtrack connection tested", "check", p.CheckID, "ok", res.OK, "code", res.Code)
	}
	return nil
}

// YouTrackSettings returns the connection with its decrypted token, for the YouTrack adapter (no actor: callers
// are trusted adapters). domain.ErrNotConfigured when there is no connection.
//
// Both are read in one transaction: a token saved in between must never go to the address it does not belong to.
func (s *Service) YouTrackSettings(ctx context.Context) (YouTrackSettings, error) {
	var out YouTrackSettings
	if s.Tx == nil {
		return out, errNotConfigured
	}
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		c, err := s.Store.YouTrack(ctx)
		if err != nil {
			return err
		}
		tok, err := s.Vault.Credential(ctx, domain.SecretYouTrackToken)
		if err != nil {
			return err
		}
		out = YouTrackSettings{BaseURL: c.BaseURL, Token: tok}
		return nil
	})
	return out, err
}

// YouTrackProjectOf returns the YouTrack short name bound to a project ("" when unbound), for adapters.
func (s *Service) YouTrackProjectOf(ctx context.Context, projectID string) (string, error) {
	return s.Store.ProjectYouTrack(ctx, projectID)
}

// RepositoriesOf returns a project's registered repositories, for adapters.
func (s *Service) RepositoriesOf(ctx context.Context, projectID string) ([]domain.Repository, error) {
	return s.Store.Repositories(ctx, projectID)
}

func (s *Service) project(ctx context.Context, actor auth.Principal, projectID string) (ProjectRef, error) {
	if err := ownerOnly(actor); err != nil {
		return ProjectRef{}, err
	}
	return s.Projects.Lookup(ctx, projectID)
}

func (s *Service) projectIntegrations(ctx context.Context, p ProjectRef) (ProjectIntegrations, error) {
	sn, err := s.Store.ProjectYouTrack(ctx, p.ID)
	if err != nil {
		return ProjectIntegrations{}, fmt.Errorf("loading youtrack binding: %w", err)
	}
	rs, err := s.Store.Repositories(ctx, p.ID)
	if err != nil {
		return ProjectIntegrations{}, fmt.Errorf("loading repositories: %w", err)
	}
	for i := range rs {
		rs[i].GitHub.Sync = rs[i].GitHub.Sync.At(s.Now())
	}
	out := ProjectIntegrations{Project: p, YouTrackProject: sn, Repositories: rs}
	if sn != "" {
		if out.YouTrackLink, err = s.youtrackLink(ctx, sn); err != nil {
			return ProjectIntegrations{}, err
		}
		if out.BoardAccess, err = s.Store.BoardAccess(ctx, p.ID); err != nil {
			return ProjectIntegrations{}, err
		}
	}
	return out, nil
}

// ProjectIntegrations returns a project's integration settings (Owner only).
func (s *Service) ProjectIntegrations(ctx context.Context, actor auth.Principal, projectID string) (ProjectIntegrations, error) {
	p, err := s.project(ctx, actor, projectID)
	if err != nil {
		return ProjectIntegrations{}, err
	}
	return s.projectIntegrations(ctx, p)
}

// BindLoosening is what a BindYouTrackProject request would loosen (KIN-452): BindNew links the project to a
// (different) YouTrack project, whose issues then start agents; BindOpensBoard only shows the board to the project's
// members; BindNothing unlinks, keeps or narrows.
type BindLoosening int

const (
	BindNothing BindLoosening = iota
	BindNew
	BindOpensBoard
)

// CheckBindYouTrackProject answers BindYouTrackProject's own refusals (not the Owner, unknown project, invalid short
// name or access, a YouTrack project that is unknown or still being listed) without changing anything, and says what
// the request would loosen, so the HTTP layer asks for the matching step-up only after them (KIN-452).
func (s *Service) CheckBindYouTrackProject(ctx context.Context, actor auth.Principal, projectID, shortName, access string) (BindLoosening, error) {
	acc, err := domain.NewBoardAccess(access)
	if err != nil {
		return BindNothing, err
	}
	p, err := s.project(ctx, actor, projectID)
	if err != nil {
		return BindNothing, err
	}
	if shortName == "" {
		return BindNothing, nil
	}
	sn, err := domain.NewShortName(shortName)
	if err != nil {
		return BindNothing, err
	}
	old, err := s.Store.ProjectYouTrack(ctx, p.ID)
	if err != nil {
		return BindNothing, fmt.Errorf("loading youtrack binding: %w", err)
	}
	if old != sn {
		switch link, err := s.youtrackLink(ctx, sn); {
		case err != nil:
			return BindNothing, err
		case link == domain.LinkMissing:
			return BindNothing, domain.ErrYouTrackProjectUnknown
		case link == domain.LinkPending:
			return BindNothing, domain.ErrYouTrackProjectsPending
		}
		if s.Trackers != nil {
			if err := s.Trackers.CheckUseYouTrack(ctx, actor, p.ID); err != nil {
				return BindNothing, err
			}
		}
		return BindNew, nil
	}
	if access == "" || acc != domain.BoardForMembers {
		return BindNothing, nil
	}
	cur, err := s.Store.BoardAccess(ctx, p.ID)
	if err != nil {
		return BindNothing, err
	}
	if cur == domain.BoardForMembers {
		return BindNothing, nil
	}
	return BindOpensBoard, nil
}

// BindYouTrackProject links a project to a YouTrack project by short name; "" unbinds (Owner only). A YouTrack
// project is bound to at most one project. A new link makes YouTrack the project's tracker (KIN-248), so it needs a
// project without active agent tasks (domain.ErrActiveTasks). A name that a complete list of YouTrack's projects does not
// have is refused (domain.ErrYouTrackProjectUnknown, KIN-321); a list that cannot tell does not stand in the way. access
// says who sees the issues on the board (KIN-377); "" leaves a kept link as it is and a new one to the Owner alone.
func (s *Service) BindYouTrackProject(ctx context.Context, actor auth.Principal, projectID, shortName, access string) (ProjectIntegrations, error) {
	acc, err := domain.NewBoardAccess(access)
	if err != nil {
		return ProjectIntegrations{}, err
	}
	p, err := s.project(ctx, actor, projectID)
	if err != nil {
		return ProjectIntegrations{}, err
	}
	sn := ""
	if shortName != "" {
		if sn, err = domain.NewShortName(shortName); err != nil {
			return ProjectIntegrations{}, err
		}
	}
	var out ProjectIntegrations
	err = s.inTx(ctx, func(ctx context.Context) error {
		old, err := s.Store.ProjectYouTrack(ctx, p.ID)
		if err != nil {
			return fmt.Errorf("loading youtrack binding: %w", err)
		}
		if old != sn {
			if sn != "" {
				switch link, err := s.youtrackLink(ctx, sn); {
				case err != nil:
					return err
				case link == domain.LinkMissing:
					return domain.ErrYouTrackProjectUnknown
				case link == domain.LinkPending:
					return domain.ErrYouTrackProjectsPending
				}
			}
			if sn != "" && s.Trackers != nil {
				if err := s.Trackers.UseYouTrack(ctx, actor, p.ID); err != nil {
					return err
				}
			}
			if err := s.Store.SetProjectYouTrack(ctx, p.ID, sn, s.Now()); err != nil {
				return err
			}
			kind, details := KindYouTrackProjectBound, map[string]string{"shortName": sn, "boardAccess": string(acc)}
			if sn == "" {
				kind, details = KindYouTrackProjectUnbound, map[string]string{"shortName": old}
			}
			if err := s.record(ctx, auditapp.UserActor(actor), kind, p.ID, "project:"+p.ID, details); err != nil {
				return err
			}
		}
		if sn != "" && access != "" {
			if err := s.Store.SetBoardAccess(ctx, p.ID, acc, s.Now()); err != nil {
				return err
			}
			if old == sn {
				if err := s.record(ctx, auditapp.UserActor(actor), KindYouTrackBoardAccess, p.ID, "project:"+p.ID,
					map[string]string{"boardAccess": string(acc)}); err != nil {
					return err
				}
			}
		}
		out, err = s.projectIntegrations(ctx, p)
		return err
	})
	return out, err
}

func repoDetails(r domain.Repository) map[string]string {
	d := map[string]string{"repository": r.FullName(), "integrationBranch": r.IntegrationBranch, "testCommand": r.TestCommand}
	if r.Role != "" {
		d["role"] = string(r.Role)
	}
	if r.OwnDescription != nil {
		d["description"] = *r.OwnDescription
	}
	if r.Main {
		d["main"] = "true"
	}
	return d
}

func repoSubject(id string) string { return "repository:" + id }

// AddRepository registers a GitHub repository for a project (Owner only). owner/name is unique per installation.
func (s *Service) AddRepository(ctx context.Context, actor auth.Principal, projectID string, in RepositoryInput) (domain.Repository, error) {
	rs, err := s.AddRepositories(ctx, actor, projectID, []RepositoryInput{in})
	var be *domain.BatchError
	if errors.As(err, &be) {
		err = be.Err
	}
	if err != nil {
		return domain.Repository{}, err
	}
	return rs[0], nil
}

// AddRepositories registers several repositories for a project, all or none (Owner only, KIN-323). A *domain.BatchError
// names the one that stands in the way.
// CheckAddRepositories refuses adding repositories before a step-up (KIN-441) for the reasons AddRepositories gives
// before it touches the store: not the Owner, an unknown project, an empty or too long batch, an invalid repository.
func (s *Service) CheckAddRepositories(ctx context.Context, actor auth.Principal, projectID string, in []RepositoryInput) error {
	p, err := s.project(ctx, actor, projectID)
	if err != nil {
		return err
	}
	_, err = s.newRepositories(p.ID, in)
	return err
}

func (s *Service) newRepositories(projectID string, in []RepositoryInput) ([]domain.Repository, error) {
	if len(in) == 0 {
		return nil, &domain.ValidationError{Field: "repositories", Code: "required"}
	}
	if len(in) > domain.MaxRepositoryBatch {
		return nil, &domain.ValidationError{Field: "repositories", Code: "too_many_repositories"}
	}
	out := make([]domain.Repository, 0, len(in))
	for _, x := range in {
		r, err := domain.NewRepository(s.NewID(), projectID, x.Owner, x.Name, x.IntegrationBranch, s.Now())
		if err == nil {
			err = r.SetRole(x.Role, s.Now())
		}
		if err != nil {
			return nil, &domain.BatchError{Repository: x.Owner + "/" + x.Name, Err: err}
		}
		out = append(out, r)
	}
	return out, nil
}

// CheckRepository refuses a change of repository id of project projectID before a step-up (KIN-441): not the
// Owner, an unknown project or repository (domain.ErrNotFound).
func (s *Service) CheckRepository(ctx context.Context, actor auth.Principal, projectID, id string) error {
	p, err := s.project(ctx, actor, projectID)
	if err != nil {
		return err
	}
	_, err = s.Store.Repository(ctx, p.ID, id)
	return err
}

func (s *Service) AddRepositories(ctx context.Context, actor auth.Principal, projectID string, in []RepositoryInput) ([]domain.Repository, error) {
	p, err := s.project(ctx, actor, projectID)
	if err != nil {
		return nil, err
	}
	out, err := s.newRepositories(p.ID, in)
	if err != nil {
		return nil, err
	}
	err = s.inTx(ctx, func(ctx context.Context) error {
		for i := range out {
			if err := s.register(ctx, actor, &out[i]); err != nil {
				return &domain.BatchError{Repository: out[i].FullName(), Err: err}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// register stores one new repository in the caller's transaction and has it read from GitHub.
func (s *Service) register(ctx context.Context, actor auth.Principal, r *domain.Repository) error {
	if err := s.Store.CreateRepository(ctx, *r); err != nil {
		return err
	}
	if s.RepositoryAdded != nil {
		if err := s.RepositoryAdded(ctx, *r); err != nil {
			return err
		}
		read, err := s.Store.Repository(ctx, r.ProjectID, r.ID)
		if err != nil {
			return fmt.Errorf("reloading repository: %w", err)
		}
		*r = read
	}
	return s.record(ctx, auditapp.UserActor(actor), KindRepositoryAdded, r.ProjectID, repoSubject(r.ID), repoDetails(*r))
}

// UpdateRepository changes a repository (Owner only): its integration branch, test command (KIN-35), role, description and
// whether it is the project's main one (KIN-323), which takes that place from another.
func (s *Service) UpdateRepository(ctx context.Context, actor auth.Principal, projectID, id string, change RepositoryChange) (domain.Repository, error) {
	p, err := s.project(ctx, actor, projectID)
	if err != nil {
		return domain.Repository{}, err
	}
	var r domain.Repository
	err = s.inTx(ctx, func(ctx context.Context) error {
		if r, err = s.Store.Repository(ctx, p.ID, id); err != nil {
			return err
		}
		was := r.IntegrationBranch
		if err := r.SetIntegrationBranch(change.IntegrationBranch, s.Now()); err != nil {
			return err
		}
		if change.TestCommand != nil {
			if err := r.SetTestCommand(*change.TestCommand, s.Now()); err != nil {
				return err
			}
		}
		if change.Role != nil {
			if err := r.SetRole(*change.Role, s.Now()); err != nil {
				return err
			}
		}
		if change.Description != nil {
			if err := r.SetDescription(*change.Description, s.Now()); err != nil {
				return err
			}
		}
		mainChanged := change.Main != nil && *change.Main != r.Main
		if mainChanged { // the audit record of the new main repository stands for the one that loses its place
			if err := s.Store.ClearMainRepository(ctx, p.ID); err != nil {
				return err
			}
			r.Main = *change.Main
		}
		if err := s.Store.SaveRepository(ctx, r); err != nil {
			return fmt.Errorf("saving repository: %w", err)
		}
		if r.IntegrationBranch != was && s.RepositoryAdded != nil { // whether the new branch exists is not known yet
			if err := s.RepositoryAdded(ctx, r); err != nil {
				return err
			}
			if r, err = s.Store.Repository(ctx, p.ID, id); err != nil {
				return fmt.Errorf("reloading repository: %w", err)
			}
		}
		details := repoDetails(r)
		if mainChanged {
			details["main"] = strconv.FormatBool(r.Main)
		}
		return s.record(ctx, auditapp.UserActor(actor), KindRepositoryUpdated, p.ID, repoSubject(r.ID), details)
	})
	if err != nil {
		return domain.Repository{}, err
	}
	return r, nil
}

// RemoveRepository unregisters a repository (Owner only).
func (s *Service) RemoveRepository(ctx context.Context, actor auth.Principal, projectID, id string) error {
	p, err := s.project(ctx, actor, projectID)
	if err != nil {
		return err
	}
	return s.inTx(ctx, func(ctx context.Context) error {
		r, err := s.Store.Repository(ctx, p.ID, id)
		if err != nil {
			return err
		}
		if err := s.Store.DeleteRepository(ctx, p.ID, id); err != nil {
			return err
		}
		if err := s.forgetReads(ctx, p.ID, r.FullName()); err != nil {
			return err
		}
		return s.record(ctx, auditapp.UserActor(actor), KindRepositoryRemoved, p.ID, repoSubject(r.ID), repoDetails(r))
	})
}
