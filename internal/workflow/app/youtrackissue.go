package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// "Run the agent" on a YouTrack issue (KIN-379). It makes the same task as the tag intake: one per issue, whoever comes
// first. The approvals, the autonomy and the routing of the project apply as to any other task.

// YouTrackIssueRun asks to start the agent for an issue. The integrations context authorised the person (may start AI in the
// project) and checked that they see the issue.
type YouTrackIssueRun struct {
	ProjectID string
	IssueID   string
	Title     string // untrusted: validated as a task title
	// Repository to start in ("": the project's main one) and AI CLI to take first ("": as the project is set up).
	Repository string
	Agent      string
	// Plan: the person may start agents (the projects context's CanStartAgent). Without it the task waits for one who may.
	Plan      bool
	Principal auth.Principal
	// RequestKey is the run's key (KIN-397): a retry with it gets the task the first try created.
	RequestKey string
}

// YouTrackIssueStart is what a run led to.
type YouTrackIssueStart struct {
	TaskID  string
	Created bool
	// Planned: planning started now. Active: the issue's task was already under way and nothing changed.
	Planned, Active bool
	// Waits: the task is there, not planned or failed, and this person may not have it planned.
	Waits bool
	// Replaced is the finished task the new one follows; "" when there was none.
	Replaced string
	// Again: an earlier try with the same key created the task (KIN-397); nothing changed now. Created and Planned
	// say what that try did.
	Again bool
}

// StartForYouTrackIssue starts the agent for an issue: a new task, the one the intake made but nobody planned, or a failed
// one again. A completed or cancelled task lets go of the issue and a new one takes it.
func (s *Service) StartForYouTrackIssue(ctx context.Context, r YouTrackIssueRun) (YouTrackIssueStart, error) {
	if r.Plan && s.Planning == nil && !s.DemoPlanner {
		return YouTrackIssueStart{}, ErrPlannerUnavailable
	}
	if err := validRequestKey(r.RequestKey); err != nil {
		return YouTrackIssueStart{}, err
	}
	var out YouTrackIssueStart
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		out = YouTrackIssueStart{}
		if t, found, err := s.earlier(ctx, r.ProjectID, r.Principal.UserID, r.RequestKey); err != nil {
			return err
		} else if found && t.YouTrackIssue != r.IssueID { // the key of another submission: no answer of this one
			return &domain.ValidationError{Field: "requestKey", Code: "reused"}
		} else if found {
			out = YouTrackIssueStart{TaskID: t.ID, Created: true, Planned: t.State != domain.TaskCreated, Again: true}
			return nil
		}
		t, err := s.Repo.TaskByIssue(ctx, r.ProjectID, r.IssueID)
		switch {
		case errors.Is(err, domain.ErrNotFound):
			return s.createForIssue(ctx, r, &out)
		case err != nil:
			return err
		case t.State == domain.TaskCompleted || t.State == domain.TaskCancelled:
			if err := s.Repo.ReleaseIssue(ctx, t.ID); err != nil {
				return err
			}
			out.Replaced = t.ID
			return s.createForIssue(ctx, r, &out)
		}
		own := s.mayWork(ctx, r.Principal, t) == nil
		if t.State == domain.TaskFailed && r.Plan && !own { // a member does not take over another's task: they start their own
			if err := s.Repo.ReleaseIssue(ctx, t.ID); err != nil {
				return err
			}
			out.Replaced = t.ID
			return s.createForIssue(ctx, r, &out)
		}
		out.TaskID = t.ID
		if t.State != domain.TaskCreated && t.State != domain.TaskFailed {
			out.Active = true
			return nil
		}
		if !r.Plan || !own {
			out.Waits = true
			return nil
		}
		// What is chosen now counts, also "as the project is set up": the form shows the choice every time.
		if t.Repository != r.Repository || t.Agent != r.Agent {
			if _, err := s.updateTask(ctx, t.ID, func(_ context.Context, t *domain.Task, _ time.Time) error {
				t.Repository, t.Agent = r.Repository, r.Agent
				return nil
			}); err != nil {
				return err
			}
		}
		return s.planForIssue(ctx, r, &out)
	})
	return out, err
}

func (s *Service) createForIssue(ctx context.Context, r YouTrackIssueRun, out *YouTrackIssueStart) error {
	t, err := s.newTask(ctx, r.ProjectID, cutTitle(r.Title), r.IssueID, r.Principal.UserID)
	if err != nil {
		return err
	}
	t.Repository, t.Agent, t.RequestKey = r.Repository, r.Agent, r.RequestKey
	if err := s.Repo.CreateTask(ctx, &t); err != nil {
		return err
	}
	out.TaskID, out.Created = t.ID, true
	if !r.Plan {
		return nil
	}
	return s.planForIssue(ctx, r, out)
}

// planForIssue goes the way of the Plan button, with its checks.
func (s *Service) planForIssue(ctx context.Context, r YouTrackIssueRun, out *YouTrackIssueStart) error {
	if _, err := s.StartPlanning(ctx, r.Principal, out.TaskID); err != nil {
		return err
	}
	out.Planned = true
	return nil
}

// Why an AI CLI cannot be chosen for a task now.
const (
	OfferNotAllowed   = "not_allowed"   // off, or bound to no role, in the Owner's or the project's settings
	OfferNoMachine    = "no_machine"    // no machine of the project is connected and has room
	OfferNotInstalled = "not_installed" // none of them has it
	OfferSignedOut    = "signed_out"    // it is signed out, or refused by its billing, on each that has it
	OfferLimit        = "limit"         // its usage limit is reached on each that has it
	OfferAddressCheck = "address_check" // the Owner has not confirmed the machine's address yet (KIN-289)
)

// AgentOffer says whether an AI CLI can be chosen for a task of the project.
type AgentOffer struct {
	Agent     string
	Available bool
	Reason    string // an Offer… code when not available
}

// AgentOffers looks at what the project's routing permits for planning or implementing and at what its machines have, with
// the rules the scheduler places steps by. signedOut (nil: unknown) reports a CLI that its machine says is signed out.
func (s *Service) AgentOffers(ctx context.Context, projectID string, agents []string, signedOut func(runnerID, agent string) bool) ([]AgentOffer, error) {
	out := make([]AgentOffer, 0, len(agents))
	if s.Agents == nil {
		for _, a := range agents {
			out = append(out, AgentOffer{Agent: a, Reason: OfferNotAllowed})
		}
		return out, nil
	}
	permitted := map[string]bool{}
	var cooling func(runnerID, agent string) (domain.Cooling, bool)
	for _, role := range []string{RolePlanner, domain.StepRoleImplementer} {
		r, err := s.Agents.Route(ctx, projectID, role, "")
		if err != nil {
			return nil, fmt.Errorf("routing the %s: %w", role, err)
		}
		for _, c := range r.Chain {
			permitted[c.Agent] = true
		}
		cooling = r.Cooling
	}
	cands, err := s.Runners.Candidates(ctx, projectID)
	if err != nil {
		return nil, fmt.Errorf("runner candidates: %w", err)
	}
	for _, a := range agents {
		o := AgentOffer{Agent: a}
		if !permitted[a] {
			o.Reason = OfferNotAllowed
		} else {
			o.Reason = offerReason(cands, a, cooling, signedOut)
		}
		o.Available = o.Reason == ""
		out = append(out, o)
	}
	return out, nil
}

func offerReason(cands []Candidate, agent string, cooling func(runnerID, agent string) (domain.Cooling, bool), signedOut func(runnerID, agent string) bool) string {
	up := slices.DeleteFunc(slices.Clone(cands), func(c Candidate) bool { return !c.Eligible(nil) })
	if len(up) == 0 {
		return OfferNoMachine
	}
	has := slices.DeleteFunc(up, func(c Candidate) bool { return !c.Eligible([]string{agent}) })
	if len(has) == 0 {
		return OfferNotInstalled
	}
	var seen []string
	for _, c := range has {
		why := ""
		if cooling != nil {
			if h, cool := cooling(c.ID, agent); cool && h.NeedsOwner {
				why = OfferSignedOut
			} else if cool {
				why = OfferLimit
			}
		}
		switch {
		case c.NoAI:
			why = OfferAddressCheck
		case why == "" && signedOut != nil && signedOut(c.ID, agent):
			why = OfferSignedOut
		}
		if why == "" {
			return ""
		}
		seen = append(seen, why)
	}
	for _, why := range []string{OfferLimit, OfferSignedOut} { // what ends by itself first
		if slices.Contains(seen, why) {
			return why
		}
	}
	return OfferAddressCheck
}
