package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
)

// CI alert hooks (KIN-60): CI outcomes on a project's integration branch or PRs, for the Alert Center. Alert First:
// a failure only raises an alert; no task is created (an analysis task needs a person's confirmation).
const (
	AdapterAlerts = "alerts"
	TopicCIFailed = "alerts.ci_failed"
	TopicCIPassed = "alerts.ci_passed"
)

// CIAlerts is a GitHubEventHandler: a completed check suite on the integration branch or a PR becomes an
// alerts.ci_failed / alerts.ci_passed event, enqueued in the inbox transaction. A suite on a branch the platform
// published goes to PlatformCI instead (KIN-37) and raises no alert.
func (s *GitHubService) CIAlerts(ctx context.Context, r domain.Repository, e domain.GitHubEvent) error {
	if s.PlatformCI != nil && e.Event == domain.EventCheckSuite && e.Action == "completed" && e.Branch != "" {
		// KIN-37: CI of a branch the platform published belongs to its execution (CI fix loop, merge gate).
		owned, err := s.PlatformCI(ctx, r.FullName(), e.Branch, e.HeadSHA, e.Delivery)
		if err != nil || owned {
			return err
		}
	}
	topic := ""
	switch domain.CIOutcomeOf(r, e) {
	case domain.CIFailed:
		topic = TopicCIFailed
	case domain.CIPassed, domain.CIClosed:
		topic = TopicCIPassed
	default:
		return nil
	}
	pr := domain.CIPullRequest(r, e)
	b, err := json.Marshal(map[string]any{"projectId": r.ProjectID, "repository": r.FullName(), "branch": e.Branch,
		"pullRequest": pr, "headSha": e.HeadSHA, "conclusion": e.Conclusion})
	if err != nil {
		return err
	}
	// One event per webhook delivery (the inbox already dropped redeliveries), so a re-run failing again on the
	// same commit raises again; hashed, as branch and repository names may exceed the key limit.
	sum := sha256.Sum256([]byte(e.Delivery + "\x00" + r.FullName() + "\x00" + e.Branch + "\x00" + strconv.Itoa(pr) +
		"\x00" + e.HeadSHA + "\x00" + e.Conclusion))
	key := "ci/" + hex.EncodeToString(sum[:])
	// One queue per pull request, or per branch outside one, as the Alert Center groups them (KIN-635): a success
	// run before its failure resolves nothing and leaves the alert open. Hashed for the key limit, as above.
	target := "branch\x00" + e.Branch
	if pr > 0 {
		target = "pr\x00" + strconv.Itoa(pr)
	}
	group := sha256.Sum256([]byte(r.FullName() + "\x00" + target))
	if err := s.Outbox.Enqueue(ctx, messaging.Message{Adapter: AdapterAlerts, Topic: topic, Key: key, Payload: b,
		OrderingKey: "ci/" + hex.EncodeToString(group[:])}); err != nil {
		return fmt.Errorf("enqueueing %s: %w", topic, err)
	}
	return nil
}

// BaseMoved is a GitHubEventHandler (KIN-389): a push to a registered repository's integration branch goes to the
// workflow (IntegrationMoved), which checks the platform's open pull requests into it for conflicts, once per push.
func (s *GitHubService) BaseMoved(ctx context.Context, r domain.Repository, e domain.GitHubEvent) error {
	if s.IntegrationMoved == nil || e.Event != domain.EventPush || e.Branch == "" {
		return nil
	}
	base := r.IntegrationBranch
	if base == "" {
		base = domain.DefaultIntegrationBranch
	}
	if e.Branch != base {
		return nil
	}
	return s.IntegrationMoved(ctx, r.FullName(), e.Branch, e.HeadSHA, e.Delivery)
}

// PullMerged is a GitHubEventHandler (KIN-611): a merged pull request goes to the workflow, which finds out whether it
// is one of a task. The event only says where to look: who merged what is read from GitHub.
func (s *GitHubService) PullMerged(ctx context.Context, r domain.Repository, e domain.GitHubEvent) error {
	if s.PullRequestMerged == nil || e.Event != domain.EventPullRequest || e.Action != "closed" || !e.Merged ||
		e.PullRequest <= 0 || e.Branch == "" {
		return nil
	}
	return s.PullRequestMerged(ctx, r.FullName(), e.Branch, e.PullRequest, e.Delivery)
}
