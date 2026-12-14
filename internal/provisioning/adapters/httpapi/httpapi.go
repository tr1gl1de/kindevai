// Package httpapi is the provisioning HTTP API (KIN-210, KB KIN-A-31 §5), Owner only:
//
//	POST /api/provisioning/hostkey                 read a server's host key (no login) and compare it
//	POST /api/provisioning/known-hosts             confirm the fingerprint the Owner checked
//	POST /api/provisioning/known-hosts/forget      forget a confirmed key (e.g. after a reinstall)
//	POST /api/provisioning/jobs                    start a job: connect, preflight, plan (credentials in the body)
//	GET  /api/provisioning/jobs                    the latest jobs
//	GET  /api/provisioning/jobs/{id}               one job
//	GET  /api/provisioning/jobs/{id}/events        server-sent events: the job after every change
//	POST /api/provisioning/jobs/{id}/confirm       install the plan (step-up "provision:<id>")
//	POST /api/provisioning/jobs/{id}/cancel        cancel before the install and drop the credentials
//
// Credentials arrive only in the job request body; no response, log line or error ever carries them.
package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
	"github.com/tr1gl1de/kindevai/internal/provisioning/app"
	"github.com/tr1gl1de/kindevai/internal/provisioning/domain"
)

// StepUpFunc guards a handler with a fresh step-up for the request's scope (identity's RequireStepUp, KIN-137).
type StepUpFunc func(scope func(*http.Request) string, next http.Handler) http.Handler

// Handler serves the provisioning API.
type Handler struct {
	Service *app.Service
	StepUp  StepUpFunc
	Logger  *slog.Logger
	// Heartbeat is how often the events stream sends a comment to keep proxies from closing it (default 20 s).
	Heartbeat time.Duration
}

// Register implements server.Module.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/provisioning/hostkey", h.scan)
	mux.HandleFunc("POST /api/provisioning/known-hosts", h.confirmKey)
	mux.HandleFunc("POST /api/provisioning/known-hosts/forget", h.forgetKey)
	mux.HandleFunc("POST /api/provisioning/jobs", h.start)
	mux.HandleFunc("GET /api/provisioning/jobs", h.list)
	mux.HandleFunc("GET /api/provisioning/jobs/{id}", h.get)
	mux.HandleFunc("GET /api/provisioning/jobs/{id}/events", h.events)
	mux.HandleFunc("POST /api/provisioning/jobs/{id}/confirm", h.confirm)
	mux.HandleFunc("POST /api/provisioning/jobs/{id}/cancel", h.cancel)
}

// ConfirmScope is the step-up scope of installing job id.
func ConfirmScope(id string) string { return "provision:" + id }

func principal(w http.ResponseWriter, r *http.Request) (auth.Principal, bool) {
	p, ok := auth.FromContext(r.Context())
	if !ok {
		httpx.WriteError(w, http.StatusUnauthorized, "unauthenticated", "login required")
		return p, false
	}
	if !p.Owner {
		httpx.WriteError(w, http.StatusForbidden, "forbidden", "only the Owner provisions servers")
		return p, false
	}
	return p, true
}

func (h *Handler) fail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, domain.ErrForbidden):
		httpx.WriteError(w, http.StatusForbidden, "forbidden", "only the Owner provisions servers")
	case errors.Is(err, domain.ErrInvalidTarget), errors.Is(err, domain.ErrInvalidCredentials),
		errors.Is(err, domain.ErrInvalidHostKey):
		httpx.WriteError(w, http.StatusBadRequest, "invalid", err.Error())
	case errors.Is(err, domain.ErrHostKeyMismatch):
		httpx.WriteError(w, http.StatusConflict, "host_key_mismatch", err.Error())
	case errors.Is(err, domain.ErrHostKeyUnknown):
		httpx.WriteError(w, http.StatusConflict, "host_key_unconfirmed", err.Error())
	case errors.Is(err, domain.ErrNotFound):
		httpx.WriteError(w, http.StatusNotFound, "not_found", "no such provisioning job or host")
	case errors.Is(err, domain.ErrJobState):
		httpx.WriteError(w, http.StatusConflict, "job_state", err.Error())
	case errors.Is(err, domain.ErrDangerousNotOK):
		httpx.WriteError(w, http.StatusConflict, "confirm_dangerous", err.Error())
	case errors.Is(err, domain.ErrDockerAccessNotOK):
		httpx.WriteError(w, http.StatusConflict, "confirm_docker_access", err.Error())
	case errors.Is(err, domain.ErrUnsupportedHost):
		httpx.WriteError(w, http.StatusConflict, "unsupported_host", err.Error())
	case errors.Is(err, domain.ErrBusy):
		httpx.WriteError(w, http.StatusTooManyRequests, "busy", err.Error())
	case errors.Is(err, domain.ErrNoServerURL):
		httpx.WriteError(w, http.StatusConflict, "no_public_url", err.Error())
	default:
		// Connection errors name the address only; they carry no credential (none is involved before a job).
		h.logger().Warn("provisioning request failed", "err", err)
		httpx.WriteError(w, http.StatusBadGateway, "unreachable", "the server could not be reached over SSH")
	}
}

func (h *Handler) logger() *slog.Logger {
	if h.Logger == nil {
		return slog.New(slog.DiscardHandler)
	}
	return h.Logger
}

// HostKeyRequest names a server.
type HostKeyRequest struct {
	Host string `json:"host"`
	Port int    `json:"port"`
}

// HostKeyView is a scanned key.
type HostKeyView struct {
	Host        string     `json:"host"`
	Port        int        `json:"port"`
	KeyType     string     `json:"keyType"`
	Fingerprint string     `json:"fingerprint"`
	Match       string     `json:"match"` // new, match or mismatch
	Confirmed   *KnownView `json:"confirmed,omitempty"`
}

// KnownView is a confirmed key.
type KnownView struct {
	Host        string    `json:"host"`
	Port        int       `json:"port"`
	KeyType     string    `json:"keyType"`
	Fingerprint string    `json:"fingerprint"`
	ConfirmedAt time.Time `json:"confirmedAt"`
}

func knownView(k domain.KnownHost) *KnownView {
	return &KnownView{Host: k.Host, Port: k.Port, KeyType: k.Key.Type, Fingerprint: k.Key.Fingerprint, ConfirmedAt: k.ConfirmedAt}
}

func (h *Handler) scan(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var req HostKeyRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	sk, err := h.Service.ScanHostKey(r.Context(), p, req.Host, req.Port)
	if err != nil {
		h.fail(w, err)
		return
	}
	v := HostKeyView{Host: sk.Host, Port: sk.Port, KeyType: sk.Key.Type, Fingerprint: sk.Key.Fingerprint, Match: sk.Match()}
	if sk.Known != nil {
		v.Confirmed = knownView(*sk.Known)
	}
	httpx.WriteJSON(w, http.StatusOK, v)
}

// ConfirmKeyRequest is the fingerprint the Owner checked.
type ConfirmKeyRequest struct {
	Host        string `json:"host"`
	Port        int    `json:"port"`
	KeyType     string `json:"keyType"`
	Fingerprint string `json:"fingerprint"`
}

func (h *Handler) confirmKey(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var req ConfirmKeyRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	kh, err := h.Service.ConfirmHostKey(r.Context(), p, req.Host, req.Port, domain.HostKey{Type: req.KeyType, Fingerprint: req.Fingerprint})
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, knownView(kh))
}

func (h *Handler) forgetKey(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var req HostKeyRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	if err := h.Service.ForgetHostKey(r.Context(), p, req.Host, req.Port); err != nil {
		h.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// StartRequest starts a job. The secrets are used for this job only and never stored.
type StartRequest struct {
	Host         string `json:"host"`
	Port         int    `json:"port"`
	User         string `json:"user"`
	Auth         string `json:"auth"` // password or key
	Password     string `json:"password,omitempty"`
	PrivateKey   string `json:"privateKey,omitempty"`
	Passphrase   string `json:"passphrase,omitempty"`
	SudoPassword string `json:"sudoPassword,omitempty"`
}

func (h *Handler) start(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var req StartRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	t, err := domain.NewTarget(req.Host, req.Port, req.User)
	if err != nil {
		h.fail(w, err)
		return
	}
	c, err := domain.NewCredentials(domain.AuthMethod(req.Auth), req.Password, req.PrivateKey, req.Passphrase, req.SudoPassword)
	if err != nil {
		h.fail(w, err)
		return
	}
	j, err := h.Service.Start(r.Context(), p, t, c)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusAccepted, jobView(j))
}

// JobView is a job as the API shows it.
type JobView struct {
	ID         string            `json:"id"`
	Host       string            `json:"host"`
	Port       int               `json:"port"`
	User       string            `json:"user"`
	Auth       string            `json:"auth"`
	Privilege  string            `json:"privilege,omitempty"`
	Status     string            `json:"status"`
	Preflight  *domain.Preflight `json:"preflight,omitempty"`
	Plan       *domain.Plan      `json:"plan,omitempty"`
	ErrorCode  string            `json:"errorCode,omitempty"`
	Error      string            `json:"error,omitempty"`
	TokenID    string            `json:"enrollmentTokenId,omitempty"`
	Log        []string          `json:"log"`
	CreatedAt  time.Time         `json:"createdAt"`
	UpdatedAt  time.Time         `json:"updatedAt"`
	FinishedAt *time.Time        `json:"finishedAt,omitempty"`
}

func jobView(j domain.Job) JobView {
	lg := j.Log
	if lg == nil {
		lg = []string{}
	}
	return JobView{ID: j.ID, Host: j.Target.Host, Port: j.Target.Port, User: j.Target.User, Auth: string(j.Auth),
		Privilege: string(j.Privilege), Status: string(j.Status), Preflight: j.Preflight, Plan: j.Plan,
		ErrorCode: j.ErrorCode, Error: j.Error, TokenID: j.TokenID, Log: lg, CreatedAt: j.CreatedAt,
		UpdatedAt: j.UpdatedAt, FinishedAt: j.FinishedAt}
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	jobs, err := h.Service.List(r.Context(), p)
	if err != nil {
		h.fail(w, err)
		return
	}
	out := make([]JobView, 0, len(jobs))
	for _, j := range jobs {
		out = append(out, jobView(j))
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"jobs": out})
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	j, err := h.Service.Job(r.Context(), p, r.PathValue("id"))
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, jobView(j))
}

// events streams the job (event "job", the JobView as data) on every change until it ends or the client leaves.
func (h *Handler) events(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	ch, stop := h.Service.Subscribe(id)
	defer stop()
	j, err := h.Service.Job(r.Context(), p, id)
	if err != nil {
		h.fail(w, err)
		return
	}
	rc := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	beat := h.Heartbeat
	if beat <= 0 {
		beat = 20 * time.Second
	}
	tick := time.NewTicker(beat)
	defer tick.Stop()
	send := func(j domain.Job) bool {
		b, err := json.Marshal(jobView(j))
		if err != nil {
			return false
		}
		_ = rc.SetWriteDeadline(time.Now().Add(10 * time.Second))
		if _, err := fmt.Fprintf(w, "event: job\ndata: %s\n\n", b); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	if !send(j) {
		return
	}
	for !j.Status.Final() {
		select {
		case <-r.Context().Done():
			return
		case <-tick.C:
			_ = rc.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if _, err := fmt.Fprint(w, ": keep-alive\n\n"); err != nil || rc.Flush() != nil {
				return
			}
		case <-ch:
			if j, err = h.Service.Job(r.Context(), p, id); err != nil || !send(j) {
				return
			}
		}
	}
}

// ConfirmRequest confirms the plan; ConfirmDangerous is the separate confirmation of the system-changing steps,
// ConfirmDockerAccess that of the runner's access to Docker (KIN-317).
type ConfirmRequest struct {
	ConfirmDangerous    bool `json:"confirmDangerous"`
	ConfirmDockerAccess bool `json:"confirmDockerAccess"`
}

func (h *Handler) confirm(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var req ConfirmRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	id := r.PathValue("id")
	consent := domain.Consent{Dangerous: req.ConfirmDangerous, DockerAccess: req.ConfirmDockerAccess}
	if err := h.Service.CheckConfirm(r.Context(), p, id, consent); err != nil { // before the step-up
		h.fail(w, err)
		return
	}
	if h.StepUp == nil { // fail closed
		httpx.WriteError(w, http.StatusForbidden, "step_up_required", "step-up confirmation is not available")
		return
	}
	h.StepUp(func(*http.Request) string { return ConfirmScope(id) }, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		j, err := h.Service.Confirm(r.Context(), p, id, consent)
		if err != nil {
			h.fail(w, err)
			return
		}
		httpx.WriteJSON(w, http.StatusAccepted, jobView(j))
	})).ServeHTTP(w, r)
}

func (h *Handler) cancel(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	j, err := h.Service.Cancel(r.Context(), p, r.PathValue("id"))
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, jobView(j))
}
