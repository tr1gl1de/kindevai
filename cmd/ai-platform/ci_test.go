package main

import (
	"context"
	"errors"
	"testing"

	integrationsapp "github.com/tr1gl1de/kindevai/internal/integrations/app"
	integrations "github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

type fakeCIGitHub struct {
	state, detail, output string
	err                   error
	merges                int
}

func (f *fakeCIGitHub) CIStatus(context.Context, string, string, string) (integrationsapp.CIResult, error) {
	return integrationsapp.CIResult{State: f.state, Detail: f.detail, Output: f.output}, f.err
}

func (f *fakeCIGitHub) CheckPullRequest(context.Context, integrationsapp.MergeInput) (integrationsapp.PullRequestCheck, error) {
	return integrationsapp.PullRequestCheck{}, f.err
}

func (f *fakeCIGitHub) MergedPullRequest(context.Context, integrationsapp.MergeInput) (integrations.PullRequestMerge, error) {
	return integrations.PullRequestMerge{}, f.err
}

func (f *fakeCIGitHub) MergePullRequest(context.Context, integrationsapp.MergeInput) (string, error) {
	f.merges++
	return "m1", f.err
}

// KIN-37: CI states and the integrations context's refusals reach the workflow as its own: a protected base and
// what retrying cannot fix are permanent, a moved head is ErrHeadMoved, GitHub outages stay retryable; a
// main/master base is refused before the integrations context is asked.
func TestCIAndMergeResultsAreTranslated(t *testing.T) {
	t.Parallel()
	for state, want := range map[string]workflow.CIState{integrations.CIStatePassed: workflow.CIPassed,
		integrations.CIStateFailed: workflow.CIFailed, integrations.CIStatePending: workflow.CIPending} {
		st, err := workflowCI{gh: &fakeCIGitHub{state: state, detail: "d"}}.CIStatus(t.Context(), "p", "r", "h")
		if err != nil || st.State != want {
			t.Errorf("%s → %+v %v", state, st, err)
		}
	}
	// KIN-106: a failure's output reaches the workflow apart from the names.
	if st, err := (workflowCI{gh: &fakeCIGitHub{state: integrations.CIStateFailed, detail: "d", output: "o"}}).CIStatus(t.Context(), "p", "r", "h"); err != nil ||
		st.Detail != "d" || st.Output != "o" {
		t.Errorf("failed → %+v %v", st, err)
	}
	// KIN-105: a commit without any check run is pending with NoChecks (a repository without CI).
	st, err := workflowCI{gh: &fakeCIGitHub{state: integrations.CIStateNone}}.CIStatus(t.Context(), "p", "r", "h")
	if err != nil || st.State != workflow.CIPending || !st.NoChecks {
		t.Errorf("none → %+v %v", st, err)
	}
	for _, c := range []struct {
		err                         error
		permanent, protected, moved bool
	}{
		{integrations.ErrProtectedBranch, true, true, false},
		{integrations.ErrHeadMoved, false, false, true},
		{integrations.ErrNotMergeable, true, false, false},
		{integrations.ErrNotInstalled, true, false, false},
		{integrations.ErrGitHubRepositoryRenamed, true, false, false}, // KIN-362: the old name never answers again
		{integrations.ErrInstallationUnknown, false, false, false},    // KIN-262
		{errors.New("unreachable: timeout"), false, false, false},
	} {
		_, err := workflowCI{gh: &fakeCIGitHub{err: c.err}}.MergePullRequest(t.Context(), workflowapp.MergeRequest{Base: "dev"})
		if messaging.IsPermanent(err) != c.permanent || errors.Is(err, workflow.ErrProtectedBranch) != c.protected ||
			errors.Is(err, workflowapp.ErrHeadMoved) != c.moved {
			t.Errorf("%v → %v", c.err, err)
		}
		if messaging.IsNotReady(err) != errors.Is(c.err, integrations.ErrInstallationUnknown) {
			t.Errorf("%v → not ready %v", c.err, messaging.IsNotReady(err))
		}
	}
	gh := &fakeCIGitHub{}
	if _, err := (workflowCI{gh: gh}).MergePullRequest(t.Context(), workflowapp.MergeRequest{Base: "main"}); !errors.Is(err, workflow.ErrProtectedBranch) || gh.merges != 0 {
		t.Fatalf("main: %v (%d merges)", err, gh.merges)
	}
}

// KIN-528: the typed reason of a refused merge reaches the workflow as its cause; missing rights of the App fail the
// merge for good, so the task is blocked with that cause instead of being retried in silence.
func TestAMergeRefusalReachesTheWorkflowWithItsCause(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		err  error
		want workflow.MergeCause
	}{
		{&integrations.MergeRefusal{Reason: integrations.MergeRefusedCommitsDisabled}, workflow.CauseMergeCommitsDisabled},
		{&integrations.MergeRefusal{Reason: integrations.MergeRefusedReviewRequired}, workflow.CauseReviewRequired},
		{&integrations.MergeRefusal{Reason: integrations.MergeRefusedCheckRequired}, workflow.CauseCheckRequired},
		{&integrations.MergeRefusal{Reason: integrations.MergeRefusedChangesRequested}, workflow.CauseChangesRequested},
		{&integrations.MergeRefusal{Reason: integrations.MergeRefusedMergeQueue}, workflow.CauseMergeQueue},
		{&integrations.MergeRefusal{Reason: integrations.MergeRefusedBaseModified}, workflow.CauseBaseModified},
		{&integrations.MergeRefusal{Reason: integrations.MergeRefusedProtectedBranch}, workflow.CauseProtectedBranch},
		{&integrations.MergeRefusal{Reason: integrations.MergeRefusedClosed}, workflow.CauseClosed},
		{&integrations.MergeRefusal{Reason: integrations.MergeRefusedBaseChanged}, workflow.CauseBaseChanged},
		{&integrations.MergeRefusal{Reason: integrations.MergeRefusedUnknown}, workflow.CauseUnknown},
		{integrations.ErrGitHubPermissionMissing, workflow.CausePermission},
		{integrations.ErrNotInstalled, workflow.CausePermission},
	} {
		_, err := workflowCI{gh: &fakeCIGitHub{err: c.err}}.MergePullRequest(t.Context(), workflowapp.MergeRequest{Base: "dev"})
		var r *workflowapp.RefusedMerge
		if !errors.As(err, &r) || r.Cause != c.want || !messaging.IsPermanent(err) {
			t.Errorf("%v → %#v", c.err, err)
		}
		var ref *integrations.MergeRefusal
		if errors.As(c.err, &ref) && !errors.Is(err, workflowapp.ErrNotMergeable) {
			t.Errorf("%v → not asked about a conflict: %v", c.err, err)
		}
	}
}

// KIN-528 review: the reads translate missing rights as the merge does; a lasting 403 or 404 of the merge call is a
// refusal of unknown cause that is not asked about a conflict.
func TestMissingRightsOfAReadReachTheWorkflow(t *testing.T) {
	t.Parallel()
	for _, gone := range []error{integrations.ErrGitHubPermissionMissing, integrations.ErrNotInstalled, integrations.ErrGitHubSuspended} {
		c := workflowCI{gh: &fakeCIGitHub{err: gone}}
		_, status := c.CIStatus(t.Context(), "p", "r", "h")
		_, check := c.CheckPullRequest(t.Context(), workflowapp.MergeRequest{Base: "dev"})
		for _, err := range []error{status, check} {
			var r *workflowapp.RefusedMerge
			if !errors.As(err, &r) || r.Cause != workflow.CausePermission || !messaging.IsPermanent(err) {
				t.Errorf("%v → %v", gone, err)
			}
		}
	}
	forbidden := workflowCI{gh: &fakeCIGitHub{err: integrations.ErrGitHubForbidden}}
	if _, err := forbidden.CIStatus(t.Context(), "p", "r", "h"); err == nil || messaging.IsPermanent(err) {
		t.Errorf("any other 403 stays temporary: %v", err)
	}
	for reason, want := range map[integrations.MergeRefusalReason]workflow.MergeCause{
		integrations.MergeRefusedPermission: workflow.CausePermission, integrations.MergeRefusedForbidden: workflow.CauseUnknown,
	} {
		_, err := workflowCI{gh: &fakeCIGitHub{err: &integrations.MergeRefusal{Reason: reason}}}.
			MergePullRequest(t.Context(), workflowapp.MergeRequest{Base: "dev"})
		var r *workflowapp.RefusedMerge
		if !errors.As(err, &r) || r.Cause != want || !messaging.IsPermanent(err) || errors.Is(err, workflowapp.ErrNotMergeable) {
			t.Errorf("%s → %v", reason, err)
		}
	}
}
