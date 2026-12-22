package github

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
)

// maxCheckRuns bounds the check runs read per commit (one page; only titles and summaries are kept, KIN-106).
const maxCheckRuns = 100

// CheckRuns lists the latest check runs of commit sha (KIN-37), at most maxCheckRuns, and how many there are.
func (c *Client) CheckRuns(ctx context.Context, tok domain.Secret, owner, name, sha string) ([]domain.CheckRun, int, error) {
	q := url.Values{"filter": {"latest"}, "per_page": {strconv.Itoa(maxCheckRuns)}}
	out := list[struct {
		Name       string `json:"name"`
		Status     string `json:"status"`
		Conclusion string `json:"conclusion"`
		Output     struct {
			Title   string `json:"title"`
			Summary string `json:"summary"`
		} `json:"output"`
	}]{Key: "check_runs", Count: "total_count"}
	if _, err := c.call(ctx, http.MethodGet, repoPath(owner, name)+"/commits/"+url.PathEscape(sha)+"/check-runs?"+q.Encode(),
		tok.Reveal(), nil, &out, http.StatusOK); err != nil {
		return nil, 0, err
	}
	runs := make([]domain.CheckRun, 0, len(out.Items))
	for _, r := range out.Items {
		runs = append(runs, domain.CheckRun{Name: r.Name, Status: r.Status, Conclusion: r.Conclusion,
			Title: r.Output.Title, Summary: r.Output.Summary})
	}
	return runs, max(out.Total, len(runs)), nil
}

// CombinedStatus reads the combined commit status of sha (KIN-436): its state and how many statuses there are.
func (c *Client) CombinedStatus(ctx context.Context, tok domain.Secret, owner, name, sha string) (domain.CommitStatus, error) {
	var out struct {
		State string `json:"state"`
		Total int    `json:"total_count"`
	}
	if _, err := c.call(ctx, http.MethodGet, repoPath(owner, name)+"/commits/"+url.PathEscape(sha)+"/status?per_page=1",
		tok.Reveal(), nil, &out, http.StatusOK); err != nil {
		return domain.CommitStatus{}, err
	}
	return domain.CommitStatus{State: out.State, Total: out.Total}, nil
}

// PullRequest reads pull request number.
func (c *Client) PullRequest(ctx context.Context, tok domain.Secret, owner, name string, number int) (domain.PullRequestState, error) {
	var p struct {
		Number         int    `json:"number"`
		State          string `json:"state"`
		Merged         bool   `json:"merged"`
		MergeCommitSHA string `json:"merge_commit_sha"`
		MergeableState string `json:"mergeable_state"`
		URL            string `json:"html_url"`
		MergedBy       *struct {
			Login string `json:"login"`
			Type  string `json:"type"`
		} `json:"merged_by"`
		Head ghRef `json:"head"`
		Base ghRef `json:"base"`
	}
	if _, err := c.call(ctx, http.MethodGet, repoPath(owner, name)+"/pulls/"+strconv.Itoa(number), tok.Reveal(), nil, &p,
		http.StatusOK); err != nil {
		return domain.PullRequestState{}, err
	}
	st := domain.PullRequestState{Number: p.Number, State: p.State, Merged: p.Merged, MergeCommitSHA: p.MergeCommitSHA,
		HeadRef: p.Head.Ref, HeadSHA: p.Head.SHA, Base: p.Base.Ref, URL: p.URL,
		MergeableState: p.MergeableState}
	if p.MergedBy != nil {
		st.MergedBy, st.MergedByBot = domain.BoundMergeMessage(p.MergedBy.Login), p.MergedBy.Type == "Bot"
	}
	return st, nil
}

// HasWorkflows reports whether branch holds anything in .github/workflows.
func (c *Client) HasWorkflows(ctx context.Context, tok domain.Secret, owner, name, branch string) (bool, error) {
	code, err := c.call(ctx, http.MethodGet, repoPath(owner, name)+"/contents/.github/workflows?"+url.Values{"ref": {branch}}.Encode(),
		tok.Reveal(), nil, nil, http.StatusOK, http.StatusNotFound)
	return code == http.StatusOK, err
}

type ghRef struct {
	Ref string `json:"ref"`
	SHA string `json:"sha"`
}

// MergePullRequest merges pull request number into base with a merge commit, only while its head is sha (GitHub
// checks it), and returns the merge commit. base is the base the caller has just read: main/master are refused
// before anything is sent (and by the transport guard). 409 is domain.ErrHeadMoved, 405 a *domain.MergeRefusal (an ErrNotMergeable with its reason; "Base branch was modified" is retried 3 times).
func (c *Client) MergePullRequest(ctx context.Context, tok domain.Secret, owner, name string, number int, sha, base string) (string, error) {
	ctx, err := AllowMerge(ctx, base)
	if err != nil {
		return "", err
	}
	var out struct {
		SHA    string `json:"sha"`
		Merged bool   `json:"merged"`
	}
	path := repoPath(owner, name) + "/pulls/" + strconv.Itoa(number) + "/merge"
	for attempt := 1; ; attempt++ {
		out.SHA, out.Merged = "", false
		code, err := c.call(ctx, http.MethodPut, path, tok.Reveal(),
			map[string]any{"sha": sha, "merge_method": "merge"}, &out, http.StatusOK)
		switch {
		case code == http.StatusConflict:
			return "", domain.ErrHeadMoved
		case code == http.StatusMethodNotAllowed:
			ref := &domain.MergeRefusal{Reason: domain.MergeRefusedUnknown}
			var mf *messagedFailure
			if errors.As(err, &mf) {
				ref.Message, ref.Reason = mf.message, domain.ClassifyMergeRefusal(mf.message)
			}
			if ref.Reason == domain.MergeRefusedBaseModified && attempt < mergeAttempts {
				if err := c.sleep(ctx, mergeRetryBase<<(attempt-1)); err != nil {
					return "", err // cancelled while waiting: not a refusal, the caller retries the merge
				}
				continue
			}
			return "", ref
		case code == http.StatusUnprocessableEntity:
			ref := &domain.MergeRefusal{Reason: domain.MergeRefusedUnknown}
			var mf *messagedFailure
			if errors.As(err, &mf) {
				ref.Message = mf.message
			}
			return "", ref
		case (code == http.StatusForbidden || code == http.StatusNotFound) && !errors.Is(err, domain.ErrGitHubRateLimited):
			return "", lastingRefusal(err)
		case err != nil:
			return "", err
		case !out.Merged:
			return "", domain.ErrNotMergeable
		}
		return out.SHA, nil
	}
}

// lastingRefusal is a 403 or 404 of the merge call that asking again does not lift: the permission where the answer
// names one (a missing right, a suspended installation), else forbidden, whose cause is not known.
func lastingRefusal(err error) *domain.MergeRefusal {
	ref := &domain.MergeRefusal{Reason: domain.MergeRefusedForbidden}
	var f *failure
	if errors.As(err, &f) {
		ref.Message = f.detail
		if f.code == "permission_missing" || f.code == "suspended" || f.code == "not_installed" {
			ref.Reason = domain.MergeRefusedPermission
		}
	}
	var mf *messagedFailure
	if errors.As(err, &mf) && mf.message != "" {
		ref.Message = mf.message
		if strings.Contains(mf.message, "`workflows` permission") {
			ref.Reason = domain.MergeRefusedPermission
		}
	}
	return ref
}

const (
	// mergeAttempts bounds the tries of a merge GitHub refuses with "Base branch was modified" (the base moved a moment ago).
	mergeAttempts  = 3
	mergeRetryBase = 2 * time.Second
)
