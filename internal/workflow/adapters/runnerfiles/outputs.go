package runnerfiles

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/workflow/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// Agent artifact uploads (KIN-131): POST protocol.OutputsPath with the attempt's upload token (SignOutputs, added
// to execution.assign right before it is sent, never stored). The body is streamed to the artifact store; the
// manifest (size = Content-Length, name and SHA-256 in headers) is checked against the bytes.

// uploadTimeout bounds one upload (a 50 MiB file over a slow link).
const uploadTimeout = 15 * time.Minute

// Outputs is the workflow's artifact store.
type Outputs interface {
	StoreArtifact(ctx context.Context, at app.ArtifactAttempt, m app.ArtifactManifest, body io.Reader) (domain.Artifact, error)
	ArtifactLimitsInUse() domain.ArtifactLimits
}

var outputStatus = map[string]int{
	domain.ArtifactFileTooLarge:    http.StatusRequestEntityTooLarge,
	domain.ArtifactAttemptTooLarge: http.StatusRequestEntityTooLarge,
	domain.ArtifactTooManyFiles:    http.StatusUnprocessableEntity,
	domain.ArtifactEmpty:           http.StatusUnprocessableEntity,
	domain.ArtifactChecksum:        http.StatusUnprocessableEntity,
	domain.ArtifactInvalidManifest: http.StatusUnprocessableEntity,
	domain.ArtifactUploadBusy:      http.StatusTooManyRequests,
	domain.ArtifactQuotaExceeded:   http.StatusInsufficientStorage,
}

func refuse(w http.ResponseWriter, e *domain.ArtifactError) {
	code, ok := outputStatus[e.Code]
	if !ok {
		code = http.StatusUnprocessableEntity
	}
	httpx.WriteJSON(w, code, protocol.OutputRefused{Error: e.Code, Message: e.Error(), Limit: e.Limit})
}

func (h *Handler) upload(w http.ResponseWriter, r *http.Request) {
	tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	g, err := h.Signer.VerifyOutputs(tok)
	if !ok || err != nil {
		httpx.WriteError(w, http.StatusUnauthorized, "invalid_token", "invalid or expired upload token")
		return
	}
	name, nerr := url.QueryUnescape(r.Header.Get(protocol.OutputNameHeader))
	m := app.ArtifactManifest{Name: name, Size: r.ContentLength, SHA256: r.Header.Get(protocol.OutputSHA256Header)}
	switch lim := h.Outputs.ArtifactLimitsInUse(); {
	case m.Size == 0:
		refuse(w, &domain.ArtifactError{Code: domain.ArtifactEmpty})
		return
	case m.Size > lim.MaxFileBytes:
		refuse(w, &domain.ArtifactError{Code: domain.ArtifactFileTooLarge, Limit: lim.MaxFileBytes})
		return
	case nerr != nil || domain.ValidArtifactManifest(m.Size, m.SHA256) != nil:
		refuse(w, &domain.ArtifactError{Code: domain.ArtifactInvalidManifest})
		return
	}
	rc := http.NewResponseController(w)
	end := time.Now().Add(uploadTimeout)
	_ = rc.SetReadDeadline(end) // the server's 30 s read timeout is for JSON requests
	_ = rc.SetWriteDeadline(end)
	a, err := h.Outputs.StoreArtifact(r.Context(), app.ArtifactAttempt{Runner: g.Runner, Step: g.Step, Fence: g.Fence}, m,
		http.MaxBytesReader(w, r.Body, m.Size))
	var ae *domain.ArtifactError
	switch {
	case err == nil:
		httpx.WriteJSON(w, http.StatusCreated, protocol.OutputStored{ID: a.ID, Name: a.Name, Kind: string(a.Kind), Size: a.Size})
	case errors.As(err, &ae):
		refuse(w, ae)
	case errors.Is(err, domain.ErrStaleFence), errors.Is(err, domain.ErrNotFound):
		httpx.WriteError(w, http.StatusConflict, "stale_fence", "the attempt is no longer current")
	case errors.Is(err, app.ErrArtifactsUnavailable):
		httpx.WriteError(w, http.StatusServiceUnavailable, "artifacts_unavailable", "agent artifacts are not configured")
	default:
		if h.Logger != nil {
			h.Logger.Error("storing an agent artifact", "runner", g.Runner, "step", g.Step, "fence", g.Fence, "err", err)
		}
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "internal error")
	}
}
