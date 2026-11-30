// Package runnerfiles serves plan chat attachments to runners (KIN-124). A chat turn's execution.assign lists the
// message's attachments; right before the command is sent the Control Plane adds a token per attachment (Sign),
// bound to the runner, the attempt (step, fence) and the attachment, valid for TokenTTL and never stored in the
// command log. The runner downloads GET protocol.AttachmentPath+id with "Authorization: Bearer <token>"; the
// endpoint is outside /api/ (no session) and serves a file only for a valid, unexpired token whose attempt is still
// current. The signing key lives in memory: after a restart the next send of the command carries new tokens.
package runnerfiles

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// TokenTTL is how long a download token is valid.
const TokenTTL = time.Hour

// downloadTimeout bounds one download (a 20 MiB file over a slow link).
const downloadTimeout = 15 * time.Minute

// ErrToken: the token is malformed, forged or expired.
var ErrToken = errors.New("invalid attachment token")

// Grant is what a token allows: Runner downloads Attachment for its attempt (Step, Fence) until Expires.
type Grant struct {
	Runner     string `json:"r"`
	Step       string `json:"s"`
	Fence      int64  `json:"f"`
	Attachment string `json:"a"`
	Expires    int64  `json:"e"` // unix seconds
}

// Signer makes and checks tokens with an HMAC-SHA256 key.
type Signer struct {
	key []byte
	Now func() time.Time
}

// NewSigner returns a signer with a fresh random key.
func NewSigner() (*Signer, error) {
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		return nil, fmt.Errorf("attachment token key: %w", err)
	}
	return &Signer{key: k, Now: time.Now}, nil
}

func (s *Signer) mac(payload string) []byte {
	m := hmac.New(sha256.New, s.key)
	m.Write([]byte("kindevai-runner-attachment/1\n" + payload))
	return m.Sum(nil)
}

// Sign returns a token for runner, the attempt and the attachment, valid for TokenTTL.
func (s *Signer) Sign(runner, step string, fence int64, attachment string) string {
	b, _ := json.Marshal(Grant{Runner: runner, Step: step, Fence: fence, Attachment: attachment,
		Expires: s.Now().Add(TokenTTL).Unix()}) // plain strings and numbers: cannot fail
	p := base64.RawURLEncoding.EncodeToString(b)
	return p + "." + base64.RawURLEncoding.EncodeToString(s.mac(p))
}

// Verify checks a token and returns its grant (ErrToken).
func (s *Signer) Verify(tok string) (Grant, error) {
	p, sig, ok := strings.Cut(tok, ".")
	if !ok || len(tok) > protocol.MaxAttachmentToken {
		return Grant{}, ErrToken
	}
	got, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil || !hmac.Equal(got, s.mac(p)) {
		return Grant{}, ErrToken
	}
	b, err := base64.RawURLEncoding.DecodeString(p)
	if err != nil {
		return Grant{}, ErrToken
	}
	var g Grant
	if err := json.Unmarshal(b, &g); err != nil || s.Now().Unix() >= g.Expires {
		return Grant{}, ErrToken
	}
	return g, nil
}

// Attachments are the workflow's: the current attempt check and the stored files.
type Attachments interface {
	// CurrentPlanningAttempt fails unless runner holds the attempt (step, fence) and it still runs (read only).
	CurrentPlanningAttempt(ctx context.Context, step, runner string, fence int64) error
	// RunnerAttachment opens a sent attachment.
	RunnerAttachment(ctx context.Context, id string) (domain.Attachment, io.ReadSeekCloser, error)
}

// Handler serves GET protocol.AttachmentPath{id}.
type Handler struct {
	Signer      *Signer
	Attachments Attachments
	Logger      *slog.Logger
}

// Register mounts the endpoint.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET "+protocol.AttachmentPath+"{id}", h.download)
}

func (h *Handler) download(w http.ResponseWriter, r *http.Request) {
	tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	g, err := h.Signer.Verify(tok)
	if !ok || err != nil || g.Attachment != r.PathValue("id") {
		httpx.WriteError(w, http.StatusUnauthorized, "invalid_token", "invalid or expired attachment token")
		return
	}
	if err := h.Attachments.CurrentPlanningAttempt(r.Context(), g.Step, g.Runner, g.Fence); err != nil {
		httpx.WriteError(w, http.StatusGone, "attempt_ended", "the attempt is no longer current")
		return
	}
	a, f, err := h.Attachments.RunnerAttachment(r.Context(), g.Attachment)
	if errors.Is(err, domain.ErrNotFound) {
		httpx.WriteError(w, http.StatusNotFound, "not_found", "attachment not found")
		return
	}
	if err != nil {
		if h.Logger != nil {
			h.Logger.Error("serving an attachment to a runner", "attachment", g.Attachment, "err", err)
		}
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "internal error")
		return
	}
	defer func() { _ = f.Close() }()
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(downloadTimeout))
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(a.Size, 10))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = io.Copy(w, io.LimitReader(f, a.Size))
}
