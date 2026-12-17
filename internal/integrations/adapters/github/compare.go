package github

import (
	"context"
	"net/http"
	"net/url"

	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
)

// ContainsCommit reports whether branch contains the commit sha (KIN-477: the evidence of a tracker action): GitHub's
// comparison of the branch with the commit finds nothing ahead of it ("behind" or "identical"). An unknown commit (404)
// is not on the branch. The second page of one commit is asked for, so the answer carries neither the file list nor
// the commits, whatever the distance.
func (c *Client) ContainsCommit(ctx context.Context, tok domain.Secret, owner, name, branch, sha string) (bool, error) {
	var cmp struct {
		Status  string `json:"status"`
		AheadBy int    `json:"ahead_by"`
	}
	code, err := c.call(ctx, http.MethodGet, repoPath(owner, name)+"/compare/"+escapeRef(branch)+"..."+url.PathEscape(sha)+
		"?page=2&per_page=1", tok.Reveal(), nil, &cmp, http.StatusOK, http.StatusNotFound)
	if err != nil || code == http.StatusNotFound {
		return false, err
	}
	return (cmp.Status == "behind" || cmp.Status == "identical") && cmp.AheadBy == 0, nil
}

// CommitMessage reads the message of the commit sha (KIN-477: whether the evidence names the issue) from the git data
// API, which carries no file list. An unknown commit (404, 422) has none.
func (c *Client) CommitMessage(ctx context.Context, tok domain.Secret, owner, name, sha string) (string, bool, error) {
	var commit struct {
		Message string `json:"message"`
	}
	code, err := c.call(ctx, http.MethodGet, repoPath(owner, name)+"/git/commits/"+url.PathEscape(sha), tok.Reveal(), nil, &commit,
		http.StatusOK, http.StatusNotFound, http.StatusUnprocessableEntity)
	if err != nil || code != http.StatusOK {
		return "", false, err
	}
	return commit.Message, true, nil
}
