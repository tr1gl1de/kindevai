package github

import (
	"context"
	"net/http"
	"net/url"
	"strconv"

	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
)

type pullJSON struct {
	Number  int    `json:"number"`
	HTMLURL string `json:"html_url"`
	Title   string `json:"title"`
	Body    string `json:"body"`
	Base    struct {
		Ref string `json:"ref"`
	} `json:"base"`
}

func (p pullJSON) ref(reused bool) domain.PullRequestRef {
	return domain.PullRequestRef{Number: p.Number, URL: p.HTMLURL, Base: p.Base.Ref, Reused: reused}
}

// OpenPullRequest opens the pull request of in.Head into in.Base with the installation token tok, or returns the
// open pull request of the head branch (KIN-36: idempotent, so an outbox redelivery never opens a second one). A
// protected base is refused before anything is sent (and again by the transport guard).
func (c *Client) OpenPullRequest(ctx context.Context, tok domain.Secret, owner, name string, in domain.PullRequestInput) (domain.PullRequestRef, error) {
	if err := domain.GuardBranch(in.Base); err != nil {
		return domain.PullRequestRef{}, err
	}
	if p, ok, err := c.findPullRequest(ctx, tok, owner, name, in.Head, in.Base); err != nil || ok {
		if err == nil {
			err = c.refreshPullText(ctx, tok, owner, name, p, in)
		}
		return p.ref(true), err
	}
	var created pullJSON
	code, err := c.call(ctx, http.MethodPost, repoPath(owner, name)+"/pulls", tok.Reveal(), map[string]any{
		"title": in.Title, "head": in.Head, "base": in.Base, "body": in.Body, "maintainer_can_modify": false,
	}, &created, http.StatusCreated)
	if code != http.StatusUnprocessableEntity {
		if err != nil {
			return domain.PullRequestRef{}, err
		}
		return created.ref(false), nil
	}
	// 422: one exists already (a concurrent create, or one into another base), or GitHub refused the pull request
	// (no commits, bad head).
	if p, ok, err := c.findPullRequest(ctx, tok, owner, name, in.Head, in.Base); err != nil || ok {
		if err == nil {
			err = c.refreshPullText(ctx, tok, owner, name, p, in)
		}
		return p.ref(true), err
	}
	return domain.PullRequestRef{}, &failure{"unprocessable", "GitHub refused the pull request (HTTP 422)"}
}

// openPullRequest finds the open pull request whose head is branch of the repository itself and whose base is base
// (one someone opened into another base is never adopted).
func (c *Client) openPullRequest(ctx context.Context, tok domain.Secret, owner, name, branch, base string) (domain.PullRequestRef, bool, error) {
	p, ok, err := c.findPullRequest(ctx, tok, owner, name, branch, base)
	if err != nil || !ok {
		return domain.PullRequestRef{}, false, err
	}
	return p.ref(true), true, nil
}

// refreshPullText writes in's title and description into the reused pull request p (KIN-438: a fix round's agent
// proposed new text) while its text is still exactly what the platform wrote; a person's edit is left alone. The
// links section is kept; base and state are never part of the request.
func (c *Client) refreshPullText(ctx context.Context, tok domain.Secret, owner, name string, p pullJSON, in domain.PullRequestInput) error {
	if !domain.PullTextIsOurs(p.Title, p.Body) || domain.PullTextIsOurs(in.Title, p.Body) && p.Title == in.Title {
		return nil
	}
	_, err := c.call(ctx, http.MethodPatch, repoPath(owner, name)+"/pulls/"+strconv.Itoa(p.Number), tok.Reveal(),
		map[string]any{"title": in.Title, "body": domain.UpdatedPullBody(p.Body, in.Body)}, nil, http.StatusOK)
	return err
}

// findPullRequest is openPullRequest with the pull request's title and description.
func (c *Client) findPullRequest(ctx context.Context, tok domain.Secret, owner, name, branch, base string) (pullJSON, bool, error) {
	q := url.Values{"state": {"open"}, "head": {owner + ":" + branch}, "base": {base}, "per_page": {"5"}}
	var found list[pullJSON]
	if _, err := c.call(ctx, http.MethodGet, repoPath(owner, name)+"/pulls?"+q.Encode(), tok.Reveal(), nil, &found,
		http.StatusOK); err != nil {
		return pullJSON{}, false, err
	}
	for _, p := range found.Items {
		if p.Base.Ref == base {
			return p, true, nil
		}
	}
	return pullJSON{}, false, nil
}

// SetPullRequestSection puts text between the platform's marks in the body of pull request number and leaves the rest of the
// body as it is (KIN-326). Nothing is sent when the section already says so; base and state are never part of the request. GitHub
// has no conditional update: an edit saved between the read and the write, a moment apart, would be lost.
func (c *Client) SetPullRequestSection(ctx context.Context, tok domain.Secret, owner, name string, number int, text string) error {
	var cur struct {
		Body string `json:"body"`
	}
	path := repoPath(owner, name) + "/pulls/" + strconv.Itoa(number)
	if _, err := c.call(ctx, http.MethodGet, path, tok.Reveal(), nil, &cur, http.StatusOK); err != nil {
		return err
	}
	body := domain.WithSection(cur.Body, text)
	if domain.SameText(cur.Body, body) {
		return nil
	}
	_, err := c.call(ctx, http.MethodPatch, path, tok.Reveal(), map[string]any{"body": body}, nil, http.StatusOK)
	return err
}
