package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/tr1gl1de/kindevai/internal/operations/app"
	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
	"github.com/tr1gl1de/kindevai/internal/platform/redact"
)

// FilesPath is where files are downloaded, by id (KIN-706): GET with the bearer token of the MCP endpoint.
const FilesPath = Path + "/artifacts/"

// A download may last minutes, so downloads take no slot of the calls: maxDownloads at once, maxPersonDownloads of them
// by the tokens of one person.
const (
	maxDownloads       = 4
	maxPersonDownloads = 2
)

// Files are the files a token may download.
type Files struct {
	// Operation is the read a download stands for: offered to the same tokens, admitted and recorded as that one.
	Operation string
	// Open opens the file with the person's rights of the moment and names its task in the call; the handler sends and
	// closes it. app.ErrNotFound is a bare 404; another *app.Refusal, about a file the person may see, a 403 that says why.
	// What it sends has left the panel like any answer of a tool: masked where it is text.
	Open func(ctx context.Context, c app.Subject, id string, call *app.Call) (http.Handler, error)
}

func (h *Handler) serveFile(w http.ResponseWriter, r *http.Request) {
	caller, leave, ok := h.admit(w, r, http.MethodGet, http.MethodHead)
	if !ok {
		return
	}
	leave() // counted by person below: a long download does not keep the token from its calls
	person := caller.Principal.UserID
	if !h.fetching.enter(person, maxPersonDownloads) {
		w.Header().Set("Retry-After", "5")
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}
	defer h.fetching.leave(person)
	select {
	case h.downloads <- struct{}{}:
		defer func() { <-h.downloads }()
	default:
		w.Header().Set("Retry-After", "5")
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	id := r.PathValue("id")
	args, err := json.Marshal(map[string]string{"id": id})
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	// The whole request's context: the file outlives the opening.
	opened, err := h.Operations.RunRead(r.Context(), caller, h.Files.Operation, args,
		func(ctx context.Context, c app.Subject, call *app.Call) (any, error) {
			return h.Files.Open(ctx, c, id, call)
		})
	var refused *app.Refusal
	switch {
	case errors.Is(err, app.ErrUnknownOperation), errors.Is(err, app.ErrNotFound):
		w.WriteHeader(http.StatusNotFound)
		return
	case errors.As(err, &refused):
		httpx.WriteError(w, http.StatusForbidden, "refused", redact.Outbound(refused.Message))
		return
	case err != nil:
		h.Logger.Error("mcp: opening a file", "err", err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	file, ok := opened.(http.Handler)
	if !ok { // a subject whose answers are shaped is offered no files
		w.WriteHeader(http.StatusNotFound)
		return
	}
	file.ServeHTTP(w, r)
}
