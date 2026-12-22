package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// Publishing (KIN-36, domain/publish.go): a publish attempt's push report is checked here, a succeeded publish is
// recorded in the execution's change set with an outbox message, and the outbox handler opens (or reuses) the pull
// request into the repository's integration branch. main/master are refused in each of these steps and audited.

// Outbox topic and adapter of opening a pull request.
const (
	AdapterGitHub        = "github"
	TopicOpenPullRequest = "workflow.pull_request_open"
)

// Audit kinds of publishing.
const (
	KindPushRefused        = "workflow.push_refused"
	KindPullRequestRefused = "workflow.pull_request_refused"
	KindPullRequestOpened  = "workflow.pull_request_opened"
	KindPullRequestReused  = "workflow.pull_request_reused"
	KindPullRequestFailed  = "workflow.pull_request_failed"
	auditSubjectTaskPrefix = "task:"
)

// ChangeSets stores the executions' git artifacts (in the caller's transaction).
type ChangeSets interface {
	// SaveArtifact inserts or replaces the artifact of (execution, repository, branch).
	SaveArtifact(ctx context.Context, a domain.GitArtifact) error
	// Artifact returns one artifact (domain.ErrNotFound).
	Artifact(ctx context.Context, executionID, repository, branch string) (domain.GitArtifact, error)
	// TaskArtifacts lists the artifacts of all the task's executions, oldest first.
	TaskArtifacts(ctx context.Context, taskID string) ([]domain.GitArtifact, error)
	// BranchArtifacts lists the artifacts of a repository's branch (KIN-37: CI of a platform pull request).
	BranchArtifacts(ctx context.Context, repository, branch string) ([]domain.GitArtifact, error)
	// MergedArtifacts lists the repository's artifacts merged as one of commits, oldest merge first (KIN-292).
	MergedArtifacts(ctx context.Context, repository string, commits []string) ([]domain.GitArtifact, error)
	// VerifyingArtifacts lists at most limit open, unmerged artifacts of VERIFYING tasks and of tasks BLOCKED on CI.
	VerifyingArtifacts(ctx context.Context, limit int) ([]domain.GitArtifact, error)
	// WorkingArtifacts lists at most limit open, unmerged artifacts of RUNNING tasks and of tasks BLOCKED on anything
	// but CI (KIN-611): somebody may merge them on GitHub while the task works.
	WorkingArtifacts(ctx context.Context, limit int) ([]domain.GitArtifact, error)
}

// PullRequestRequest asks to open a pull request of Branch into the integration branch of the project's
// Repository (or to return the open one of the branch).
type PullRequestRequest struct {
	ProjectID  string
	Repository string
	Branch     string
	Title      string
	Body       string
}

// PullRequest is an open pull request.
type PullRequest struct {
	Number int
	URL    string
	Base   string
	Reused bool // it was open already (created by an earlier delivery or by someone else)
}

// PullRequests is the integrations context's GitHub App as publishing needs it. An error marked
// messaging.Permanent cannot be fixed by retrying (repository not registered, App not installed, protected base);
// domain.ErrProtectedBranch is a refused main/master base.
type PullRequests interface {
	OpenPullRequest(ctx context.Context, r PullRequestRequest) (PullRequest, error)
}

type pullRequestPayload struct {
	ExecutionID string `json:"executionId"`
	Repository  string `json:"repository"`
	Branch      string `json:"branch"`
}

// RecordPush stores a publish attempt's push report (workspace.pushed). A report naming main/master is refused: it
// is audited and the attempt fails (the step is retried within its budget); nothing is stored.
func (s *Service) RecordPush(ctx context.Context, stepID, runnerID string, fence int64, p domain.Push) error {
	return s.updateExecution(ctx, stepID, func(ctx context.Context, e *domain.Execution, now time.Time) error {
		err := e.RecordPush(stepID, runnerID, fence, p)
		if !errors.Is(err, domain.ErrProtectedBranch) {
			return err
		}
		t, terr := s.Repo.Task(ctx, e.TaskID)
		if terr != nil {
			return terr
		}
		if err := s.record(ctx, auditapp.Entry{Actor: auditapp.Runner(runnerID, ""), Kind: KindPushRefused,
			ProjectID: t.ProjectID, Subject: auditSubjectTaskPrefix + t.ID, Details: map[string]string{"step": stepID,
				"repository": p.Repository, "branch": p.Branch, "head": p.HeadSHA}}); err != nil {
			return err
		}
		return e.Fail(stepID, runnerID, fence, err.Error(), now, s.maxAttempts())
	})
}

// published records the steps whose publish succeeded in this change (before → e) in the change set and queues
// their pull requests.
func (s *Service) published(ctx context.Context, before, e *domain.Execution, now time.Time) error {
	for i := range e.Steps {
		st := &e.Steps[i]
		if st.State != domain.StepSucceeded || before.Step(st.ID) == nil || before.Step(st.ID).State == domain.StepSucceeded {
			continue
		}
		if before.Step(st.ID).Resolving && st.ConflictStop != "" {
			continue // KIN-389: a stopped conflict resolution published nothing; its pull request stays as it was
		}
		p, ok := st.Published()
		if !ok {
			continue
		}
		if s.ChangeSets == nil || s.Outbox == nil {
			return errors.New("publishing is not configured: no change set store or outbox")
		}
		if err := s.ChangeSets.SaveArtifact(ctx, domain.NewGitArtifact(e, st, p, now)); err != nil {
			return fmt.Errorf("recording the change set: %w", err)
		}
		b, err := json.Marshal(pullRequestPayload{ExecutionID: e.ID, Repository: p.Repository, Branch: p.Branch})
		if err != nil {
			return err
		}
		key := "pull-request/" + e.ID + "/" + p.Repository + "/" + p.Branch + "/" + p.HeadSHA
		if st.CIRound > 0 { // KIN-37: a CI fix round may publish the same head again; its pull request is reused
			key += "/ci" + strconv.Itoa(st.CIRound)
		}
		if st.ReworkRound > 0 { // KIN-516: likewise an Owner rework round
			key += "/rework" + strconv.Itoa(st.ReworkRound)
		}
		if st.ConflictRound > 0 { // KIN-389: likewise a conflict resolution round
			key += "/conflict" + strconv.Itoa(st.ConflictRound)
		}
		if err := s.Outbox.Enqueue(ctx, messaging.Message{Adapter: AdapterGitHub, Topic: TopicOpenPullRequest, Key: key,
			Payload: b}); err != nil {
			return fmt.Errorf("enqueueing %s: %w", TopicOpenPullRequest, err)
		}
	}
	return nil
}

// HandleOpenPullRequest is the outbox handler of TopicOpenPullRequest: it opens the pull request of a published
// branch into the repository's integration branch, or reuses the open one of the branch (idempotent: a redelivery
// finds the pull request it created), and records it. A refused base (main/master) or another permanent failure
// marks the artifact failed (audited); other errors are retried.
func (s *Service) HandleOpenPullRequest(ctx context.Context, d messaging.Delivery) error {
	var p pullRequestPayload
	if err := json.Unmarshal(d.Payload, &p); err != nil || p.ExecutionID == "" {
		return messaging.Permanent(errors.New("malformed pull request payload"))
	}
	if s.ChangeSets == nil || s.PullRequests == nil {
		return errors.New("publishing is not configured")
	}
	var req PullRequestRequest
	var task domain.Task
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		a, err := s.ChangeSets.Artifact(ctx, p.ExecutionID, p.Repository, p.Branch)
		if err != nil {
			return err
		}
		if task, err = s.Repo.Task(ctx, a.TaskID); err != nil {
			return err
		}
		e, err := s.Repo.Execution(ctx, a.ExecutionID)
		if err != nil {
			return err
		}
		req = pullRequestFor(task, e.Step(a.StepID), a)
		return nil
	})
	if errors.Is(err, domain.ErrNotFound) {
		return messaging.Permanent(err)
	}
	if err != nil {
		return err
	}
	pr, err := s.PullRequests.OpenPullRequest(ctx, req)
	if err == nil && domain.IsProtectedBranch(pr.Base) {
		err = fmt.Errorf("pull request #%d into %q: %w", pr.Number, pr.Base, domain.ErrProtectedBranch)
	}
	if err != nil && !messaging.IsPermanent(err) && !errors.Is(err, domain.ErrProtectedBranch) {
		return err
	}
	serr := s.Tx.InTx(ctx, func(ctx context.Context) error {
		a, aerr := s.ChangeSets.Artifact(ctx, p.ExecutionID, p.Repository, p.Branch)
		if aerr != nil {
			return aerr
		}
		if a.Merge == domain.MergeMerged {
			return nil // a repeated delivery: it was merged on GitHub and recorded meanwhile (KIN-611)
		}
		now := s.now()
		entry := auditapp.Entry{Actor: auditapp.System(), ProjectID: task.ProjectID, Subject: auditSubjectTaskPrefix + task.ID,
			Details: map[string]string{"repository": a.Repository, "branch": a.Branch, "head": a.HeadSHA}}
		switch {
		case errors.Is(err, domain.ErrProtectedBranch):
			a.Failed(err.Error(), now)
			entry.Kind = KindPullRequestRefused
		case err != nil:
			a.Failed(err.Error(), now)
			entry.Kind, entry.Details["error"] = KindPullRequestFailed, a.Error
		default:
			if oerr := a.Opened(pr.Number, pr.URL, pr.Base, now); oerr != nil {
				return oerr
			}
			entry.Kind = KindPullRequestOpened
			if pr.Reused {
				entry.Kind = KindPullRequestReused
				// KIN-541: a redelivery after a rolled-back first attempt still tells the chat; its key dedupes.
				s.postFinish(ctx, task, TaskEvent{Kind: EventPROpened, PullRequest: pr.Number,
					Seq: "pr" + strconv.Itoa(pr.Number) + "-" + hashKey("", a.Repository)[:12]})
			} else if nerr := s.notify(ctx, task, TaskEvent{Kind: EventPROpened, PullRequest: pr.Number,
				Seq: "pr" + strconv.Itoa(pr.Number) + "-" + hashKey("", a.Repository)[:12]}); nerr != nil { // KIN-144
				return nerr
			}
			entry.Details["pullRequest"], entry.Details["base"] = strconv.Itoa(pr.Number), pr.Base
		}
		if err := s.ChangeSets.SaveArtifact(ctx, a); err != nil {
			return err
		}
		if a.State == domain.ArtifactOpen {
			if err := s.queueLinks(ctx, a.ExecutionID); err != nil {
				return err
			}
		}
		return s.record(ctx, entry)
	})
	if serr != nil {
		return serr
	}
	if err != nil {
		return messaging.Permanent(err)
	}
	return nil
}

// pullRequestFor is the pull request of a published branch (KIN-438): the title and description the step's implementer
// proposed in its handoff, or the neutral fallback from the step's title. Nothing of the platform is added: the
// branch (feature/<task>--<step>) and the change set link the pull request to its task.
func pullRequestFor(t domain.Task, st *domain.Step, a domain.GitArtifact) PullRequestRequest {
	var stepTitle string
	var draft *domain.PullRequestDraft
	if st != nil {
		stepTitle, draft = st.Title, st.PullRequestDraft()
	}
	title, body := domain.PullRequestText(t, stepTitle, draft)
	return PullRequestRequest{ProjectID: t.ProjectID, Repository: a.Repository, Branch: a.Branch, Title: title, Body: body}
}

// TaskChangeSet lists the git artifacts (published branches and their pull requests) of a task (no access check:
// TaskDetail checks it).
func (s *Service) TaskChangeSet(ctx context.Context, taskID string) ([]domain.GitArtifact, error) {
	if s.ChangeSets == nil {
		return nil, nil
	}
	return s.ChangeSets.TaskArtifacts(ctx, taskID)
}
