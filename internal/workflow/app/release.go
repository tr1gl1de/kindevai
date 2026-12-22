package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// The release pull request (KIN-292): after a merge into the integration branch, where the Owner turned it on, one
// pull request from that branch into main/master is opened or brought up to date. A person merges it: no code path of
// the platform merges into or pushes to main/master (ErrProtectedBranch, and the GitHub transport guard).

// TopicReleasePullRequest is the outbox topic that opens or updates it.
const TopicReleasePullRequest = "workflow.release_pull_request"

// KindReleasePRFailed: the pull request into main/master could not be opened or updated.
const KindReleasePRFailed = "workflow.release_pr_failed"

// Unreleased is what a repository's integration branch Head has over Base (main or master).
type Unreleased struct {
	Head, Base string
	Ahead      int
	Commits    []string // SHAs, bounded by the adapter
}

// ReleasePullRequests is the integrations context's GitHub App as the release pull request needs it. The branches
// are the registry's and GitHub's own; errors marked messaging.Permanent cannot be fixed by retrying.
type ReleasePullRequests interface {
	Unreleased(ctx context.Context, projectID, repository string) (Unreleased, error)
	SaveReleasePullRequest(ctx context.Context, projectID, repository, base, title, body string) (PullRequest, error)
}

// queueRelease queues the pull request into main/master after a's merge when the repository's setting asks for one.
// The messages of one repository are delivered in order, so two merges never open two.
func (s *Service) queueRelease(ctx context.Context, t domain.Task, a domain.GitArtifact) error {
	if s.Releases == nil || s.Integrate == nil {
		return nil
	}
	if by, err := s.Integrate.MayOpenReleasePR(ctx, t.ID, a.Repository); err != nil || by == nil {
		return err
	}
	b, err := json.Marshal(artifactRef{a.ExecutionID, a.Repository, a.Branch})
	if err != nil {
		return err
	}
	if err := s.Outbox.Enqueue(ctx, messaging.Message{Adapter: AdapterGitHub, Topic: TopicReleasePullRequest,
		Key: hashKey("release-pr/", a.ExecutionID, a.Repository, a.Branch, a.HeadSHA), Payload: b,
		OrderingKey: "release-pr/" + a.Repository}); err != nil {
		return fmt.Errorf("enqueueing %s: %w", TopicReleasePullRequest, err)
	}
	return nil
}

// HandleReleasePullRequest is the outbox handler of TopicReleasePullRequest. The setting, the project's pause and the
// task's "ask me" are read again here; a redelivery finds the pull request open.
func (s *Service) HandleReleasePullRequest(ctx context.Context, d messaging.Delivery) error {
	var p artifactRef
	if err := json.Unmarshal(d.Payload, &p); err != nil || p.ExecutionID == "" {
		return messaging.Permanent(errors.New("malformed release pull request payload"))
	}
	if s.Releases == nil || s.Integrate == nil || s.ChangeSets == nil {
		return errors.New("release pull requests are not configured")
	}
	var a domain.GitArtifact
	var t domain.Task
	var by *Allowance
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		var err error
		if a, err = s.ChangeSets.Artifact(ctx, p.ExecutionID, p.Repository, p.Branch); err != nil {
			return err
		}
		if t, err = s.Repo.Task(ctx, a.TaskID); err != nil || a.Merge != domain.MergeMerged {
			return err
		}
		by, err = s.Integrate.MayOpenReleasePR(ctx, t.ID, a.Repository)
		return err
	})
	if errors.Is(err, domain.ErrNotFound) {
		return nil
	}
	if err != nil || by == nil {
		return err // turned off, paused or "ask me" since the merge: the next allowed merge brings everything along
	}
	u, err := s.Releases.Unreleased(ctx, t.ProjectID, a.Repository)
	if err != nil {
		return s.releaseFailed(ctx, t, a, err)
	}
	if u.Ahead == 0 {
		return nil // released already
	}
	if domain.IsProtectedBranch(u.Head) || !domain.IsProtectedBranch(u.Base) {
		return s.releaseFailed(ctx, t, a, messaging.Permanent(fmt.Errorf("from %q into %q: %w", u.Head, u.Base, domain.ErrProtectedBranch)))
	}
	entries, err := s.releaseEntries(ctx, t.ProjectID, a.Repository, u.Commits)
	if err != nil {
		return err
	}
	title, body := domain.ReleaseText(u.Head, u.Base, entries, u.Ahead, u.Ahead > len(u.Commits))
	pr, err := s.Releases.SaveReleasePullRequest(ctx, t.ProjectID, a.Repository, u.Base, title, body)
	if err != nil {
		return s.releaseFailed(ctx, t, a, err)
	}
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		if err := s.Integrate.ReleasePROpened(ctx, t.ID, a.Repository, a.HeadSHA, pr.URL, *by); err != nil {
			return err
		}
		return s.notify(ctx, t, TaskEvent{Kind: EventReleasePR, PullRequest: pr.Number, Base: u.Base,
			Seq: hashKey("", a.Repository, a.HeadSHA)[:12]})
	})
}

// releaseFailed audits and announces what retrying cannot fix; anything else goes back to the outbox.
func (s *Service) releaseFailed(ctx context.Context, t domain.Task, a domain.GitArtifact, cause error) error {
	if !messaging.IsPermanent(cause) {
		return cause
	}
	return errors.Join(cause, s.Tx.InTx(ctx, func(ctx context.Context) error {
		if err := s.record(ctx, auditapp.Entry{Actor: auditapp.System(), Kind: KindReleasePRFailed, ProjectID: t.ProjectID,
			Subject: auditSubjectTaskPrefix + t.ID, Details: map[string]string{"repository": a.Repository,
				"error": cutRunes(cause.Error(), domain.MaxReasonLen)}}); err != nil {
			return err
		}
		return s.notify(ctx, t, TaskEvent{Kind: EventReleasePRFailed, Seq: hashKey("", a.Repository, a.HeadSHA)[:12]})
	}))
}

// releaseEntries are the project's tasks whose merge commits are among commits, the latest merge first.
func (s *Service) releaseEntries(ctx context.Context, projectID, repository string, commits []string) ([]domain.ReleaseEntry, error) {
	var out []domain.ReleaseEntry
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		arts, err := s.ChangeSets.MergedArtifacts(ctx, repository, commits)
		if err != nil {
			return err
		}
		out = nil
		for _, a := range slices.Backward(arts) {
			t, err := s.Repo.Task(ctx, a.TaskID)
			if errors.Is(err, domain.ErrNotFound) || err == nil && t.ProjectID != projectID {
				continue
			}
			if err != nil {
				return err
			}
			entry := domain.ReleaseEntry{PullRequest: a.PRNumber, Issue: t.Issue().Key, Title: t.Title}
			if a.MergedHead != "" {
				entry.Checked, entry.Merged = a.HeadSHA, a.MergedHead
			}
			out = append(out, entry)
		}
		return nil
	})
	return out, err
}
