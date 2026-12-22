package domain

import (
	"crypto/hmac"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
)

// GitHub App connection, webhook verification and the main/master guard (KIN-28, KIN-A-19, KIN-A-20).

var (
	// ErrProtectedBranch: main/master are Owner-only; automation never pushes to, opens PRs against or merges into
	// them (KIN-A-20). Every GitHub write path checks GuardBranch.
	ErrProtectedBranch = errors.New("main/master are Owner-only: automation never writes to them")
	// ErrNotInstalled: the GitHub App is not installed on the repository, as of the last read from GitHub.
	ErrNotInstalled = errors.New("github app not installed on the repository")
	// ErrInstallationUnknown: the read from GitHub that finds the App's installation is still pending (KIN-262).
	// Unlike ErrNotInstalled it passes by itself, so deliveries are retried.
	ErrInstallationUnknown = errors.New("the repository is still being read from github")
	// ErrBranchChanged: the integration branch cannot be created now: it exists, was changed, or is being read (KIN-308).
	ErrBranchChanged = errors.New("the repository's integration branch is not known to be missing")
	// ErrBadSignature: a webhook delivery is not signed with the configured webhook secret.
	ErrBadSignature = errors.New("webhook signature invalid")
)

// IsProtectedBranch reports main/master in any case, also as a full ref ("refs/heads/main").
func IsProtectedBranch(branch string) bool {
	b := strings.TrimSpace(branch)
	if len(b) > len("refs/heads/") && strings.EqualFold(b[:len("refs/heads/")], "refs/heads/") {
		b = b[len("refs/heads/"):]
	}
	return slices.ContainsFunc(protectedBranches, func(p string) bool { return strings.EqualFold(b, p) })
}

// GuardBranch is the application-level main/master rule: ErrProtectedBranch for a protected target branch. GitHub
// rulesets do not always stop a PR from being opened, so the platform enforces it in code before every write.
func GuardBranch(branch string) error {
	if IsProtectedBranch(branch) {
		return ErrProtectedBranch
	}
	return nil
}

// NewAppID validates a GitHub App ID: a positive decimal number.
func NewAppID(s string) (int64, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, invalid("appId", "required")
	}
	id, err := strconv.ParseInt(s, 10, 64)
	if err != nil || id <= 0 || id > 1<<53 {
		return 0, invalid("appId", "app_id_format")
	}
	return id, nil
}

// NewPrivateKey validates a GitHub App private key: one PEM block holding an RSA key (PKCS#1, as GitHub issues it,
// or PKCS#8).
func NewPrivateKey(s string) (Secret, error) {
	sec, err := NewSecret(s)
	if err != nil {
		return Secret{}, invalid("privateKey", "required")
	}
	if _, err := ParsePrivateKey(sec); err != nil {
		return Secret{}, invalid("privateKey", "private_key_format")
	}
	return sec, nil
}

// ParsePrivateKey decodes a private key for signing. Errors never contain key material.
func ParsePrivateKey(s Secret) (*rsa.PrivateKey, error) {
	block, rest := pem.Decode([]byte(s.v))
	if block == nil || strings.TrimSpace(string(rest)) != "" {
		return nil, errors.New("private key: not a single PEM block")
	}
	switch block.Type {
	case "RSA PRIVATE KEY":
		k, err := x509.ParsePKCS1PrivateKey(block.Bytes)
		if err != nil {
			return nil, errors.New("private key: invalid PKCS#1 RSA key")
		}
		return k, nil
	case "PRIVATE KEY":
		k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return nil, errors.New("private key: invalid PKCS#8 key")
		}
		rk, ok := k.(*rsa.PrivateKey)
		if !ok {
			return nil, errors.New("private key: not an RSA key")
		}
		return rk, nil
	}
	return nil, errors.New("private key: unexpected PEM type")
}

// MinWebhookSecretLen is the shortest webhook secret accepted (it is the only proof a delivery comes from GitHub).
const MinWebhookSecretLen = 16

// NewWebhookSecret validates a webhook secret: 16..256 printable ASCII characters without spaces.
func NewWebhookSecret(s string) (Secret, error) {
	sec, err := NewSecret(s)
	if err != nil {
		return Secret{}, invalid("webhookSecret", "required")
	}
	if len(sec.v) < MinWebhookSecretLen && utf8OnlyASCII(sec.v) {
		return Secret{}, invalid("webhookSecret", "webhook_secret_short")
	}
	if len(sec.v) > 256 || !utf8OnlyASCII(sec.v) {
		return Secret{}, invalid("webhookSecret", "webhook_secret_format")
	}
	return sec, nil
}

func utf8OnlyASCII(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool { return r <= ' ' || r > '~' })
}

// VerifySignature checks an X-Hub-Signature-256 header ("sha256=<hex HMAC-SHA256 of the body>") in constant time.
func VerifySignature(secret Secret, body []byte, header string) bool {
	hexSig, ok := strings.CutPrefix(header, "sha256=")
	if !ok || secret.IsZero() {
		return false
	}
	got, err := hex.DecodeString(hexSig)
	if err != nil || len(got) != sha256.Size {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret.v))
	mac.Write(body)
	return hmac.Equal(got, mac.Sum(nil))
}

// GitHubApp is the installation's GitHub App (one per installation in the MVP). Its private key and webhook secret
// live in the vault under SecretGitHubAppPrivateKey and SecretGitHubWebhookSecret.
type GitHubApp struct {
	AppID          int64
	UpdatedAt      time.Time
	Check          Check
	LastDeliveryAt *time.Time // last webhook delivery processed
	LastEvent      string     // its event name
	Slug           string     // github.com/apps/<slug>; "" until the App was created or tested (KIN-280)
	// Installations as of the last successful test; nil when they have not been read, empty when there are none.
	Installations []InstallationState
	// ReplacedSlug is the slug of the App this one replaced: a merge it made is the platform's (KIN-613).
	ReplacedSlug string
}

// Replace records the App that a takes the place of.
func (a *GitHubApp) Replace(old GitHubApp) {
	a.ReplacedSlug = old.ReplacedSlug
	if a.AppID != old.AppID && old.Slug != "" {
		a.ReplacedSlug = old.Slug
	}
}

// IsBot reports whether login is the bot of the App or of the one it replaced; an App whose slug is unknown may be any.
func (a GitHubApp) IsBot(login string) bool {
	bot, _ := AppBotIdentity(a.Slug)
	if bot == "" || strings.EqualFold(bot, login) {
		return true
	}
	old, _ := AppBotIdentity(a.ReplacedSlug)
	return old != "" && strings.EqualFold(old, login)
}

// NewGitHubApp is an App connection that has not been tested yet.
func NewGitHubApp(appID int64, now time.Time) GitHubApp {
	return GitHubApp{AppID: appID, UpdatedAt: now, Check: Check{Status: CheckNone}}
}

// Delivered records a processed webhook delivery.
func (a *GitHubApp) Delivered(event string, at time.Time) {
	a.LastDeliveryAt, a.LastEvent = &at, truncate(event, 50)
}

// Running reports a pending check younger than CheckTimeout.
func (c Check) Running(now time.Time) bool {
	return c.Status == CheckPending && c.RequestedAt != nil && now.Sub(*c.RequestedAt) <= CheckTimeout
}

// At is the check as it should be shown at now: a pending check past CheckTimeout reads as failed with "timeout".
func (c Check) At(now time.Time) Check {
	if c.Status == CheckPending && !c.Running(now) {
		c.Status, c.Code = CheckFailed, "timeout"
	}
	return c
}

// Start marks a new check as pending.
func (c *Check) Start(id string, now time.Time) {
	*c = Check{Status: CheckPending, ID: id, RequestedAt: &now}
}

// Finish records the result of check id; a result of a superseded or finished check is ignored (false).
func (c *Check) Finish(id string, r CheckResult, now time.Time) bool {
	if c.Status != CheckPending || c.ID != id {
		return false
	}
	c.Status, c.Code = CheckFailed, r.Code
	if r.OK {
		c.Status, c.Code = CheckOK, ""
	}
	c.Detail = truncate(r.Detail, MaxCheckDetail)
	c.CheckedAt = &now
	return true
}

// FinishInTime is Finish for settings that take over once accepted: an answer after CheckTimeout is a timeout, since the
// Owner was told that nothing changed.
func (c *Check) FinishInTime(id string, r CheckResult, now time.Time) bool {
	if !c.Running(now) {
		r = CheckResult{Code: "timeout"}
	}
	return c.Finish(id, r, now)
}

// ProtectionStatus summarises how main/master of a repository are protected on GitHub.
type ProtectionStatus string

const (
	ProtectionUnknown     ProtectionStatus = "unknown"     // not read yet, or the read failed
	ProtectionProtected   ProtectionStatus = "protected"   // every existing main/master has a ruleset or branch protection
	ProtectionUnprotected ProtectionStatus = "unprotected" // an existing main/master has neither: warn the Owner
)

// BranchProtection is what GitHub reports for one protected-name branch.
type BranchProtection struct {
	Branch    string
	Exists    bool
	Protected bool // a ruleset applies to it or classic branch protection is on
}

// RepoState is a repository as read from GitHub with the App's credentials.
type RepoState struct {
	RepositoryID   int64 // GitHub's own id, which a rename keeps
	InstallationID int64
	DefaultBranch  string
	Description    string
	Public         *bool // nil: GitHub did not say
	Branches       []BranchProtection
	NoBranchRules  bool // GitHub offers no branch rules here: a private repository on a Free plan (KIN-319)
	BranchMissing  bool // the integration branch is not on GitHub (KIN-282)
}

// Protection derives the status and the unprotected branches. A protected name that does not exist needs no
// protection yet: the code guard still refuses to write to it. Where GitHub offers no branch rules nothing is protected.
func (s RepoState) Protection() (ProtectionStatus, []string) {
	var unprotected []string
	for _, b := range s.Branches {
		if b.Exists && (!b.Protected || s.NoBranchRules) {
			unprotected = append(unprotected, b.Branch)
		}
	}
	if len(unprotected) > 0 || s.NoBranchRules {
		return ProtectionUnprotected, unprotected
	}
	return ProtectionProtected, nil
}

// SyncResult is the outcome of reading a repository from GitHub; State is meaningful only when OK.
type SyncResult struct {
	CheckResult
	State RepoState
}

// GitHubState is the part of a registered repository that is read from GitHub.
type GitHubState struct {
	RepositoryID   int64 // GitHub's own id of the repository; 0: not read yet (KIN-362)
	InstallationID int64
	DefaultBranch  string
	Description    string
	Public         *bool // whether anyone can read it and open issues (KIN-291); nil: not read yet
	Protection     ProtectionStatus
	Unprotected    []string
	NoBranchRules  bool // unprotected because GitHub offers no branch rules for it on this plan (KIN-319)
	BranchMissing  bool // the last read found no integration branch (KIN-282)
	// BranchError is why the platform could not create the missing branch when the Owner asked (KIN-308): a stable code.
	BranchError string
	Sync        Check
}

// BranchCreation is the outcome of creating a repository's integration branch (KIN-308). When OK, the branch exists:
// Created says whether this call made it (else it was there already and was not touched).
type BranchCreation struct {
	CheckResult
	Created bool
	From    string // the default branch it starts from
	SHA     string // that branch's head
}

// MayCreateBranch checks that the platform may create branch as the repository's integration branch now: the last read
// of the repository succeeded and did not find it, and it is the branch the Owner was shown. main/master never.
func (r Repository) MayCreateBranch(branch string) error {
	if err := GuardBranch(branch); err != nil {
		return err
	}
	if branch != r.IntegrationBranch || r.GitHub.Sync.Status != CheckOK || r.GitHub.InstallationID == 0 || !r.GitHub.BranchMissing {
		return ErrBranchChanged
	}
	return nil
}

// FinishBranchCreation applies read id, made after trying to create the integration branch, with the outcome of that
// try; a superseded read is ignored (false).
func (r *Repository) FinishBranchCreation(id string, made BranchCreation, read SyncResult, now time.Time) bool {
	if read.OK && made.OK { // GitHub may answer a moment later from a copy that does not know the branch yet
		read.State.BranchMissing = false
	}
	if !r.FinishSync(id, read, now) {
		return false
	}
	if !made.OK && (!read.OK || read.State.BranchMissing) {
		r.GitHub.BranchError = truncate(made.Code, 50)
	}
	return true
}

// StartSync marks a new read from GitHub as pending.
func (r *Repository) StartSync(id string, now time.Time) { r.GitHub.Sync.Start(id, now) }

// FinishSync applies the result of read id; a superseded or finished read is ignored (false). A failed read keeps
// the last known state, except "not_installed" and "replaced", which forget the installation. Another repository that took the name of
// the one read before is a failure, "replaced": nothing of it is taken over (KIN-362).
func (r *Repository) FinishSync(id string, res SyncResult, now time.Time) bool {
	if was := r.GitHub.RepositoryID; res.OK && was != 0 && res.State.RepositoryID != 0 && res.State.RepositoryID != was {
		res = SyncResult{CheckResult: CheckResult{Code: "replaced"}}
	}
	if !r.GitHub.Sync.Finish(id, res.CheckResult, now) {
		return false
	}
	switch {
	case res.OK:
		if res.State.RepositoryID != 0 {
			r.GitHub.RepositoryID = res.State.RepositoryID
		}
		r.GitHub.InstallationID = res.State.InstallationID
		r.GitHub.DefaultBranch = truncate(res.State.DefaultBranch, 200)
		r.GitHub.Description = cutRunes(OneLine(res.State.Description), MaxRepositoryDescription)
		r.GitHub.Public = res.State.Public
		r.GitHub.BranchMissing, r.GitHub.BranchError = res.State.BranchMissing, ""
		r.GitHub.Protection, r.GitHub.Unprotected = res.State.Protection()
		r.GitHub.NoBranchRules = res.State.NoBranchRules
	case res.Code == "not_installed", res.Code == "replaced": // without an installation nothing writes there
		r.GitHub.InstallationID, r.GitHub.Protection, r.GitHub.Unprotected = 0, ProtectionUnknown, nil
		r.GitHub.NoBranchRules = false
	}
	return true
}

// OutOfReach reports that the last read found the App without access. Before a first answer, or when the read failed
// for another reason, nobody knows.
func (r Repository) OutOfReach() bool {
	k := r.GitHub.Sync
	return r.GitHub.InstallationID == 0 && k.Status == CheckFailed && (k.Code == "not_installed" || k.Code == "replaced")
}

// Webhook events the platform subscribes to (the App's minimal event set) and "ping", sent when a hook is created.
const (
	EventPing        = "ping"
	EventPush        = "push"
	EventPullRequest = "pull_request"
	EventCheckSuite  = "check_suite"
	EventCheckRun    = "check_run"
)

// SupportedEvent reports an event the platform processes; others are acknowledged and dropped.
func SupportedEvent(event string) bool {
	switch event {
	case EventPing, EventPush, EventPullRequest, EventCheckSuite, EventCheckRun:
		return true
	}
	return false
}

// GitHubEvent is the compact form of a webhook delivery kept in the inbox: only what workflows need, no secrets and
// bounded in size, whatever GitHub sent.
type GitHubEvent struct {
	Event          string `json:"event"`
	Action         string `json:"action,omitempty"`
	Repository     string `json:"repository,omitempty"` // owner/name
	InstallationID int64  `json:"installationId,omitempty"`
	Branch         string `json:"branch,omitempty"`      // push: the pushed branch; pull_request/check_suite: the head branch
	Base           string `json:"base,omitempty"`        // pull_request: the target branch
	HeadSHA        string `json:"headSha,omitempty"`     // push: "after"; pull_request/checks: the head commit
	PullRequest    int    `json:"pullRequest,omitempty"` // pull_request; check_suite: the first PR of the suite
	Merged         bool   `json:"merged,omitempty"`
	Status         string `json:"status,omitempty"`     // checks: queued | in_progress | completed
	Conclusion     string `json:"conclusion,omitempty"` // checks: success | failure | ...
	Name           string `json:"name,omitempty"`       // check_run name
	// Delivery is the webhook delivery id, set by the inbox handler (not stored in the payload).
	Delivery string `json:"-"`
}

type ghRef struct {
	Ref string `json:"ref"`
	SHA string `json:"sha"`
}

type ghPayload struct {
	Action     string `json:"action"`
	Ref        string `json:"ref"`
	After      string `json:"after"`
	Repository *struct {
		FullName string `json:"full_name"`
	} `json:"repository"`
	Installation *struct {
		ID int64 `json:"id"`
	} `json:"installation"`
	PullRequest *struct {
		Number int   `json:"number"`
		Merged bool  `json:"merged"`
		Head   ghRef `json:"head"`
		Base   ghRef `json:"base"`
	} `json:"pull_request"`
	CheckSuite *struct {
		HeadBranch   string `json:"head_branch"`
		HeadSHA      string `json:"head_sha"`
		Status       string `json:"status"`
		Conclusion   string `json:"conclusion"`
		PullRequests []struct {
			Number int `json:"number"`
		} `json:"pull_requests"`
	} `json:"check_suite"`
	CheckRun *struct {
		Name       string `json:"name"`
		HeadSHA    string `json:"head_sha"`
		Status     string `json:"status"`
		Conclusion string `json:"conclusion"`
	} `json:"check_run"`
}

// ParseGitHubEvent reduces a verified webhook body of a supported event to a GitHubEvent. Every event but ping
// must name its repository.
func ParseGitHubEvent(event string, body []byte) (GitHubEvent, error) {
	if !SupportedEvent(event) {
		return GitHubEvent{}, invalid("event", "event_unsupported")
	}
	var p ghPayload
	if err := json.Unmarshal(body, &p); err != nil {
		return GitHubEvent{}, invalid("payload", "payload_format")
	}
	e := GitHubEvent{Event: event, Action: short(p.Action)}
	if p.Repository != nil {
		e.Repository = short(p.Repository.FullName)
	}
	if p.Installation != nil {
		e.InstallationID = p.Installation.ID
	}
	switch event {
	case EventPush:
		e.Branch, e.HeadSHA = short(strings.TrimPrefix(p.Ref, "refs/heads/")), short(p.After)
	case EventPullRequest:
		if p.PullRequest != nil {
			e.PullRequest, e.Merged = p.PullRequest.Number, p.PullRequest.Merged
			e.Branch, e.Base, e.HeadSHA = short(p.PullRequest.Head.Ref), short(p.PullRequest.Base.Ref), short(p.PullRequest.Head.SHA)
		}
	case EventCheckSuite:
		if p.CheckSuite != nil {
			e.Branch, e.HeadSHA = short(p.CheckSuite.HeadBranch), short(p.CheckSuite.HeadSHA)
			e.Status, e.Conclusion = short(p.CheckSuite.Status), short(p.CheckSuite.Conclusion)
			if len(p.CheckSuite.PullRequests) > 0 && p.CheckSuite.PullRequests[0].Number > 0 {
				e.PullRequest = p.CheckSuite.PullRequests[0].Number
			}
		}
	case EventCheckRun:
		if p.CheckRun != nil {
			e.Name, e.HeadSHA = short(p.CheckRun.Name), short(p.CheckRun.HeadSHA)
			e.Status, e.Conclusion = short(p.CheckRun.Status), short(p.CheckRun.Conclusion)
		}
	}
	if event != EventPing && e.Repository == "" {
		return GitHubEvent{}, invalid("payload", "repository_required")
	}
	return e, nil
}

func short(s string) string { return truncate(strings.TrimSpace(s), 200) }

// CIOutcome is what a webhook event says about CI for the Alert Center (KIN-60).
type CIOutcome int

const (
	CINone   CIOutcome = iota // not a CI result the Alert Center follows
	CIFailed                  // a completed check suite failed or timed out
	CIPassed                  // a completed check suite succeeded
	CIClosed                  // a pull request was closed: its CI no longer matters
)

// CIOutcomeOf classifies a completed check suite on the repository's integration branch or on a pull request.
// Other conclusions (cancelled, neutral, skipped, action_required, stale) neither raise nor resolve an alert.
func CIOutcomeOf(r Repository, e GitHubEvent) CIOutcome {
	if e.Event == EventPullRequest && e.Action == "closed" && e.PullRequest > 0 {
		return CIClosed
	}
	if e.Event != EventCheckSuite || e.Action != "completed" {
		return CINone
	}
	if e.PullRequest <= 0 && e.Branch != r.integrationBranch() {
		return CINone
	}
	switch e.Conclusion {
	case "failure", "timed_out":
		return CIFailed
	case "success":
		return CIPassed
	}
	return CINone
}

func (r Repository) integrationBranch() string {
	if r.IntegrationBranch == "" {
		return DefaultIntegrationBranch
	}
	return r.IntegrationBranch
}

// CIPullRequest is the PR a CI outcome belongs to, 0 for the integration branch itself: a suite on the
// integration branch is about that branch even when the branch heads a PR (e.g. dev → main).
func CIPullRequest(r Repository, e GitHubEvent) int {
	if e.Event == EventCheckSuite && e.Branch == r.integrationBranch() {
		return 0
	}
	return e.PullRequest
}

// PullRequestInput is a pull request the platform opens (KIN-36): Head (a feature/ branch of the same repository)
// into Base (the integration branch, never main/master).
type PullRequestInput struct {
	Base  string
	Head  string
	Title string
	Body  string
}

// PullRequestRef is an open pull request; Reused when it was open already.
type PullRequestRef struct {
	Number int
	URL    string
	Base   string
	Reused bool
}
