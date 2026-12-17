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
	code, err := c.call(ctx, http.MethodGet, repoPath(owner, name)+"/compare/"+url.PathEscape(branch)+"..."+url.PathEscape(sha)+
		"?page=2&per_page=1", tok.Reveal(), nil, &cmp, http.StatusOK, http.StatusNotFound)
	if err != nil || code == http.StatusNotFound {
		return false, err
	}
	return (cmp.Status == "behind" || cmp.Status == "identical") && cmp.AheadBy == 0, nil
}
