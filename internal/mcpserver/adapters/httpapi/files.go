package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/tr1gl1de/kindevai/internal/operations/app"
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
	// Open opens the file with the person's rights of the moment; the handler sends and closes it. A *app.Refusal: the
	// client gets a 404 whatever it says.
	Open func(ctx context.Context, c app.Subject, id string) (http.Handler, error)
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
		func(ctx context.Context, c app.Subject) (any, error) { return h.Files.Open(ctx, c, id) })
	var refused *app.Refusal
	switch {
	case errors.Is(err, app.ErrUnknownOperation), errors.As(err, &refused):
		w.WriteHeader(http.StatusNotFound)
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
