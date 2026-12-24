package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	integrationsapp "github.com/tr1gl1de/kindevai/internal/integrations/app"
	integrations "github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// wireCI turns on the CI fix loop and the policy-gated merge into dev (KIN-37): CI of the platform's pull requests
// reaches the workflow (not the Alert Center), the outbox reads CI and merges with the GitHub App, and the approvals
// context is the integrate_dev gate. Call it after wirePublishing and before msg.start.
func wireCI(wf *workflowapp.Service, gate workflowapp.IntegrateGate, msg *messagingModule, gh *integrationsapp.GitHubService) {
	wf.CI, wf.Integrate = workflowCI{gh: gh}, gate
	gh.PlatformCI = wf.CIEvent
	gh.IntegrationMoved = wf.IntegrationMoved       // KIN-389: dev moved, its open pull requests are checked
	gh.Handlers = append(gh.Handlers, gh.BaseMoved) // for conflicts
	gh.PullRequestMerged = wf.PullRequestMerged     // KIN-611: a person merged a task's pull request on GitHub
	gh.Handlers = append(gh.Handlers, gh.PullMerged)
	msg.Outbox.Handle(workflowapp.TopicMergedCheck, wf.HandleMergedCheck)
	msg.Outbox.Handle(workflowapp.TopicConflictCheck, wf.HandleConflictCheck)
	msg.Outbox.Handle(workflowapp.TopicCICheck, wf.HandleCICheck)
	msg.Outbox.Handle(workflowapp.TopicMerge, wf.HandleMerge)
}

// startCIReconciler queues a CI check of the open pull requests of verifying tasks every interval (a lost webhook,
// a later integrate_dev approval); the returned stop waits for the loop.
func startCIReconciler(ctx context.Context, wf *workflowapp.Service, every time.Duration, logger *slog.Logger) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Go(func() {
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			if err := wf.ReconcileCI(ctx); err != nil && ctx.Err() == nil {
				logger.Error("CI reconciliation", "err", err)
			}
		}
	})
	return func() { cancel(); wg.Wait() }
}

// ciGitHub is the integrations context's GitHubService as the CI loop needs it.
type ciGitHub interface {
	CIStatus(ctx context.Context, projectID, repository, sha string) (integrationsapp.CIResult, error)
	MergePullRequest(ctx context.Context, in integrationsapp.MergeInput) (string, error)
	CheckPullRequest(ctx context.Context, in integrationsapp.MergeInput) (integrationsapp.PullRequestCheck, error)
	MergedPullRequest(ctx context.Context, in integrationsapp.MergeInput) (integrations.PullRequestMerge, error)
}

// workflowCI translates the integrations context's CI and merge results and errors for the workflow: a main/master
// base is the workflow's ErrProtectedBranch, a moved head ErrHeadMoved, and what retrying cannot fix is permanent.
type workflowCI struct{ gh ciGitHub }

var _ workflowapp.CIChecks = workflowCI{}

func (c workflowCI) CIStatus(ctx context.Context, projectID, repository, sha string) (workflowapp.CIStatus, error) {
	res, err := c.gh.CIStatus(ctx, projectID, repository, sha)
	if err != nil {
		return workflowapp.CIStatus{}, readError(err)
	}
	switch st, detail := res.State, res.Detail; st {
	case integrations.CIStatePassed:
		return workflowapp.CIStatus{State: workflow.CIPassed}, nil
	case integrations.CIStateFailed:
		return workflowapp.CIStatus{State: workflow.CIFailed, Detail: detail, Output: res.Output}, nil
	case integrations.CIStateNone:
		return workflowapp.CIStatus{State: workflow.CIPending, NoChecks: true}, nil
	}
	return workflowapp.CIStatus{State: workflow.CIPending}, nil
}

func (c workflowCI) MergePullRequest(ctx context.Context, r workflowapp.MergeRequest) (string, error) {
	if workflow.IsProtectedBranch(r.Base) {
		return "", messaging.Permanent(fmt.Errorf("merge into %q: %w", r.Base, workflow.ErrProtectedBranch))
	}
	sha, err := c.gh.MergePullRequest(ctx, integrationsapp.MergeInput{ProjectID: r.ProjectID, Repository: r.Repository,
		Number: r.Number, HeadSHA: r.HeadSHA})
	if err != nil {
		return "", mergeError(err)
	}
	return sha, nil
}

func (c workflowCI) CheckPullRequest(ctx context.Context, r workflowapp.MergeRequest) (workflowapp.PullRequestCheck, error) {
	res, err := c.gh.CheckPullRequest(ctx, integrationsapp.MergeInput{ProjectID: r.ProjectID, Repository: r.Repository,
		Number: r.Number, HeadSHA: r.HeadSHA})
	if err != nil {
		return workflowapp.PullRequestCheck{}, readError(err)
	}
	return workflowapp.PullRequestCheck{Clean: res.Clean, NotGreen: res.NotGreen, Unknown: res.Unknown, HasCI: res.HasCI,
		Conflict: res.Conflict, Blocked: res.Blocked, Behind: res.Behind, Draft: res.Draft, Merged: res.Merged, Closed: res.Closed, BaseChanged: res.BaseChanged}, nil
}

// MergedPullRequest reads whether somebody merged the pull request on GitHub (KIN-611).
func (c workflowCI) MergedPullRequest(ctx context.Context, r workflowapp.MergeRequest) (workflowapp.PullRequestMerge, error) {
	m, err := c.gh.MergedPullRequest(ctx, integrationsapp.MergeInput{ProjectID: r.ProjectID, Repository: r.Repository,
		Number: r.Number, HeadSHA: r.HeadSHA})
	if err != nil {
		return workflowapp.PullRequestMerge{}, readError(err)
	}
	return workflowapp.PullRequestMerge(m), nil
}

// readError is ciError of a read the merge gate depends on. Missing rights of the App are permanent: asking again
// changes nothing, and a person has to be told (KIN-528).
func readError(err error) error {
	if errors.Is(err, integrations.ErrGitHubPermissionMissing) || errors.Is(err, integrations.ErrNotInstalled) ||
		errors.Is(err, integrations.ErrGitHubSuspended) {
		return &workflowapp.RefusedMerge{Cause: workflow.CausePermission, Err: messaging.Permanent(err)}
	}
	return ciError(err)
}

// mergeError is readError of a merge, with its cause where GitHub's answer gives one.
func mergeError(err error) error {
	var merged *integrations.MergedOnGitHub
	if errors.As(err, &merged) {
		return &workflowapp.MergedOnGitHub{Merge: workflowapp.PullRequestMerge(merged.Merge)}
	}
	ref, ok := integrations.MergeRefusalOf(err)
	if !ok {
		return readError(err)
	}
	cause, out := mergeCauses[ref.Reason], ciError(err)
	// A lasting refusal of the call itself says nothing about a conflict, and reading the pull request may fail too.
	if ref.Reason == integrations.MergeRefusedPermission || ref.Reason == integrations.MergeRefusedForbidden {
		out = messaging.Permanent(err)
	}
	if cause == "" {
		return out
	}
	return &workflowapp.RefusedMerge{Cause: cause, Err: out}
}

var mergeCauses = map[integrations.MergeRefusalReason]workflow.MergeCause{
	integrations.MergeRefusedCommitsDisabled:  workflow.CauseMergeCommitsDisabled,
	integrations.MergeRefusedReviewRequired:   workflow.CauseReviewRequired,
	integrations.MergeRefusedChangesRequested: workflow.CauseChangesRequested,
	integrations.MergeRefusedCheckRequired:    workflow.CauseCheckRequired,
	integrations.MergeRefusedMergeQueue:       workflow.CauseMergeQueue,
	integrations.MergeRefusedBaseModified:     workflow.CauseBaseModified,
	integrations.MergeRefusedProtectedBranch:  workflow.CauseProtectedBranch,
	integrations.MergeRefusedClosed:           workflow.CauseClosed,
	integrations.MergeRefusedBaseChanged:      workflow.CauseBaseChanged,
	integrations.MergeRefusedUnknown:          workflow.CauseUnknown,
	integrations.MergeRefusedPermission:       workflow.CausePermission,
	integrations.MergeRefusedForbidden:        workflow.CauseUnknown,
}

func ciError(err error) error {
	switch {
	case errors.Is(err, integrations.ErrProtectedBranch):
		return messaging.Permanent(fmt.Errorf("%w: %w", workflow.ErrProtectedBranch, err))
	case errors.Is(err, integrations.ErrHeadMoved):
		return fmt.Errorf("%w: %w", workflowapp.ErrHeadMoved, err)
	case errors.Is(err, integrations.ErrNotMergeable): // KIN-389: the merge gate asks whether it conflicts
		return messaging.Permanent(fmt.Errorf("%w: %w", workflowapp.ErrNotMergeable, err))
	case errors.Is(err, integrations.ErrNotFound),
		errors.Is(err, integrations.ErrNotInstalled), errors.Is(err, integrations.ErrNotConfigured),
		errors.Is(err, integrations.ErrGitHubRepositoryRenamed):
		return messaging.Permanent(err)
	case errors.Is(err, integrations.ErrInstallationUnknown): // KIN-262: the repository is still being read
		return messaging.NotReady(err)
	}
	return err
}

// ciReconcileEvery is the CI reconciliation period of the served Control Plane.
const ciReconcileEvery = workflowapp.ReconcileCIEvery
