package domain

import (
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// One-click GitHub App (KIN-280): GitHub's App manifest flow. The Owner is sent to GitHub with a manifest (name,
// URLs, webhook, permissions), confirms there and comes back with a temporary code, which the platform exchanges once
// for the App ID, private key and webhook secret. The way out and back is guarded by a single-use state.

const (
	// ManifestTTL is how long the Owner has on GitHub: the state is refused afterwards. GitHub's own limit for the
	// whole flow is one hour.
	ManifestTTL = 30 * time.Minute
	// ManifestExchangeTTL is how long the platform keeps trying to exchange a code.
	ManifestExchangeTTL = 20 * time.Minute
)

// SecretGitHubManifestCode is the vault slot of the temporary code between the Owner's return and the exchange.
const SecretGitHubManifestCode SecretName = "github.manifest_code"

// ManifestCallbackPath is the dashboard page GitHub sends the Owner back to (with ?code=…&state=…).
const ManifestCallbackPath = "/integrations/github/callback"

// GitHubWebhookPath receives GitHub's webhooks.
const GitHubWebhookPath = "/api/webhooks/github"

var (
	// ErrManifestState: the return from GitHub does not belong to a flow this session has open (a wrong, used, foreign
	// or expired state).
	ErrManifestState = errors.New("github manifest: state refused")
	// ErrManifestUnavailable: the platform cannot send the Owner to a GitHub App manifest page (GitHub Enterprise
	// Server, demo); the App is connected by hand.
	ErrManifestUnavailable = errors.New("github manifest: not available on this installation")
	// ErrManifestBusy: the previous flow's code is being exchanged right now.
	ErrManifestBusy = errors.New("github manifest: an exchange is running")
	// ErrAppConnected: an App is connected and the Owner did not confirm replacing exactly that one.
	ErrAppConnected = errors.New("github app already connected")
)

// ManifestStatus is the state of a manifest flow.
type ManifestStatus string

const (
	ManifestOpen       ManifestStatus = "open"       // the Owner is (or was) on GitHub
	ManifestExchanging ManifestStatus = "exchanging" // the code came back and is being exchanged
	ManifestDone       ManifestStatus = "done"       // the App is connected
	ManifestFailed     ManifestStatus = "failed"     // see Code
)

// Failure codes of a flow.
const (
	ManifestExpired     = "expired"      // the Owner did not come back in time
	ManifestCodeRefused = "code_refused" // GitHub does not know the code: expired or used already
	ManifestUnreachable = "unreachable"  // GitHub could not be reached while the code was valid
	ManifestBadAnswer   = "bad_response" // the answer carried no usable App credentials
	ManifestAppChanged  = "app_changed"  // another App was connected meanwhile; it was not replaced
)

// GitHubManifest is the installation's one manifest flow (a new one supersedes the last). It holds no credentials: the
// state and the session only as hashes, the code in the vault.
type GitHubManifest struct {
	ID             string
	UserID         string
	UserLogin      string // at the time, for the audit log
	SessionHash    []byte
	StateHash      []byte // of the state last sent to GitHub; empty until the Owner leaves
	Status         ManifestStatus
	Code           string // failure code
	Organization   string // "" for a personal account
	Administration bool   // ask for Administration: read and write (GitHub Actions runners)
	Webhook        bool   // the App gets a webhook (the panel has a public address)
	ReturnOrigin   string // the dashboard's origin in the Owner's browser
	ReplacesAppID  int64  // the connected App the Owner agreed to replace, 0 when none was connected
	CreatedAt      time.Time
	ExpiresAt      time.Time
}

// ManifestOptions are the Owner's choices.
type ManifestOptions struct {
	Organization   string
	Administration bool
	Webhook        bool
}

// NewGitHubManifest opens a flow.
func NewGitHubManifest(id, userID string, sessionHash []byte, o ManifestOptions, returnOrigin string, replaces int64, now time.Time) (GitHubManifest, error) {
	org := strings.TrimSpace(o.Organization)
	if org != "" && !ownerRE.MatchString(org) {
		return GitHubManifest{}, invalid("organization", "owner_format")
	}
	return GitHubManifest{ID: id, UserID: userID, SessionHash: sessionHash, Status: ManifestOpen, Organization: org,
		Administration: o.Administration, Webhook: o.Webhook, ReturnOrigin: returnOrigin, ReplacesAppID: replaces,
		CreatedAt: now, ExpiresAt: now.Add(ManifestTTL)}, nil
}

// At is the flow as it stands at now: an overdue one has failed.
func (m GitHubManifest) At(now time.Time) GitHubManifest {
	if now.Before(m.ExpiresAt) {
		return m
	}
	switch m.Status {
	case ManifestOpen:
		m.Status, m.Code = ManifestFailed, ManifestExpired
	case ManifestExchanging:
		m.Status, m.Code = ManifestFailed, ManifestUnreachable
	}
	return m
}

// manifestExchangeGrace covers a call to GitHub that started just before the deadline and is still on the wire.
const manifestExchangeGrace = time.Minute

// Busy reports that the code is (or may still be) being exchanged: dropping the flow now would lose the new App's key.
func (m GitHubManifest) Busy(now time.Time) bool {
	return m.Status == ManifestExchanging && now.Before(m.ExpiresAt.Add(manifestExchangeGrace))
}

// Leave binds a fresh state to the flow as the Owner leaves for GitHub; a state given out before stops working. Only
// the session that started the flow may leave with it.
func (m *GitHubManifest) Leave(userID string, sessionHash []byte, state string, now time.Time) error {
	if m.At(now).Status != ManifestOpen || !m.startedBy(userID, sessionHash) {
		return ErrManifestState
	}
	m.StateHash = hashState(state)
	return nil
}

// Return accepts the Owner's way back: the state given out last, once, in the session that started the flow.
func (m *GitHubManifest) Return(userID string, sessionHash []byte, state string, now time.Time) error {
	if m.At(now).Status != ManifestOpen || !m.startedBy(userID, sessionHash) || len(m.StateHash) == 0 ||
		subtle.ConstantTimeCompare(m.StateHash, hashState(state)) != 1 {
		return ErrManifestState
	}
	m.Status, m.StateHash, m.ExpiresAt = ManifestExchanging, nil, now.Add(ManifestExchangeTTL)
	return nil
}

// Finish ends the flow: done with code "", failed otherwise.
func (m *GitHubManifest) Finish(code string) {
	m.Status, m.Code, m.StateHash = ManifestDone, code, nil
	if code != "" {
		m.Status = ManifestFailed
	}
}

func (m *GitHubManifest) startedBy(userID string, sessionHash []byte) bool {
	return m.UserID == userID && len(sessionHash) > 0 && subtle.ConstantTimeCompare(m.SessionHash, sessionHash) == 1
}

func hashState(state string) []byte {
	sum := sha256.Sum256([]byte(state))
	return sum[:]
}

var manifestCodeRE = regexp.MustCompile(`^[A-Za-z0-9_-]{1,255}$`)

// NewManifestCode validates the temporary code before it becomes part of a request path.
func NewManifestCode(s string) (Secret, error) {
	if !manifestCodeRE.MatchString(s) {
		return Secret{}, invalid("code", "manifest_code_format")
	}
	return NewSecret(s)
}

// AppPermissions are the repository permissions the platform needs; AdministrationPermission is needed only for GitHub
// Actions runners, so the Owner may leave it out. Workflows is never asked for: agents must not change CI.
// Statuses (KIN-436) tell a CI that reports commit statuses only from no CI; an App without it still works.
var AppPermissions = map[string]string{"contents": "write", "pull_requests": "write", "checks": "read", "statuses": "read",
	"metadata": "read"}

// AdministrationPermission lets the Control Plane register GitHub Actions runners on a repository (KIN-211).
const AdministrationPermission = "administration"

// AppEvents are the webhook events the App subscribes to.
var AppEvents = []string{EventPush, EventPullRequest, EventCheckSuite, EventCheckRun}

// AppManifest is the manifest GitHub's "create a GitHub App" page is prefilled with.
type AppManifest struct {
	Name           string            `json:"name"`
	URL            string            `json:"url"`
	Description    string            `json:"description"`
	Public         bool              `json:"public"`
	RedirectURL    string            `json:"redirect_url"`
	SetupURL       string            `json:"setup_url,omitempty"`
	HookAttributes *HookAttributes   `json:"hook_attributes,omitempty"`
	Permissions    map[string]string `json:"default_permissions"`
	Events         []string          `json:"default_events,omitempty"`
}

// HookAttributes is the App's webhook.
type HookAttributes struct {
	URL    string `json:"url"`
	Active bool   `json:"active"`
}

// Manifest is the App the flow asks GitHub for. publicOrigin receives webhooks. Without a webhook the events go too:
// GitHub refuses a manifest with events and no hook, and one whose hook it cannot reach, even an inactive one.
func (m GitHubManifest) Manifest(publicOrigin string) AppManifest {
	perms := map[string]string{}
	for k, v := range AppPermissions {
		perms[k] = v
	}
	if m.Administration {
		perms[AdministrationPermission] = "write"
	}
	out := AppManifest{Name: "Kindevai " + strings.ToLower(m.ID[:min(6, len(m.ID))]), URL: m.ReturnOrigin,
		Description: "Kindevai: plans, pull requests and CI for your repositories.",
		RedirectURL: m.ReturnOrigin + ManifestCallbackPath, Permissions: perms}
	if m.Webhook {
		out.HookAttributes = &HookAttributes{URL: publicOrigin + GitHubWebhookPath, Active: true}
		out.Events = AppEvents
		out.SetupURL = publicOrigin + "/integrations"
	}
	return out
}

// ManifestURL is GitHub's page that takes the manifest, for the flow's account.
func (m GitHubManifest) ManifestURL(webURL, state string) string {
	p := "/settings/apps/new"
	if m.Organization != "" {
		p = "/organizations/" + url.PathEscape(m.Organization) + p
	}
	return webURL + p + "?" + url.Values{"state": {state}}.Encode()
}

// AppConversion is what GitHub returns for the code: the new App and its credentials.
type AppConversion struct {
	AppID         int64
	Slug          string
	PrivateKey    Secret
	WebhookSecret Secret // zero for an App without a webhook
}

var appSlugRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,99}$`)

// ValidAppSlug reports a slug that is safe in a github.com/apps/<slug> link.
func ValidAppSlug(s string) bool { return appSlugRE.MatchString(s) }

// AppBotIdentity is the App's bot as a git author (KIN-438): "<slug>[bot]" at GitHub's no-reply domain; empty for an
// invalid slug. The Owner names the App when creating it.
func AppBotIdentity(slug string) (name, email string) {
	if !ValidAppSlug(slug) {
		return "", ""
	}
	return slug + "[bot]", slug + "[bot]@users.noreply.github.com"
}

// WebhookReachable reports whether GitHub can deliver webhooks to origin: HTTPS on a public host name or address.
// GitHub refuses a manifest whose webhook it cannot reach.
func WebhookReachable(origin string) bool {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if ip, err := netip.ParseAddr(host); err == nil {
		ip = ip.Unmap()
		return ip.IsGlobalUnicast() && !ip.IsPrivate() && !cgnat.Contains(ip)
	}
	if !strings.Contains(host, ".") {
		return false
	}
	for _, s := range []string{".localhost", ".local", ".internal", ".lan", ".home.arpa", ".test"} {
		if strings.HasSuffix(host, s) {
			return false
		}
	}
	return true
}

var cgnat = netip.MustParsePrefix("100.64.0.0/10")

// ReturnOrigin validates the Origin header of the Owner's own request as the address GitHub sends the browser back to:
// the origin of this very dashboard (host), so the way back never leads elsewhere.
func ReturnOrigin(origin, host string) (string, error) {
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.Path != "" ||
		u.RawQuery != "" || u.Fragment != "" || !strings.EqualFold(u.Host, host) {
		return "", invalid("origin", "origin_format")
	}
	return u.Scheme + "://" + strings.ToLower(u.Host), nil
}

// InstallationState is an account the App is installed on, as the last App check read it.
type InstallationState struct {
	ID        int64    `json:"id"`
	Account   string   `json:"account"`
	URL       string   `json:"url,omitempty"`     // the installation's settings on GitHub
	Suspended bool     `json:"suspended"`         // GitHub gives no tokens for it
	Missing   []string `json:"missing,omitempty"` // permissions not granted (a new one waits for approval)
	Runners   bool     `json:"runners"`           // Administration granted: GitHub Actions runners work
}

// State compares what the installation granted with what the platform needs.
func (i Installation) State() InstallationState {
	s := InstallationState{ID: i.ID, Account: i.Account, Suspended: i.Suspended,
		Runners: i.Permissions[AdministrationPermission] == "write"}
	if strings.HasPrefix(i.URL, "https://") {
		s.URL = i.URL
	}
	for _, p := range []string{"contents", "pull_requests", "checks", "metadata"} {
		if got := i.Permissions[p]; got != "write" && got != AppPermissions[p] {
			s.Missing = append(s.Missing, p)
		}
	}
	return s
}
