package github

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
)

// Redirects (KIN-362). GitHub answers 301 in two unrelated cases, and neither is an outage:
//
//   - a renamed branch: GET /repos/{o}/{r}/branches/{old} points at /repos/{o}/{r}/branches/{new}. Only this endpoint does
//     so; the others say 404 or 422 for the old name.
//   - a renamed or transferred repository: every path below /repos/{o}/{r} points at the same path below
//     /repositories/{id}; a write gets 307.
//
// The client never follows either: what a redirect leads to was not asked for, a write must not land elsewhere, and the
// guard knows /repos paths only.

const (
	notRecognised = -1 // a redirect GitHub does not document
	branchRenamed = 0  // any other value is the id of the repository
)

var (
	branchPathRE     = regexp.MustCompile(`(?i)^(/repos/[^/]+/[^/]+)/branches/[^/]+$`) // as the client asks: slashes escaped
	newBranchPathRE  = regexp.MustCompile(`(?i)^(/repos/[^/]+/[^/]+)/branches/[^/].*$`)
	repositoryPathRE = regexp.MustCompile(`^/repositories/([1-9][0-9]{0,17})(/.*)?$`)
)

// redirect says what a redirect answer to r means: branchRenamed, the id of the repository that has another name now, or
// notRecognised. Only a location on the configured API counts.
func (c *Client) redirect(r *http.Request, location string) int64 {
	to, err := r.URL.Parse(location)
	base, berr := url.Parse(c.base())
	if location == "" || err != nil || berr != nil || to.Scheme != r.URL.Scheme || !strings.EqualFold(to.Host, r.URL.Host) || to.User != nil {
		return notRecognised
	}
	prefix := strings.TrimRight(base.EscapedPath(), "/")
	asked, ok1 := strings.CutPrefix(r.URL.EscapedPath(), prefix)
	target, ok2 := strings.CutPrefix(to.EscapedPath(), prefix)
	if !ok1 || !ok2 || !strings.HasPrefix(asked, "/repos/") {
		return notRecognised
	}
	if m := repositoryPathRE.FindStringSubmatch(target); m != nil {
		id, err := strconv.ParseInt(m[1], 10, 64)
		if err != nil {
			return notRecognised
		}
		return id
	}
	from, at := branchPathRE.FindStringSubmatch(asked), newBranchPathRE.FindStringSubmatch(target)
	if r.Method == http.MethodGet && from != nil && at != nil && strings.EqualFold(from[1], at[1]) && asked != target {
		return branchRenamed
	}
	return notRecognised
}

// movedError is the failure of a call to a repository that has another name now; id is the repository's own.
type movedError struct {
	*failure
	id int64
}

func (e *movedError) Unwrap() error { return e.failure }

func redirectFailure(to int64, status string) error {
	if to > 0 {
		return &movedError{&failure{"renamed", "the repository was renamed or moved on GitHub; connect it under its new name on the project's page (" +
			status + ")"}, to}
	}
	return &failure{"redirected", status}
}

// newName is the owner/name repository id has now, "" when the App is not installed on it there. It reads by the id, with
// a token that covers this repository only and may read nothing but its metadata.
func (c *Client) newName(ctx context.Context, creds app.AppCredentials, id int64) (string, error) {
	jwt, err := AppJWT(creds, c.now())
	if err != nil {
		return "", err
	}
	var inst struct {
		ID int64 `json:"id"`
	}
	code, err := c.call(ctx, http.MethodGet, "/repositories/"+strconv.FormatInt(id, 10)+"/installation", jwt, nil, &inst,
		http.StatusOK, http.StatusNotFound)
	if err != nil || code == http.StatusNotFound || inst.ID == 0 {
		return "", err
	}
	tok, err := c.mint(ctx, creds, tokenKey{inst: inst.ID, repoID: id, kind: "metadata"},
		map[string]any{"repository_ids": []int64{id}, "permissions": listPermissions})
	if err != nil {
		return "", err
	}
	r, err := c.RepositoryByID(ctx, tok, id)
	if err != nil {
		return "", err
	}
	// The name is shown and offered to the Owner: only the form GitHub gives names counts.
	named, err := domain.NewRepository("", "", r.Owner, r.Name, "", c.now())
	if err != nil || r.ID != id {
		return "", &failure{"bad_response", "no usable repository name"}
	}
	return named.FullName(), nil
}
