package github

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
)

// CreateBranch creates branch at the head of the repository's default branch with the installation token tok (KIN-308).
// GitHub's "create a reference" never moves one that exists; that answer is read as "it is there". main/master are
// refused before anything is sent (and again by the transport guard).
func (c *Client) CreateBranch(ctx context.Context, tok domain.Secret, owner, name, branch string) domain.BranchCreation {
	if err := domain.GuardBranch(branch); err != nil {
		return domain.BranchCreation{CheckResult: result(err)}
	}
	var repo struct {
		DefaultBranch string `json:"default_branch"`
	}
	if _, err := c.call(ctx, http.MethodGet, repoPath(owner, name), tok.Reveal(), nil, &repo, http.StatusOK); err != nil {
		return domain.BranchCreation{CheckResult: result(err)}
	}
	out := domain.BranchCreation{From: repo.DefaultBranch}
	var head struct {
		Object struct {
			SHA string `json:"sha"`
		} `json:"object"`
	}
	// A repository without a commit has no default branch to start from: 409 "Git Repository is empty", or 404.
	code, err := c.call(ctx, http.MethodGet, repoPath(owner, name)+"/git/ref/heads/"+escapeRef(repo.DefaultBranch), tok.Reveal(), nil, &head,
		http.StatusOK, http.StatusNotFound, http.StatusConflict)
	if err != nil {
		out.CheckResult = result(err)
		return out
	}
	if code != http.StatusOK || head.Object.SHA == "" {
		out.Code = "empty_repository"
		return out
	}
	out.SHA = head.Object.SHA
	code, err = c.call(ctx, http.MethodPost, repoPath(owner, name)+"/git/refs", tok.Reveal(),
		map[string]any{"ref": "refs/heads/" + branch, "sha": out.SHA}, nil, http.StatusCreated)
	if err == nil {
		out.OK, out.Created = true, true
		return out
	}
	out.CheckResult = result(err)
	if code != http.StatusUnprocessableEntity {
		return out
	}
	// 422: the branch exists, or GitHub refused it (a rule of the repository, a branch dev/x in the way of dev).
	got, rerr := c.call(ctx, http.MethodGet, repoPath(owner, name)+"/branches/"+url.PathEscape(branch), tok.Reveal(), nil, nil,
		http.StatusOK, http.StatusNotFound)
	if rerr == nil && got == http.StatusOK {
		out.CheckResult = domain.CheckResult{OK: true}
		out.From, out.SHA = "", "" // it was made by someone else, from wherever
	}
	return out
}

// escapeRef escapes a branch name for a git/ref path, which takes its slashes as they are.
func escapeRef(branch string) string {
	return strings.ReplaceAll(url.PathEscape(branch), "%2F", "/")
}
