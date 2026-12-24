// Package httpapi exposes the integrations context to the Owner: the YouTrack connection and the GitHub App under
// /api/integrations and each project's YouTrack binding and repository registry under
// /api/projects/{id}/... It also receives GitHub webhooks (POST /api/webhooks/github, public, authenticated by
// their HMAC signature). Credentials are write-only: requests may carry them, responses only say whether one is set
// and when it changed. Every response is Cache-Control: no-store.
package httpapi

import (
	"cmp"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"time"

	"github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
	"github.com/tr1gl1de/kindevai/internal/platform/ratelimit"
)

// Handler serves the integrations API.
type Handler struct {
	Service *app.Service
	GitHub  *app.GitHubService // nil: the GitHub routes answer 404
	Logger  *slog.Logger
	// StepUp guards creating the GitHub App from a manifest and letting agents read a project's other repositories (nil: refused); SessionHash names the caller's session.
	StepUp      StepUpFunc
	SessionHash func(*http.Request) []byte

	WebhookLimiter  *ratelimit.Limiter // GitHub deliveries per client address; nil = unlimited
	WebhookSlotWait time.Duration      // how long a delivery waits for a slot; 0 = webhookSlotWait

	slots webhookSlots // bounds webhook bodies held in memory at once
}

var signatureRE = regexp.MustCompile(`^sha256=[0-9a-fA-F]{64}$`)

// MaxWebhookBytes bounds a webhook body read into memory (GitHub caps deliveries at 25 MB; the platform's events
// are far smaller, a bigger push is refused with 413 and can be reconciled later).
const MaxWebhookBytes = 5 << 20

// SecretMeta is what the API tells about a credential.
type SecretMeta struct {
	Set       bool       `json:"set"`
	UpdatedAt *time.Time `json:"updatedAt"`
}

// Check is the last connection test.
type Check struct {
	Status      string     `json:"status"` // none | pending | ok | failed
	Code        string     `json:"code,omitempty"`
	Detail      string     `json:"detail,omitempty"`
	RequestedAt *time.Time `json:"requestedAt"`
	CheckedAt   *time.Time `json:"checkedAt"`
}

// YouTrack is the installation's YouTrack connection.
type YouTrack struct {
	BaseURL   string     `json:"baseUrl"`
	Token     SecretMeta `json:"token"`
	UpdatedAt time.Time  `json:"updatedAt"`
	Check     Check      `json:"check"`
	// Candidate are new settings that YouTrack has not accepted (yet); the ones above stay in use until it does (KIN-589).
	Candidate *YouTrackCandidate `json:"candidate"`
	// Projects are linked to a YouTrack project, so a change of the connection touches them.
	Projects []YouTrackLinkedProject `json:"projects"`
}

// YouTrackCandidate is a new address or token under test; Check.Status is pending or failed.
type YouTrackCandidate struct {
	BaseURL string `json:"baseUrl"`
	Check   Check  `json:"check"`
}

// YouTrackLinkedProject is a project with the short name of its YouTrack project.
type YouTrackLinkedProject struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	ShortName string `json:"shortName"`
}

// GitHub is the installation's GitHub App.
type GitHub struct {
	AppID          int64      `json:"appId"`
	PrivateKey     SecretMeta `json:"privateKey"`
	WebhookSecret  SecretMeta `json:"webhookSecret"`
	UpdatedAt      time.Time  `json:"updatedAt"`
	Check          Check      `json:"check"`
	LastDeliveryAt *time.Time `json:"lastDeliveryAt"`
	LastEvent      string     `json:"lastEvent,omitempty"`
	Slug           string     `json:"slug,omitempty"` // github.com/apps/<slug>
	// Installations as of the last successful test; null: not read yet (KIN-280).
	Installations []Installation `json:"installations"`
	// Candidate is a new App or key that GitHub has not accepted (yet) or that waits for the Owner; the ones above stay in
	// use until then (KIN-613).
	Candidate *GitHubCandidate `json:"candidate"`
}

// GitHubCandidate is a new App or key: being tested, waiting because repositories would lose access, or refused (see
// Check.Code). Its credentials are never shown.
type GitHubCandidate struct {
	AppID         int64              `json:"appId"`
	Slug          string             `json:"slug,omitempty"`
	State         string             `json:"state"` // testing | waiting | refused
	Check         Check              `json:"check"`
	WebhookSecret bool               `json:"webhookSecret"`        // a webhook secret waits with it
	WaitsUntil    *time.Time         `json:"waitsUntil,omitempty"` // then the key is deleted
	Losing        []LosingRepository `json:"losing"`
	Switching     bool               `json:"switching"` // tested to take over: the Owner agreed to Losing
	Changed       bool               `json:"changed"`   // that test found more, so the App still waits
}

// LosingRepository would lose access with the new App.
type LosingRepository struct {
	FullName string   `json:"fullName"`
	Project  string   `json:"project,omitempty"`
	Reason   string   `json:"reason"`            // not_installed | suspended | permission_missing | runners | unchecked
	Missing  []string `json:"missing,omitempty"` // permissions, with permission_missing
	New      bool     `json:"new,omitempty"`     // not among the ones the Owner agreed to (see Changed)
}

// GitHubCandidateRequest names the waiting App; Losing (to use it) is what the Owner saw and agreed to.
type GitHubCandidateRequest struct {
	AppID  int64              `json:"appId"`
	Losing []LosingRepository `json:"losing,omitempty"`
}

// Installation is an account the App is installed on.
type Installation struct {
	Account   string   `json:"account"`
	URL       string   `json:"url,omitempty"`
	Suspended bool     `json:"suspended"`
	Missing   []string `json:"missing"` // permissions not granted: contents | pull_requests | checks | metadata
	Runners   bool     `json:"runners"` // Administration granted
}

// GitHubRequest is PUT /api/integrations/github; an empty privateKey or webhookSecret keeps the stored one.
type GitHubRequest struct {
	AppID         string `json:"appId"`
	PrivateKey    string `json:"privateKey"`    //nolint:gosec // G117: write-only input, never serialised in a response
	WebhookSecret string `json:"webhookSecret"` //nolint:gosec // G117: write-only input, never serialised in a response
}

// Integrations is GET /api/integrations; YouTrack and GitHub are null when not configured.
type Integrations struct {
	YouTrack *YouTrack `json:"youtrack"`
	GitHub   *GitHub   `json:"github"`
}

// YouTrackRequest is PUT /api/integrations/youtrack; an empty token keeps the stored one.
type YouTrackRequest struct {
	BaseURL string `json:"baseUrl"`
	Token   string `json:"token"` //nolint:gosec // G117: write-only input, never serialised in a response
}

// Repository is a registered repository.
type Repository struct {
	ID                string     `json:"id"`
	Owner             string     `json:"owner"`
	Name              string     `json:"name"`
	FullName          string     `json:"fullName"`
	IntegrationBranch string     `json:"integrationBranch"`
	TestCommand       string     `json:"testCommand"`
	Role              string     `json:"role"`        // "" or one of domain.RepositoryRoles
	Description       string     `json:"description"` // the Owner's or, with descriptionFromGithub, GitHub's
	DescriptionFromGH bool       `json:"descriptionFromGithub"`
	Main              bool       `json:"main"`
	ProtectedBranches []string   `json:"protectedBranches"`
	CreatedAt         time.Time  `json:"createdAt"`
	UpdatedAt         time.Time  `json:"updatedAt"`
	GitHub            RepoGitHub `json:"github"`
}

// RepoGitHub is what the App last read from GitHub about a repository.
type RepoGitHub struct {
	Installed     bool     `json:"installed"`
	DefaultBranch string   `json:"defaultBranch"`
	Protection    string   `json:"protection"`    // unknown | protected | unprotected
	Unprotected   []string `json:"unprotected"`   // existing main/master without a ruleset or branch protection
	NoBranchRules bool     `json:"noBranchRules"` // unprotected because GitHub offers no branch rules on this plan (KIN-319)
	BranchMissing bool     `json:"branchMissing"` // the integration branch is not on GitHub (KIN-282)
	// BranchError is why the platform could not create it when the Owner asked (KIN-308): a code as in sync.
	BranchError string `json:"branchError,omitempty"`
	Sync        Check  `json:"sync"`
}

// ProjectIntegrations is a project's integration settings; YouTrackProject is "" when unbound.
type ProjectIntegrations struct {
	ProjectID       string `json:"projectId"`
	YouTrackProject string `json:"youtrackProject"`
	// YouTrackLink is whether YouTrack has that project (KIN-321): found | missing | pending | unverified; "" when unbound.
	YouTrackLink string `json:"youtrackLink"`
	// BoardAccess is who sees the issues on the board (KIN-377): owner | members; "" when unbound.
	BoardAccess  string       `json:"boardAccess"`
	Repositories []Repository `json:"repositories"`
}

// ShortNameRequest binds (or with "" unbinds) a YouTrack project. BoardAccess says who sees its issues in the panel: owner |
// members; left out, a new link is the Owner's and a kept one stays as it is (KIN-377).
type ShortNameRequest struct {
	ShortName   string `json:"shortName"`
	BoardAccess string `json:"boardAccess,omitempty"`
}

// RepositoryRequest registers a repository; an empty branch means "dev".
type RepositoryRequest struct {
	Owner             string `json:"owner"`
	Name              string `json:"name"`
	IntegrationBranch string `json:"integrationBranch"`
	Role              string `json:"role,omitempty"`
}

// RepositoryBatchRequest registers several repositories, all or none (KIN-323).
type RepositoryBatchRequest struct {
	Repositories []RepositoryRequest `json:"repositories"`
}

// RepositoryBatch is its answer.
type RepositoryBatch struct {
	Repositories []Repository `json:"repositories"`
}

// repositoryError is an error of a batch with the repository it is about.
type repositoryError struct {
	httpx.ErrorBody
	Repository string `json:"repository"`
}

// BranchRequest changes a repository's integration branch and, when present, its test command (KIN-35), role, description
// and whether it is the project's main one (KIN-323).
type BranchRequest struct {
	IntegrationBranch string  `json:"integrationBranch"`
	TestCommand       *string `json:"testCommand,omitempty"`
	Role              *string `json:"role,omitempty"`
	Description       *string `json:"description,omitempty"`
	Main              *bool   `json:"main,omitempty"`
}

// Register mounts the routes.
func (h *Handler) Register(mux httpx.Router) {
	mux.HandleFunc("GET /api/integrations", h.get)
	mux.HandleFunc("PUT /api/integrations/youtrack", h.putYouTrack)
	mux.HandleFunc("DELETE /api/integrations/youtrack", h.deleteYouTrack)
	mux.HandleFunc("POST /api/integrations/youtrack/check", h.checkYouTrack)
	mux.HandleFunc("GET /api/integrations/youtrack/projects", h.youtrackProjects)
	mux.HandleFunc("POST /api/integrations/youtrack/projects/refresh", h.refreshYouTrackProjects)
	mux.HandleFunc("GET /api/projects/{id}/integrations", h.project)
	mux.HandleFunc("PUT /api/projects/{id}/integrations/youtrack", h.bind)
	mux.HandleFunc("POST /api/projects/{id}/repositories", h.addRepo)
	mux.HandleFunc("POST /api/projects/{id}/repositories/batch", h.addRepos)
	mux.HandleFunc("PUT /api/projects/{id}/repositories/{repo}", h.updateRepo)
	mux.HandleFunc("DELETE /api/projects/{id}/repositories/{repo}", h.removeRepo)
	mux.HandleFunc("PUT /api/integrations/github", h.putGitHub)
	mux.HandleFunc("DELETE /api/integrations/github", h.deleteGitHub)
	mux.HandleFunc("POST /api/integrations/github/check", h.checkGitHub)
	mux.HandleFunc("POST /api/integrations/github/candidate/use", h.useGitHubCandidate)
	mux.HandleFunc("POST /api/integrations/github/candidate/check", h.checkGitHubCandidate)
	mux.HandleFunc("POST /api/integrations/github/candidate/discard", h.discardGitHubCandidate)
	mux.HandleFunc("POST /api/projects/{id}/repositories/{repo}/sync", h.syncRepo)
	mux.HandleFunc("POST /api/projects/{id}/repositories/{repo}/branch", h.createBranch)
	mux.HandleFunc("GET /api/projects/{id}/read-access", h.readAccess)
	mux.HandleFunc("PUT /api/projects/{id}/read-access", h.setReadAccess)
	mux.HandleFunc("POST /api/webhooks/github", h.webhook)
	h.registerManifest(mux)
}

func (h *Handler) logger() *slog.Logger {
	if h.Logger == nil {
		return slog.New(slog.DiscardHandler)
	}
	return h.Logger
}

// principal returns the caller; the identity middleware already rejects anonymous calls, this is defence in depth.
func principal(w http.ResponseWriter, r *http.Request) (auth.Principal, bool) {
	w.Header().Set("Cache-Control", "no-store")
	p, ok := auth.FromContext(r.Context())
	if !ok {
		httpx.WriteError(w, http.StatusUnauthorized, "unauthenticated", "login required")
	}
	return p, ok
}

func (h *Handler) fail(w http.ResponseWriter, err error) {
	var ve *domain.ValidationError
	switch {
	case errors.Is(err, app.ErrPasswordCheckLimited):
		w.Header().Set("Retry-After", "60")
		httpx.WriteError(w, http.StatusTooManyRequests, "rate_limited", "too many requests, try again later")
	case errors.Is(err, domain.ErrForbidden):
		httpx.WriteError(w, http.StatusForbidden, "forbidden", "not allowed")
	case errors.Is(err, domain.ErrNotFound):
		httpx.WriteError(w, http.StatusNotFound, "not_found", "project or repository not found")
	case errors.Is(err, domain.ErrNotConfigured):
		httpx.WriteError(w, http.StatusConflict, "not_configured", "the integration is not configured")
	case errors.Is(err, domain.ErrSecretNotSet):
		httpx.WriteError(w, http.StatusConflict, "not_configured", "the credential is not set")
	case errors.Is(err, domain.ErrRepositoryExists):
		httpx.WriteJSON(w, http.StatusConflict, httpx.ErrorBody{Error: "repository_exists", Message: "repository already registered", Field: "name"})
	case errors.Is(err, domain.ErrShortNameTaken):
		httpx.WriteJSON(w, http.StatusConflict, httpx.ErrorBody{Error: "short_name_taken", Message: "YouTrack project already bound", Field: "shortName"})
	case errors.Is(err, domain.ErrYouTrackProjectUnknown):
		httpx.WriteJSON(w, http.StatusUnprocessableEntity, httpx.ErrorBody{Error: "youtrack_project_unknown", Message: "the YouTrack token sees no such project", Field: "shortName"})
	case errors.Is(err, domain.ErrYouTrackProjectsPending):
		httpx.WriteJSON(w, http.StatusConflict, httpx.ErrorBody{Error: "youtrack_projects_pending", Message: "the YouTrack projects are being read; try again in a moment", Field: "shortName"})
	case errors.Is(err, domain.ErrBranchChanged):
		httpx.WriteError(w, http.StatusConflict, "branch_changed", "the integration branch is not known to be missing; read the repository again")
	case errors.Is(err, domain.ErrCandidateChanged):
		httpx.WriteError(w, http.StatusConflict, "candidate_changed", "the new GitHub App changed since it was shown; look again")
	case errors.Is(err, domain.ErrProtectedBranch):
		httpx.WriteError(w, http.StatusForbidden, "branch_protected", "automation never writes to main or master")
	case errors.Is(err, domain.ErrActiveTasks):
		httpx.WriteError(w, http.StatusConflict, "active_tasks", "the project has active agent tasks")
	case errors.As(err, &ve):
		httpx.WriteJSON(w, http.StatusUnprocessableEntity, httpx.ErrorBody{Error: "validation", Message: ve.Code, Field: ve.Field})
	default:
		// Use-case errors never wrap credentials (they carry names and ids only).
		h.logger().Error("integrations API", "err", err)
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "internal error")
	}
}

func youtrackView(v app.YouTrackView) YouTrack {
	c := v.Connection
	out := YouTrack{BaseURL: c.BaseURL, UpdatedAt: c.UpdatedAt, Token: SecretMeta{Set: v.Token.Set}, Check: checkView(c.Check),
		Projects: make([]YouTrackLinkedProject, 0, len(v.Projects))}
	if v.Candidate != nil {
		out.Candidate = &YouTrackCandidate{BaseURL: v.Candidate.BaseURL, Check: checkView(v.Candidate.Check)}
	}
	for _, p := range v.Projects {
		out.Projects = append(out.Projects, YouTrackLinkedProject{ID: p.ID, Name: p.Name, ShortName: p.ShortName})
	}
	if v.Token.Set {
		at := v.Token.UpdatedAt
		out.Token.UpdatedAt = &at
	}
	return out
}

func checkView(c domain.Check) Check {
	status := c.Status
	if status == "" {
		status = domain.CheckNone
	}
	return Check{Status: string(status), Code: c.Code, Detail: c.Detail, RequestedAt: c.RequestedAt, CheckedAt: c.CheckedAt}
}

func repoView(r domain.Repository) Repository {
	g := r.GitHub
	protection := g.Protection
	if protection == "" {
		protection = domain.ProtectionUnknown
	}
	unprotected := g.Unprotected
	if unprotected == nil {
		unprotected = []string{}
	}
	return Repository{ID: r.ID, Owner: r.Owner, Name: r.Name, FullName: r.FullName(), IntegrationBranch: r.IntegrationBranch,
		TestCommand: r.TestCommand, Role: string(r.Role), Description: r.Description(),
		DescriptionFromGH: r.OwnDescription == nil && r.GitHub.Description != "", Main: r.Main, ProtectedBranches: r.ProtectedBranches(), CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
		GitHub: RepoGitHub{Installed: g.InstallationID != 0, DefaultBranch: g.DefaultBranch, Protection: string(protection),
			Unprotected: unprotected, NoBranchRules: g.NoBranchRules, BranchMissing: g.BranchMissing, BranchError: g.BranchError, Sync: checkView(g.Sync)}}
}

func githubView(v app.GitHubView) GitHub {
	meta := func(m domain.SecretMeta) SecretMeta {
		out := SecretMeta{Set: m.Set}
		if m.Set {
			at := m.UpdatedAt
			out.UpdatedAt = &at
		}
		return out
	}
	var installations []Installation
	if v.App.Installations != nil {
		installations = make([]Installation, 0, len(v.App.Installations))
		for _, i := range v.App.Installations {
			installations = append(installations, Installation{Account: i.Account, URL: i.URL, Suspended: i.Suspended,
				Missing: append([]string{}, i.Missing...), Runners: i.Runners})
		}
	}
	return GitHub{Candidate: githubCandidateView(v.Candidate), Slug: v.App.Slug, Installations: installations, AppID: v.App.AppID, PrivateKey: meta(v.PrivateKey), WebhookSecret: meta(v.WebhookSecret),
		UpdatedAt: v.App.UpdatedAt, Check: checkView(v.App.Check), LastDeliveryAt: v.App.LastDeliveryAt, LastEvent: v.App.LastEvent}
}

func githubCandidateView(v *app.GitHubCandidateView) *GitHubCandidate {
	if v == nil {
		return nil
	}
	out := &GitHubCandidate{AppID: v.App.AppID, Slug: v.App.Slug, State: string(v.State()), Check: checkView(v.App.Check),
		WebhookSecret: v.WebhookSecret, Switching: v.Switching(), Changed: v.Outdated(), Losing: make([]LosingRepository, 0, len(v.Losing))}
	if v.AcceptedAt != nil {
		until := v.AcceptedAt.Add(domain.CandidateWait)
		out.WaitsUntil = &until
	}
	for _, l := range v.Losing {
		out.Losing = append(out.Losing, LosingRepository{FullName: l.FullName, Project: l.Project, Reason: string(l.Reason), Missing: l.Missing, New: l.New})
	}
	return out
}

func projectView(p app.ProjectIntegrations) ProjectIntegrations {
	out := ProjectIntegrations{ProjectID: p.Project.ID, YouTrackProject: p.YouTrackProject, BoardAccess: string(p.BoardAccess),
		YouTrackLink: string(p.YouTrackLink), Repositories: make([]Repository, 0, len(p.Repositories))}
	for _, r := range p.Repositories {
		out.Repositories = append(out.Repositories, repoView(r))
	}
	return out
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	v, err := h.Service.YouTrack(r.Context(), p)
	if err != nil {
		h.fail(w, err)
		return
	}
	out := Integrations{}
	if v != nil {
		yt := youtrackView(*v)
		out.YouTrack = &yt
	}
	if h.GitHub != nil {
		gv, err := h.GitHub.GitHub(r.Context(), p)
		if err != nil {
			h.fail(w, err)
			return
		}
		if gv != nil {
			g := githubView(*gv)
			out.GitHub = &g
		}
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (h *Handler) putYouTrack(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var req YouTrackRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	if err := h.Service.CheckConfigureYouTrack(p, req.BaseURL, req.Token); err != nil { // KIN-441: before the step-up
		h.fail(w, err)
		return
	}
	confirm(w, r, h.StepUp, YouTrackSecretScope, func(w http.ResponseWriter, r *http.Request) {
		v, err := h.Service.ConfigureYouTrack(app.WithClient(r.Context(), httpx.ClientIP(r)), p, req.BaseURL, req.Token)
		if err != nil {
			h.fail(w, err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, youtrackView(v))
	})
}

func (h *Handler) deleteYouTrack(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	notFound := func(err error) error {
		if errors.Is(err, domain.ErrNotConfigured) {
			return domain.ErrNotFound
		}
		return err
	}
	if err := h.Service.CheckDisconnectYouTrack(r.Context(), p); err != nil { // KIN-441: before the step-up
		h.fail(w, notFound(err))
		return
	}
	confirm(w, r, h.StepUp, RemoveScope("youtrack"), func(w http.ResponseWriter, r *http.Request) {
		if err := h.Service.DisconnectYouTrack(r.Context(), p); err != nil {
			h.fail(w, notFound(err))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

func (h *Handler) checkYouTrack(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	v, err := h.Service.CheckYouTrack(r.Context(), p)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusAccepted, youtrackView(v))
}

func (h *Handler) project(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	v, err := h.Service.ProjectIntegrations(r.Context(), p, r.PathValue("id"))
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, projectView(v))
}

func (h *Handler) bind(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var req ShortNameRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	id := r.PathValue("id")
	l, err := h.Service.CheckBindYouTrackProject(r.Context(), p, id, req.ShortName, req.BoardAccess) // KIN-452
	if err != nil {
		h.fail(w, err)
		return
	}
	scope := YouTrackBindScope(id)
	if l == app.BindOpensBoard {
		scope = BoardAccessScope(id)
	}
	confirmIf(w, r, h.StepUp, l != app.BindNothing, scope, func(w http.ResponseWriter, r *http.Request) {
		v, err := h.Service.BindYouTrackProject(r.Context(), p, id, req.ShortName, req.BoardAccess)
		if err != nil {
			h.fail(w, err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, projectView(v))
	})
}

func (h *Handler) addRepo(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var req RepositoryRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	id := r.PathValue("id")
	in := app.RepositoryInput{Owner: req.Owner, Name: req.Name, IntegrationBranch: req.IntegrationBranch, Role: req.Role}
	if err := h.Service.CheckAddRepositories(r.Context(), p, id, []app.RepositoryInput{in}); err != nil { // KIN-441
		var be *domain.BatchError
		if errors.As(err, &be) {
			err = be.Err
		}
		h.fail(w, err)
		return
	}
	confirm(w, r, h.StepUp, RepositoryAddScope(id), func(w http.ResponseWriter, r *http.Request) {
		repo, err := h.Service.AddRepository(r.Context(), p, id, in)
		if err != nil {
			h.fail(w, err)
			return
		}
		httpx.WriteJSON(w, http.StatusCreated, repoView(repo))
	})
}

// addRepos registers several repositories at once; an error names the repository it is about.
func (h *Handler) addRepos(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var req RepositoryBatchRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	in := make([]app.RepositoryInput, 0, len(req.Repositories))
	for _, x := range req.Repositories {
		in = append(in, app.RepositoryInput{Owner: x.Owner, Name: x.Name, IntegrationBranch: x.IntegrationBranch, Role: x.Role})
	}
	id := r.PathValue("id")
	if h.failBatch(w, h.Service.CheckAddRepositories(r.Context(), p, id, in)) { // KIN-441: before the step-up
		return
	}
	confirm(w, r, h.StepUp, RepositoryAddScope(id), func(w http.ResponseWriter, r *http.Request) {
		repos, err := h.Service.AddRepositories(r.Context(), p, id, in)
		if h.failBatch(w, err) {
			return
		}
		h.writeBatch(w, repos)
	})
}

// failBatch answers the error of a batch of repositories, naming the repository it is about; false: no error.
func (h *Handler) failBatch(w http.ResponseWriter, err error) bool {
	var be *domain.BatchError
	var ve *domain.ValidationError
	switch {
	case errors.As(err, &be) && errors.Is(err, domain.ErrRepositoryExists):
		httpx.WriteJSON(w, http.StatusConflict, repositoryError{httpx.ErrorBody{Error: "repository_exists",
			Message: "repository already registered", Field: "repositories"}, be.Repository})
	case errors.As(err, &be) && errors.As(err, &ve):
		httpx.WriteJSON(w, http.StatusUnprocessableEntity, repositoryError{httpx.ErrorBody{Error: "validation", Message: ve.Code,
			Field: ve.Field}, be.Repository})
	case err != nil:
		h.fail(w, err)
	default:
		return false
	}
	return true
}

func (h *Handler) writeBatch(w http.ResponseWriter, repos []domain.Repository) {
	out := RepositoryBatch{Repositories: make([]Repository, 0, len(repos))}
	for _, repo := range repos {
		out.Repositories = append(out.Repositories, repoView(repo))
	}
	httpx.WriteJSON(w, http.StatusCreated, out)
}

func (h *Handler) updateRepo(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var req BranchRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	id, repoID := r.PathValue("id"), r.PathValue("repo")
	if err := h.Service.CheckRepository(r.Context(), p, id, repoID); err != nil { // KIN-441: before the step-up
		h.fail(w, err)
		return
	}
	confirm(w, r, h.StepUp, RepositoryUpdateScope(id, repoID), func(w http.ResponseWriter, r *http.Request) {
		repo, err := h.Service.UpdateRepository(r.Context(), p, id, repoID,
			app.RepositoryChange{IntegrationBranch: req.IntegrationBranch, TestCommand: req.TestCommand, Role: req.Role, Description: req.Description, Main: req.Main})
		if err != nil {
			h.fail(w, err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, repoView(repo))
	})
}

func (h *Handler) removeRepo(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	id, repoID := r.PathValue("id"), r.PathValue("repo")
	if err := h.Service.CheckRepository(r.Context(), p, id, repoID); err != nil { // KIN-441: before the step-up
		h.fail(w, err)
		return
	}
	confirm(w, r, h.StepUp, RepositoryRemoveScope(id, repoID), func(w http.ResponseWriter, r *http.Request) {
		if err := h.Service.RemoveRepository(r.Context(), p, id, repoID); err != nil {
			h.fail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

// github returns the GitHub service, or answers 404 when it is not wired.
func (h *Handler) github(w http.ResponseWriter) (*app.GitHubService, bool) {
	if h.GitHub == nil {
		httpx.WriteError(w, http.StatusNotFound, "not_found", "not found")
		return nil, false
	}
	return h.GitHub, true
}

func (h *Handler) putGitHub(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	gh, ok := h.github(w)
	if !ok {
		return
	}
	var req GitHubRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	in := app.GitHubInput{AppID: req.AppID, PrivateKey: req.PrivateKey, WebhookSecret: req.WebhookSecret}
	if err := gh.CheckConfigureGitHub(p, in); err != nil { // KIN-441: before the step-up
		h.fail(w, err)
		return
	}
	confirm(w, r, h.StepUp, GitHubSecretScope, func(w http.ResponseWriter, r *http.Request) {
		v, err := gh.ConfigureGitHub(r.Context(), p, in)
		if err != nil {
			h.fail(w, err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, githubView(v))
	})
}

func (h *Handler) deleteGitHub(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	gh, ok := h.github(w)
	if !ok {
		return
	}
	notFound := func(err error) error {
		if errors.Is(err, domain.ErrNotConfigured) {
			return domain.ErrNotFound
		}
		return err
	}
	if err := gh.CheckDisconnectGitHub(r.Context(), p); err != nil { // KIN-441: before the step-up
		h.fail(w, notFound(err))
		return
	}
	confirm(w, r, h.StepUp, RemoveScope("github"), func(w http.ResponseWriter, r *http.Request) {
		if err := gh.DisconnectGitHub(r.Context(), p); err != nil {
			h.fail(w, notFound(err))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

func (h *Handler) checkGitHub(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	gh, ok := h.github(w)
	if !ok {
		return
	}
	v, err := gh.CheckGitHub(r.Context(), p)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusAccepted, githubView(v))
}

// changeCandidate answers a decision about the waiting App (KIN-613) with the App in use after it. No step-up: the
// credentials were confirmed with one when they were entered.
func (h *Handler) changeCandidate(w http.ResponseWriter, r *http.Request, status int,
	change func(gh *app.GitHubService, p auth.Principal, req GitHubCandidateRequest) (app.GitHubView, error)) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	gh, ok := h.github(w)
	if !ok {
		return
	}
	var req GitHubCandidateRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	v, err := change(gh, p, req)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, status, githubView(v))
}

func (h *Handler) useGitHubCandidate(w http.ResponseWriter, r *http.Request) {
	h.changeCandidate(w, r, http.StatusAccepted, func(gh *app.GitHubService, p auth.Principal, req GitHubCandidateRequest) (app.GitHubView, error) {
		accepted := make([]domain.AcceptedLoss, 0, len(req.Losing))
		for _, l := range req.Losing {
			accepted = append(accepted, domain.AcceptedLoss{FullName: l.FullName, Reason: domain.AccessLoss(l.Reason), Missing: l.Missing})
		}
		return gh.UseGitHubCandidate(r.Context(), p, req.AppID, accepted)
	})
}

func (h *Handler) checkGitHubCandidate(w http.ResponseWriter, r *http.Request) {
	h.changeCandidate(w, r, http.StatusAccepted, func(gh *app.GitHubService, p auth.Principal, req GitHubCandidateRequest) (app.GitHubView, error) {
		return gh.CheckGitHubCandidate(r.Context(), p, req.AppID)
	})
}

func (h *Handler) discardGitHubCandidate(w http.ResponseWriter, r *http.Request) {
	h.changeCandidate(w, r, http.StatusOK, func(gh *app.GitHubService, p auth.Principal, req GitHubCandidateRequest) (app.GitHubView, error) {
		return gh.DiscardGitHubCandidate(r.Context(), p, req.AppID)
	})
}

func (h *Handler) syncRepo(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	gh, ok := h.github(w)
	if !ok {
		return
	}
	repo, err := gh.SyncRepository(r.Context(), p, r.PathValue("id"), r.PathValue("repo"))
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusAccepted, repoView(repo))
}

// CreateBranchRequest names the branch to create: the integration branch as the Owner saw it.
type CreateBranchRequest struct {
	Branch string `json:"branch"`
}

// createBranch has the platform create the missing integration branch (KIN-308); the answer is the repository being read
// again, with the outcome once that is done.
func (h *Handler) createBranch(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	gh, ok := h.github(w)
	if !ok {
		return
	}
	var req CreateBranchRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	repo, err := gh.CreateIntegrationBranch(r.Context(), p, r.PathValue("id"), r.PathValue("repo"), req.Branch)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusAccepted, repoView(repo))
}

// WebhookResponse acknowledges a delivery.
type WebhookResponse struct {
	Status string `json:"status"` // accepted | duplicate | ignored
}

// webhook receives a GitHub delivery. It needs no session: the HMAC signature over the body is the authentication,
// checked before anything else is done with the payload. 2xx is sent only once the event is durably stored.
func (h *Handler) webhook(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	gh, ok := h.github(w)
	if !ok {
		return
	}
	if h.WebhookLimiter != nil && !h.WebhookLimiter.Allow(httpx.ClientIP(r)) {
		httpx.WriteError(w, http.StatusTooManyRequests, "rate_limited", "too many requests, try again later")
		return
	}
	// Unsigned requests are refused before the body is read or the secret decrypted.
	if !signatureRE.MatchString(r.Header.Get("X-Hub-Signature-256")) {
		httpx.WriteError(w, http.StatusUnauthorized, "bad_signature", "signature invalid")
		return
	}
	wait, cancel := context.WithTimeout(r.Context(), cmp.Or(h.WebhookSlotWait, webhookSlotWait))
	release, ok := h.slots.acquire(wait, httpx.ClientIP(r))
	cancel()
	if !ok {
		w.Header().Set("Retry-After", "10")
		httpx.WriteError(w, http.StatusServiceUnavailable, "busy", "too many deliveries at once, try again later")
		return
	}
	defer release()
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxWebhookBytes))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			httpx.WriteError(w, http.StatusRequestEntityTooLarge, "too_large", "payload too large")
			return
		}
		httpx.WriteError(w, http.StatusBadRequest, "bad_request", "unreadable body")
		return
	}
	out, err := gh.ReceiveWebhook(r.Context(), app.WebhookDelivery{ID: r.Header.Get("X-GitHub-Delivery"),
		Event: r.Header.Get("X-GitHub-Event"), Signature: r.Header.Get("X-Hub-Signature-256"), Body: body})
	var ve *domain.ValidationError
	switch {
	case errors.Is(err, domain.ErrBadSignature), errors.Is(err, domain.ErrNotConfigured):
		// The same answer either way: an unauthenticated caller does not learn whether the App is configured.
		reason := "bad signature"
		if errors.Is(err, domain.ErrNotConfigured) {
			reason = "no webhook secret configured"
		}
		h.logger().Warn("github webhook rejected", "reason", reason, "client", httpx.ClientIP(r))
		httpx.WriteError(w, http.StatusUnauthorized, "bad_signature", "signature invalid")
	case errors.As(err, &ve):
		httpx.WriteJSON(w, http.StatusBadRequest, httpx.ErrorBody{Error: "validation", Message: ve.Code, Field: ve.Field})
	case err != nil:
		h.logger().Error("github webhook", "err", err)
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "internal error")
	case out == app.WebhookAccepted:
		httpx.WriteJSON(w, http.StatusAccepted, WebhookResponse{Status: string(out)})
	default:
		httpx.WriteJSON(w, http.StatusOK, WebhookResponse{Status: string(out)})
	}
}
