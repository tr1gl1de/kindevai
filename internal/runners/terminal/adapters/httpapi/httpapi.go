// Package httpapi is the browser side of the runner terminal (KIN-139): the WebSocket an Owner's xterm.js (KIN-140)
// talks to, the runner page's list of open sessions with a kill button, and the recordings' download. It is the
// only caller of app.Broker.Open: a session exists only because an authenticated Owner, from this very origin and
// with a fresh step-up for terminal:<runner>, asked for it.
//
// WebSocket protocol on GET /api/runners/{id}/terminal?cols=&rows=:
//   - client → server: binary frames are keystrokes; text frames are JSON {"type":"resize","cols":n,"rows":n},
//     {"type":"input","data":"…"} (text input, e.g. the Mini App's extra keys) or {"type":"close"}.
//   - server → client: binary frames are terminal output; text frames are JSON {"type":"opened",…} first,
//     {"type":"warning","reason":"idle_timeout|max_duration","secondsLeft":n} a minute before the session is ended,
//     and {"type":"exit","reason":"…","code":n} last (then the socket closes).
package httpapi

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runners/terminal/adapters/recording"
	"github.com/tr1gl1de/kindevai/internal/runners/terminal/app"
	"github.com/tr1gl1de/kindevai/internal/runners/terminal/domain"
)

// StepUpFunc guards a handler with a fresh step-up for the request's scope (identity's RequireStepUp, KIN-137).
type StepUpFunc func(scope func(*http.Request) string, next http.Handler) http.Handler

// Handler serves the terminal endpoints.
type Handler struct {
	Broker *app.Broker
	// StepUp is required: without it every terminal request is refused with 403 step_up_required (fail closed).
	StepUp     StepUpFunc
	Recordings *recording.Store // nil: recording is off
	// PublicOrigins are the --public-url origins (normalised by protocol.Audience). Behind a reverse proxy that
	// rewrites Host the page's origin is one of these rather than the request's Host; either is accepted (KIN-140).
	PublicOrigins []string
	// WriteTimeout bounds each write to the browser (default 10s); a browser that does not read loses its session.
	WriteTimeout time.Duration
	Logger       *slog.Logger
}

// Scope is the step-up scope of a runner's terminal.
func Scope(runnerID string) string { return "terminal:" + runnerID }

// Register mounts the endpoints.
func (h *Handler) Register(mux httpx.Router) {
	mux.HandleFunc("GET /api/runners/{id}/terminal", h.connect)
	mux.HandleFunc("GET /api/runners/{id}/terminal/status", h.status)
	mux.HandleFunc("GET /api/runners/{id}/terminal/sessions", h.sessions)
	mux.HandleFunc("DELETE /api/runners/{id}/terminal/sessions/{session}", h.kill)
	mux.HandleFunc("GET /api/runners/{id}/terminal/recordings", h.recordings)
	mux.HandleFunc("GET /api/runners/{id}/terminal/recordings/{session}", h.download)
}

func (h *Handler) logger() *slog.Logger {
	if h.Logger == nil {
		return slog.New(slog.DiscardHandler)
	}
	return h.Logger
}

func owner(w http.ResponseWriter, r *http.Request) (auth.Principal, bool) {
	p, ok := auth.FromContext(r.Context())
	if !ok {
		httpx.WriteError(w, http.StatusUnauthorized, "unauthenticated", "login required")
		return p, false
	}
	if !p.Owner {
		httpx.WriteError(w, http.StatusForbidden, "forbidden", "only an Owner may use the runner terminal")
		return p, false
	}
	return p, true
}

// errorCode maps a broker error to an HTTP status and code.
func errorCode(err error) (int, string) {
	switch {
	case errors.Is(err, domain.ErrForbidden):
		return http.StatusForbidden, "forbidden"
	case errors.Is(err, domain.ErrNotFound):
		return http.StatusNotFound, "not_found"
	case errors.Is(err, domain.ErrOffline):
		return http.StatusConflict, "runner_offline"
	case errors.Is(err, domain.ErrUnavailable):
		return http.StatusConflict, "terminal_disabled"
	case errors.Is(err, domain.ErrRunnerBusy):
		return http.StatusConflict, "terminal_busy"
	case errors.Is(err, domain.ErrUserBusy):
		return http.StatusTooManyRequests, "terminal_user_limit"
	case errors.Is(err, domain.ErrInvalidSize):
		return http.StatusBadRequest, "invalid_size"
	case errors.Is(err, domain.ErrRecording):
		return http.StatusServiceUnavailable, "recording_unavailable"
	}
	return http.StatusInternalServerError, "internal"
}

func (h *Handler) fail(w http.ResponseWriter, err error) {
	status, code := errorCode(err)
	if status == http.StatusInternalServerError {
		h.logger().Error("runner terminal", "err", err)
	}
	msg := err.Error()
	if status == http.StatusInternalServerError {
		msg = "internal error"
	}
	httpx.WriteError(w, status, code, msg)
}

// StatusView answers whether a terminal could be opened now (before the step-up dialog).
type StatusView struct {
	Available bool   `json:"available"`
	Error     string `json:"error,omitempty"` // runner_offline, terminal_disabled, terminal_busy, terminal_user_limit
	Recording bool   `json:"recording"`       // sessions are recorded (--terminal-recording)
}

func (h *Handler) status(w http.ResponseWriter, r *http.Request) {
	p, ok := owner(w, r)
	if !ok {
		return
	}
	err := h.Broker.Precheck(r.Context(), p, r.PathValue("id"))
	status, code := errorCode(err)
	switch {
	case err == nil:
		httpx.WriteJSON(w, http.StatusOK, StatusView{Available: true, Recording: h.Recordings != nil})
	case status == http.StatusConflict || status == http.StatusTooManyRequests:
		httpx.WriteJSON(w, http.StatusOK, StatusView{Error: code, Recording: h.Recordings != nil})
	default:
		h.fail(w, err)
	}
}

// sameOrigin refuses cross-site WebSocket hijacking: a browser always sends Origin on a WebSocket handshake, and it
// must be this very origin (cookies alone would let any site open the Owner's terminal; GET skips the CSRF check).
// "This origin" is the request's own Host or one of the configured public origins (a proxy may rewrite Host).
func (h *Handler) sameOrigin(r *http.Request) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
		return false
	}
	o := r.Header.Get("Origin")
	if o == "" {
		return false
	}
	u, err := url.Parse(o)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return false
	}
	if strings.EqualFold(u.Host, r.Host) {
		return true
	}
	return slices.Contains(h.PublicOrigins, protocol.Audience(u.Scheme == "https", u.Host))
}

func size(r *http.Request) (int, int, bool) {
	q := r.URL.Query()
	cols, rows := 80, 24
	var err error
	if v := q.Get("cols"); v != "" {
		if cols, err = strconv.Atoi(v); err != nil {
			return 0, 0, false
		}
	}
	if v := q.Get("rows"); v != "" {
		if rows, err = strconv.Atoi(v); err != nil {
			return 0, 0, false
		}
	}
	return cols, rows, domain.ValidSize(cols, rows)
}

// connect: Owner → same origin → size → runner preconditions → step-up (consumed only now) → upgrade → open.
func (h *Handler) connect(w http.ResponseWriter, r *http.Request) {
	p, ok := owner(w, r)
	if !ok {
		return
	}
	if !h.sameOrigin(r) {
		httpx.WriteError(w, http.StatusForbidden, "cross_origin", "the terminal opens only from this site")
		return
	}
	cols, rows, ok := size(r)
	if !ok {
		h.fail(w, domain.ErrInvalidSize)
		return
	}
	runnerID := r.PathValue("id")
	if err := h.Broker.Precheck(r.Context(), p, runnerID); err != nil {
		h.fail(w, err)
		return
	}
	if h.StepUp == nil {
		httpx.WriteError(w, http.StatusForbidden, "step_up_required", "step-up confirmation is not available")
		return
	}
	h.StepUp(func(*http.Request) string { return Scope(runnerID) }, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.serve(w, r, p, runnerID, cols, rows)
	})).ServeHTTP(w, r)
}

func (h *Handler) writeTimeout() time.Duration {
	if h.WriteTimeout <= 0 {
		return 10 * time.Second
	}
	return h.WriteTimeout
}

// OpenedFrame is the first text frame of a session.
type OpenedFrame struct {
	Type               string `json:"type"` // "opened"
	Session            string `json:"session"`
	RunnerID           string `json:"runnerId"`
	Recording          bool   `json:"recording"`
	IdleTimeoutSeconds int    `json:"idleTimeoutSeconds"`
	MaxDurationSeconds int    `json:"maxDurationSeconds"`
	ExpiresAt          int64  `json:"expiresAt"` // unix seconds
}

// ClientFrame is a text frame from the browser.
type ClientFrame struct {
	Type string `json:"type"` // resize, input, close
	Cols int    `json:"cols,omitempty"`
	Rows int    `json:"rows,omitempty"`
	Data string `json:"data,omitempty"`
}

func (h *Handler) serve(w http.ResponseWriter, r *http.Request, p auth.Principal, runnerID string, cols, rows int) {
	// The server's read/write timeouts would kill a long-lived WebSocket; liveness is the session limits instead.
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Time{})
	_ = rc.SetWriteDeadline(time.Time{})
	// connect has checked Origin (Host or a public origin) before the step-up; coder/websocket would compare it with
	// Host alone and refuse a public origin behind a Host-rewriting proxy, so its own check is skipped here.
	c, err := websocket.Accept(hijackable{w}, r, &websocket.AcceptOptions{CompressionMode: websocket.CompressionDisabled,
		InsecureSkipVerify: true})
	if err != nil {
		h.logger().Warn("terminal websocket upgrade failed", "runner", runnerID, "err", err)
		return
	}
	defer func() { _ = c.CloseNow() }()
	c.SetReadLimit(protocol.MaxTerminalInput + 1024)
	ctx, cancel := context.WithCancel(context.WithoutCancel(r.Context()))
	defer cancel()
	lim := h.Broker.Limits
	if lim == (domain.Limits{}) {
		lim = domain.DefaultLimits()
	}
	client := &wsClient{c: c, timeout: h.writeTimeout(), limits: lim}
	handle, err := h.Broker.Open(ctx, app.OpenRequest{Actor: p, RunnerID: runnerID, ClientIP: httpx.ClientIP(r),
		Cols: cols, Rows: rows}, client)
	if err != nil {
		_, code := errorCode(err)
		if code == "internal" {
			h.logger().Error("opening runner terminal", "runner", runnerID, "err", err)
		}
		client.Exit(ctx, code, -1)
		return
	}
	reason := h.read(ctx, c, handle)
	handle.Close(reason)
	select { // let the session tell the browser why it ended before the socket goes
	case <-handle.Done():
	case <-time.After(h.writeTimeout()):
	}
}

// read relays the browser's frames until the socket ends; it returns the close reason.
func (h *Handler) read(ctx context.Context, c *websocket.Conn, handle *app.Handle) string {
	for {
		typ, data, err := c.Read(ctx)
		if err != nil {
			if websocket.CloseStatus(err) != -1 {
				return domain.ReasonClosed
			}
			return domain.ReasonClientGone
		}
		if typ == websocket.MessageBinary {
			if handle.Input(ctx, data) != nil {
				return domain.ReasonClosed
			}
			continue
		}
		var f ClientFrame
		if json.Unmarshal(data, &f) != nil {
			continue
		}
		switch f.Type {
		case "input":
			if handle.Input(ctx, []byte(f.Data)) != nil {
				return domain.ReasonClosed
			}
		case "resize":
			if err := handle.Resize(ctx, f.Cols, f.Rows); errors.Is(err, app.ErrClosed) {
				return domain.ReasonClosed
			}
		case "close":
			return domain.ReasonClosed
		}
	}
}

// wsClient is app.Client over the browser's WebSocket.
type wsClient struct {
	c       *websocket.Conn
	timeout time.Duration
	limits  domain.Limits
}

// Opened sends the first frame (before the runner is asked to start the shell, so nothing can precede it).
func (w *wsClient) Opened(ctx context.Context, s domain.Session, recording bool) error {
	return w.text(ctx, OpenedFrame{Type: "opened", Session: s.ID, RunnerID: s.RunnerID, Recording: recording,
		IdleTimeoutSeconds: int(w.limits.Idle / time.Second), MaxDurationSeconds: int(w.limits.Max / time.Second),
		ExpiresAt: s.OpenedAt.Add(w.limits.Max).Unix()})
}

func (w *wsClient) write(ctx context.Context, typ websocket.MessageType, b []byte) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), w.timeout)
	defer cancel()
	return w.c.Write(ctx, typ, b)
}

func (w *wsClient) text(ctx context.Context, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return w.write(ctx, websocket.MessageText, b)
}

func (w *wsClient) Output(ctx context.Context, data []byte) error {
	return w.write(ctx, websocket.MessageBinary, data)
}

func (w *wsClient) Warn(ctx context.Context, reason string, left time.Duration) error {
	return w.text(ctx, map[string]any{"type": "warning", "reason": reason, "secondsLeft": int(left.Round(time.Second) / time.Second)})
}

func (w *wsClient) Exit(ctx context.Context, reason string, code int) {
	_ = w.text(ctx, map[string]any{"type": "exit", "reason": reason, "code": code})
	_ = w.c.Close(websocket.StatusNormalClosure, reason)
}

// hijackable exposes the wrapped writers' Hijack (middlewares implement Unwrap) to the WebSocket library.
type hijackable struct{ http.ResponseWriter }

func (h hijackable) Hijack() (c net.Conn, b *bufio.ReadWriter, err error) {
	return http.NewResponseController(h.ResponseWriter).Hijack()
}

// SessionView is an open session on the runner page.
type SessionView struct {
	ID          string    `json:"id"`
	UserID      string    `json:"userId"`
	Login       string    `json:"login"`
	IP          string    `json:"ip"`
	OpenedAt    time.Time `json:"openedAt"`
	LastInputAt time.Time `json:"lastInputAt"`
	BytesIn     int64     `json:"bytesIn"`
	BytesOut    int64     `json:"bytesOut"`
}

func (h *Handler) sessions(w http.ResponseWriter, r *http.Request) {
	p, ok := owner(w, r)
	if !ok {
		return
	}
	list, err := h.Broker.List(p, r.PathValue("id"))
	if err != nil {
		h.fail(w, err)
		return
	}
	out := make([]SessionView, 0, len(list))
	for _, s := range list {
		out = append(out, SessionView{ID: s.ID, UserID: s.UserID, Login: s.Login, IP: s.ClientIP, OpenedAt: s.OpenedAt,
			LastInputAt: s.LastInput, BytesIn: s.BytesIn, BytesOut: s.BytesOut})
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (h *Handler) kill(w http.ResponseWriter, r *http.Request) {
	p, ok := owner(w, r)
	if !ok {
		return
	}
	if err := h.Broker.Kill(p, r.PathValue("id"), r.PathValue("session")); err != nil {
		h.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// RecordingView is a stored recording.
type RecordingView struct {
	Session    string    `json:"session"`
	Size       int64     `json:"size"`
	ModifiedAt time.Time `json:"modifiedAt"`
}

// RecordingsView lists a runner's recordings.
type RecordingsView struct {
	Enabled    bool            `json:"enabled"`
	Recordings []RecordingView `json:"recordings"`
}

func (h *Handler) recordings(w http.ResponseWriter, r *http.Request) {
	if _, ok := owner(w, r); !ok {
		return
	}
	out := RecordingsView{Enabled: h.Recordings != nil, Recordings: []RecordingView{}}
	if h.Recordings != nil {
		list, err := h.Recordings.List(r.PathValue("id"))
		if err != nil {
			h.fail(w, err)
			return
		}
		for _, i := range list {
			out.Recordings = append(out.Recordings, RecordingView(i))
		}
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (h *Handler) download(w http.ResponseWriter, r *http.Request) {
	if _, ok := owner(w, r); !ok {
		return
	}
	if h.Recordings == nil {
		httpx.WriteError(w, http.StatusNotFound, "not_found", "recording not found")
		return
	}
	runnerID, session := r.PathValue("id"), r.PathValue("session")
	f, err := h.Recordings.Open(runnerID, session)
	if err != nil {
		httpx.WriteError(w, http.StatusNotFound, "not_found", "recording not found")
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		h.fail(w, err)
		return
	}
	// A recording is up to 32 MiB: longer than the server's WriteTimeout on a slow link (KIN-635).
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(httpx.DownloadTimeout))
	// The length lets the client tell a cut download; a recording still being written stops at it.
	w.Header().Set("Content-Length", strconv.FormatInt(fi.Size(), 10))
	w.Header().Set("Content-Type", "application/x-asciicast")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="terminal-%s-%s.cast"`, runnerID, session))
	if _, err := io.CopyN(w, f, fi.Size()); err != nil {
		h.logger().Warn("sending terminal recording", "err", err)
	}
}
