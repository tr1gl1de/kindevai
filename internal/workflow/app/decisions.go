package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// Decision requests (KIN-480, domain/decision.go): the step of an agent that asked the owner waits; the owner answers
// with one of the offered options and the next claim of the step resumes the agent's CLI session with the answer.

// DecisionRepository stores decision requests in the caller's transaction.
type DecisionRepository interface {
	// CreateDecision stores a new request; created is false when its attempt (step, fence) already has one.
	CreateDecision(ctx context.Context, d domain.Decision) (created bool, err error)
	SaveDecision(ctx context.Context, d domain.Decision) error
	// Decision returns the request with id; domain.ErrNotFound.
	Decision(ctx context.Context, id string) (domain.Decision, error)
	// TaskDecisions returns the task's newest limit requests, newest first.
	TaskDecisions(ctx context.Context, taskID string, limit int) ([]domain.Decision, error)
	// StepDecisions returns the step's newest limit requests, oldest first.
	StepDecisions(ctx context.Context, stepID string, limit int) ([]domain.Decision, error)
	// OpenDecisions returns at most limit open requests, the soonest to expire first.
	OpenDecisions(ctx context.Context, limit int) ([]domain.Decision, error)
	// StepAutoDecisions counts all the step's requests answered with the agent's recommendation (KIN-482).
	StepAutoDecisions(ctx context.Context, stepID string) (int, error)
}

// Audit kinds of decision requests.
const (
	KindDecisionRequested = "workflow.decision_requested" // the runner's agent asked (actor: the runner)
	KindDecisionAnswered  = "workflow.decision_answered"  // the owner answered
	KindDecisionExpired   = "workflow.decision_expired"   // nobody answered in time: the step failed
	KindDecisionCancelled = "workflow.decision_cancelled" // the runner holding its session was lost: the step starts over
	// KindDecisionAutoAnswered: nobody was asked, the agent's recommended option was taken by the owner's setting
	// (KIN-482).
	KindDecisionAutoAnswered = "workflow.decision_auto_answered"
)

// DecisionGate is the Owner's switch for decision requests (KIN-482, the approvals context), asked in the report's
// transaction: whether the agent's recommended option may be taken instead of waiting, for every one of the
// repositories (the step's and those it may read; the strictest decides), and the setting that allows it (nil: ask).
// RecommendedTaken journals the taken option for the task with that setting.
type DecisionGate interface {
	MayTakeRecommended(ctx context.Context, taskID string, repositories []string) (*Allowance, error)
	// revision and risk are those of the plan the request's run executes.
	RecommendedTaken(ctx context.Context, taskID, repository, decisionID, option string, revision int, risk string, by Allowance) error
}

// MaxAutoDecisions bounds the recommendations taken in one step without the owner: an agent that keeps asking cannot
// loop on its own answers; the next request waits for the owner.
const MaxAutoDecisions = 3

// DecisionRunnerLost is why a request is cancelled when the runner that held its session and branch is released.
const DecisionRunnerLost = "runner_lost"

// DecisionPRMerged (a sentence, shown as it is) is why a request is cancelled when its step's pull request was merged meanwhile (KIN-611).
const DecisionPRMerged = "the pull request was merged on GitHub meanwhile"

// MaxTaskDecisions bounds the requests a task lists; maxStepDecisions those an attempt's prompt carries.
const (
	MaxTaskDecisions = 50
	maxStepDecisions = 10
)

// ErrDecisionsUnavailable: decision requests are not configured in this process.
var ErrDecisionsUnavailable = errors.New("workflow: decision requests not configured")

// Channels an owner's answer came through (the audit's "channel", KIN-498).
const (
	ChannelWeb      = "web"
	ChannelTelegram = "telegram"
)

// Refusals of an answer pressed in a chat (KIN-498).
var (
	// ErrChatPressRefused: the press was not signed for this request, option and Telegram user.
	ErrChatPressRefused = fmt.Errorf("the button was not made for this answer: %w", ErrForbidden)
	// ErrAnswerInApp: the request may only be answered in the app (a confirmation, or an L2/L3 plan whose answer needs a
	// step-up).
	ErrAnswerInApp = fmt.Errorf("this decision is answered in the app: %w", ErrForbidden)
)

// DecisionClosed is a request that stopped waiting for the owner (KIN-498): answered (Option, Label, By the login of who
// answered, Channel), expired or cancelled (By and Channel empty).
type DecisionClosed struct {
	DecisionID, TaskID string
	State              domain.DecisionState
	Option, Label      string
	Words              bool // answered in the owner's own words (KIN-515): no option, no label
	By, Channel        string
	At                 time.Time
}

// DecisionNotifier is told, in the transaction that closes it, about a request that stopped waiting for the owner.
type DecisionNotifier interface {
	DecisionClosed(ctx context.Context, e DecisionClosed) error
}

// decisionClosed tells the notifier, if any, that d closed (by: the login of who answered; channel: how).
func (s *Service) decisionClosed(ctx context.Context, d domain.Decision, by, channel string) error {
	if s.DecisionNotices == nil || d.State == domain.DecisionOpen {
		return nil
	}
	e := DecisionClosed{DecisionID: d.ID, TaskID: d.TaskID, State: d.State, At: s.now()}
	if d.ClosedAt != nil {
		e.At = *d.ClosedAt
	}
	if d.State == domain.DecisionAnswered {
		o, _ := d.Request.Option(d.Choice)
		e.Option, e.Label, e.By, e.Channel = o.ID, o.Label, by, channel
		if d.Text != "" {
			e.Label, e.Words = "", true // the words are not copied into a chat message; the notifier says it in the reader's language
		}
	}
	return s.DecisionNotices.DecisionClosed(ctx, e)
}

// saveClosed saves d, which just closed without an answer, and announces it.
func (s *Service) saveClosed(ctx context.Context, d domain.Decision) error {
	if err := s.Decisions.SaveDecision(ctx, d); err != nil {
		return err
	}
	return s.decisionClosed(ctx, d, "", "")
}

func (s *Service) decisionTTL() time.Duration {
	if s.DecisionTTL > 0 {
		return s.DecisionTTL
	}
	return domain.DefaultDecisionTTL
}

// decisionAsked stores the request of the attempt (step, fence) that just paused its step, in the report's transaction.
// Without a decision store the step cannot be answered: it fails with the reason instead of waiting for nothing.
func (s *Service) decisionAsked(ctx context.Context, e *domain.Execution, stepID, runnerID string, fence int64, now time.Time) error {
	st := e.Step(stepID)
	if st == nil {
		return nil
	}
	req, ok := st.PendingDecision(fence)
	if !ok {
		return nil
	}
	if s.Decisions == nil {
		return e.FailUndecided(stepID, "the agent asked for a decision, but decision requests are not configured", now)
	}
	t, err := s.Repo.Task(ctx, e.TaskID)
	if err != nil {
		return err
	}
	a := st.Attempts[len(st.Attempts)-1]
	d := domain.NewDecision(s.NewID(), domain.DecisionRef{TaskID: t.ID, ProjectID: t.ProjectID, ExecutionID: e.ID, StepID: st.ID,
		StepKey: st.Key, Fence: fence, RunnerID: runnerID, Agent: a.Agent, Session: a.Report.Session}, req, now, s.decisionTTL())
	// One open request per step: an earlier one still open cannot be answered any more (its attempt is over).
	earlier, err := s.Decisions.StepDecisions(ctx, st.ID, maxStepDecisions)
	if err != nil {
		return err
	}
	for _, o := range earlier {
		if o.Fence != fence && o.Cancel(DecisionStale, now) {
			if err := s.saveClosed(ctx, o); err != nil {
				return err
			}
		}
	}
	created, err := s.Decisions.CreateDecision(ctx, d)
	if err != nil || !created {
		return err
	}
	if err := s.record(ctx, auditapp.Entry{Actor: auditapp.Runner(runnerID, ""), Kind: KindDecisionRequested, ProjectID: t.ProjectID,
		Subject: auditSubjectTaskPrefix + t.ID, Details: map[string]string{"decision": d.ID, "step": st.Key,
			"kind": string(req.Kind)}}); err != nil {
		return err
	}
	taken, err := s.takeRecommended(ctx, e, t, &d, now)
	if err != nil || taken {
		return err
	}
	// KIN-482: who may answer hears of it (Telegram, through the outbox); the question is the agent's untrusted text.
	answerers, err := s.decisionAnswerers(ctx, t)
	if err != nil {
		return err
	}
	// KIN-498: the options go along; a chat may offer them as buttons only where no step-up is needed.
	rev, err := s.Repo.Revision(ctx, t.ID, e.PlanRevision)
	if err != nil {
		return err
	}
	return s.notify(ctx, t, TaskEvent{Kind: EventDecision, Seq: d.ID, Question: d.Request.Question, Participants: answerers,
		Decision: &DecisionNotice{ID: d.ID, Options: d.Request.Options, InChat: d.Request.AnswerableInChat(rev.Risk())}})
}

// decisionAnswerers names who may answer the task's decision besides the managers (whom the notifier always tells):
// the member who created the task while they may start agents (mayWork); nobody else.
func (s *Service) decisionAnswerers(ctx context.Context, t domain.Task) ([]string, error) {
	if t.CreatedBy == "" || s.Access == nil {
		return nil, nil
	}
	who, err := s.Access.Starter(ctx, t.ProjectID, t.CreatedBy)
	if err != nil || !who.MayStart {
		return nil, err
	}
	return []string{t.CreatedBy}, nil
}

// takeRecommended answers the new request with the agent's recommended option when the owner's setting allows it
// (KIN-482, KB KIN-A-20): a choice with a recommendation on an L0/L1 plan (domain.Decision.TakeRecommended), at most
// MaxAutoDecisions in the step (all its requests counted), with the switch on for the step's repository
// and every one it reads. Only the plan and the owner's setting decide — the agent's text chooses nothing but which of
// its own options it recommends. The step returns to READY at once; journalled and audited.
func (s *Service) takeRecommended(ctx context.Context, e *domain.Execution, t domain.Task, d *domain.Decision,
	now time.Time) (bool, error) {
	if s.AutoDecide == nil || d.Request.Kind != domain.DecisionChoice || d.Request.Recommended == "" {
		return false, nil
	}
	if auto, err := s.Decisions.StepAutoDecisions(ctx, d.StepID); err != nil || auto >= MaxAutoDecisions {
		return false, err
	}
	rev, err := s.Repo.Revision(ctx, t.ID, e.PlanRevision)
	if err != nil {
		return false, err
	}
	if !domain.AutoDecidable(rev.Risk()) {
		return false, nil
	}
	plan := rev.Plan()
	i := slices.IndexFunc(plan.Steps, func(ps domain.PlanStep) bool { return ps.Key == d.StepKey })
	if i < 0 {
		return false, nil
	}
	ps := plan.Steps[i]
	by, err := s.AutoDecide.MayTakeRecommended(ctx, t.ID, append([]string{ps.Repository}, plan.ReadsOf(ps)...))
	if err != nil || by == nil || !d.TakeRecommended(rev.Risk(), now) {
		return false, err
	}
	if err := e.ResumeDecided(d.StepID, now); err != nil {
		return false, err
	}
	if err := s.Decisions.SaveDecision(ctx, *d); err != nil {
		return false, err
	}
	if err := s.AutoDecide.RecommendedTaken(ctx, t.ID, ps.Repository, d.ID, d.Choice, rev.Number(), string(rev.Risk()), *by); err != nil {
		return false, err
	}
	details := map[string]string{"decision": d.ID, "step": d.StepKey, "option": d.Choice, "risk": string(rev.Risk()),
		"enabledBy": by.By}
	if !by.At.IsZero() {
		details["enabledAt"] = by.At.UTC().Format(time.RFC3339)
	}
	return true, s.record(ctx, auditapp.Entry{Actor: auditapp.System(), Kind: KindDecisionAutoAnswered, ProjectID: t.ProjectID,
		Subject: auditSubjectTaskPrefix + t.ID, Details: details})
}

// DecisionsOf is a task's decision requests (newest first) and whether the caller may answer an open one.
type DecisionsOf struct {
	Decisions []domain.Decision
	CanAnswer bool
}

// TaskDecisions lists the task's decision requests to anyone who sees the task (domain.ErrNotFound otherwise). An open
// request whose step no longer waits for it (the task was cancelled, the run failed) is shown cancelled: the sweep
// closes it.
func (s *Service) TaskDecisions(ctx context.Context, p auth.Principal, taskID string) (DecisionsOf, error) {
	if s.Decisions == nil {
		return DecisionsOf{}, ErrDecisionsUnavailable
	}
	t, err := s.Repo.Task(ctx, taskID)
	if err != nil {
		return DecisionsOf{}, err
	}
	v, err := s.visible(ctx, p)
	if err != nil {
		return DecisionsOf{}, err
	}
	if _, ok := v[t.ProjectID]; !ok {
		return DecisionsOf{}, domain.ErrNotFound
	}
	ds, err := s.Decisions.TaskDecisions(ctx, t.ID, MaxTaskDecisions)
	if err != nil {
		return DecisionsOf{}, err
	}
	out := DecisionsOf{Decisions: ds}
	open := false
	for i := range out.Decisions {
		d := &out.Decisions[i]
		if d.State != domain.DecisionOpen {
			continue
		}
		waits, err := s.decisionWaits(ctx, *d)
		if err != nil {
			return DecisionsOf{}, err
		}
		if !waits {
			d.Cancel(DecisionStale, s.now())
			continue
		}
		if d.Expire(s.now()) { // shown as it is; the sweep or an answer fails the step
			continue
		}
		open = true
	}
	out.CanAnswer = open && s.mayWork(ctx, p, t) == nil
	return out, nil
}

// DecisionStale is why a request whose step no longer waits for it is cancelled.
const DecisionStale = "the step no longer waits for this decision (the task was cancelled or its run ended)"

// decisionWaits reports whether the request's step still waits for it (its execution runs, the step is WAITING for the
// decision of this attempt).
func (s *Service) decisionWaits(ctx context.Context, d domain.Decision) (bool, error) {
	if d.Planning() {
		return s.planningDecisionWaits(ctx, d)
	}
	e, err := s.Repo.ExecutionByStep(ctx, d.StepID)
	if errors.Is(err, domain.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	st := e.Step(d.StepID)
	if e.State != domain.ExecutionRunning || st == nil {
		return false, nil
	}
	_, ok := st.PendingDecision(d.Fence)
	return ok, nil
}

// AnswerDecisionAs records the answer of someone who may work on the task to its open request: option must be one of
// the request's options (domain.ErrDecisionOption). The same answer again changes nothing (changed false); another
// answer, or any to a closed request, is domain.ErrDecisionClosed. The step returns to READY and its next claim resumes
// the agent's session with the answer. A request whose step no longer waits for it is closed as cancelled.
func (s *Service) AnswerDecisionAs(ctx context.Context, p auth.Principal, taskID, decisionID, option string) (domain.Decision, bool, error) {
	return s.answerDecision(ctx, p, decisionID, ChannelWeb, func(_ context.Context, d domain.Decision, t domain.Task) (string, string, error) {
		if d.TaskID != taskID || t.ID != taskID {
			return "", "", domain.ErrNotFound
		}
		return option, "", nil
	})
}

// AnswerDecisionTextAs records the owner's answer in their own words instead of an option (KIN-515): a choice only,
// plain text within domain.MaxDecisionAnswer (domain.ErrDecisionAnswer). Everything else is as AnswerDecisionAs: the
// same text again changes nothing, another answer is domain.ErrDecisionClosed, the next claim resumes the session with
// the text as untrusted data.
func (s *Service) AnswerDecisionTextAs(ctx context.Context, p auth.Principal, taskID, decisionID, text string) (domain.Decision, bool, error) {
	return s.answerDecision(ctx, p, decisionID, ChannelWeb, func(_ context.Context, d domain.Decision, t domain.Task) (string, string, error) {
		if d.TaskID != taskID || t.ID != taskID {
			return "", "", domain.ErrNotFound
		}
		return "", text, nil
	})
}

// AnswerDecisionInChat records the answer pressed on a button of a chat message (KIN-498, channel e.g. telegram): the
// option at index option of the request, when verify confirms the button was signed for that option and the presser.
// Only who may work on the task at press time may answer, and only a choice on an L0/L1 plan (ErrAnswerInApp
// otherwise: those need the app and its step-up); everything else is as AnswerDecisionAs, in one transaction, so a
// press races safely with an answer in the app, the expiry and a cancellation.
func (s *Service) AnswerDecisionInChat(ctx context.Context, p auth.Principal, decisionID string, option int, channel string,
	verify func(optionID string) bool) (domain.Decision, bool, error) {
	return s.answerDecision(ctx, p, decisionID, channel, func(ctx context.Context, d domain.Decision, t domain.Task) (string, string, error) {
		if option < 0 || option >= len(d.Request.Options) {
			return "", "", domain.ErrDecisionOption
		}
		id := d.Request.Options[option].ID
		if verify == nil || !verify(id) {
			return "", "", ErrChatPressRefused
		}
		if d.State != domain.DecisionOpen {
			return id, "", nil // answered, expired or cancelled: the answer says how
		}
		if d.Planning() {
			return "", "", ErrAnswerInApp // KIN-518: answered in the plan discussion in the app
		}
		e, err := s.Repo.Execution(ctx, d.ExecutionID)
		if err != nil {
			return "", "", err
		}
		rev, err := s.Repo.Revision(ctx, t.ID, e.PlanRevision)
		if err != nil {
			return "", "", err
		}
		if !d.Request.AnswerableInChat(rev.Risk()) {
			return "", "", ErrAnswerInApp
		}
		return id, "", nil
	})
}

// answerDecision is the one path of an owner's answer: pick checks the request against its task and names the option
// (after the caller's right to work on the task is checked); the answer is audited with its channel and announced.
func (s *Service) answerDecision(ctx context.Context, p auth.Principal, decisionID, channel string,
	pick func(ctx context.Context, d domain.Decision, t domain.Task) (option, text string, err error)) (domain.Decision, bool, error) {
	if s.Decisions == nil {
		return domain.Decision{}, false, ErrDecisionsUnavailable
	}
	var out domain.Decision
	changed := false
	var refused error
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		changed, refused = false, nil
		d, err := s.Decisions.Decision(ctx, decisionID)
		if err != nil {
			return err
		}
		t, err := s.Repo.Task(ctx, d.TaskID)
		if err != nil {
			return err
		}
		if err := s.mayWork(ctx, p, t); err != nil {
			return err
		}
		option, text, err := pick(ctx, d, t)
		if err != nil {
			return err
		}
		now := s.now()
		if text == "" && !d.Request.Offered(option) {
			return domain.ErrDecisionOption
		}
		if d.State == domain.DecisionOpen {
			waits, err := s.decisionWaits(ctx, d)
			if err != nil {
				return err
			}
			switch {
			case !waits: // closed now (kept), refused to the caller
				d.Cancel(DecisionStale, now)
				if err := s.saveClosed(ctx, d); err != nil {
					return err
				}
			case !now.Before(d.ExpiresAt): // the sweep has not run yet
				if err := s.expireDecision(ctx, &d, now); err != nil {
					return err
				}
			}
			if d.State != domain.DecisionOpen {
				out, refused = d, fmt.Errorf("%w: %s", domain.ErrDecisionClosed, d.State)
				return nil
			}
		}
		if text != "" {
			changed, err = d.AnswerText(text, p.UserID, now)
		} else {
			changed, err = d.Answer(option, p.UserID, now)
		}
		if err != nil || !changed {
			out = d
			return err
		}
		if d.Planning() {
			// KIN-518: the answer goes back into the plan discussion as the owner's next message (untrusted data to the planner).
			if _, _, err := s.postMessage(ctx, p, t.ID, planningAnswerText(d), "", true); err != nil {
				return err
			}
		} else if err := s.updateExecution(ctx, d.StepID, func(_ context.Context, e *domain.Execution, now time.Time) error {
			return e.ResumeDecided(d.StepID, now)
		}); err != nil {
			return err
		}
		if err := s.Decisions.SaveDecision(ctx, d); err != nil {
			return err
		}
		out = d
		details := map[string]string{"decision": d.ID, "step": d.StepKey, "option": option, "channel": channel}
		if text != "" {
			details["text"] = "true" // the words themselves stay out of the audit
		}
		if err := s.record(ctx, auditapp.Entry{Actor: auditapp.UserActor(p), Kind: KindDecisionAnswered, ProjectID: t.ProjectID,
			Subject: auditSubjectTaskPrefix + t.ID, Details: details}); err != nil {
			return err
		}
		return s.decisionClosed(ctx, d, p.Login, channel)
	})
	if err == nil && refused != nil {
		return out, false, refused
	}
	return out, changed, err
}

// CheckAnswerDecisionAs refuses an answer before a step-up (an unknown task or request, a caller who may not work on the
// task, an option the request does not offer) and returns the risk of the plan the request's run executes, "" when the
// request is not open (the answer itself says why, or repeats an answer). An L2 answer needs the step-up of an approval,
// an L3 answer a single-use one (KIN-480 review): the owner's choice steers the agent like an approval does.
// AnswerDecisionAs checks everything again in its transaction.
func (s *Service) CheckAnswerDecisionAs(ctx context.Context, p auth.Principal, taskID, decisionID, option string) (domain.Risk, error) {
	return s.checkAnswer(ctx, p, taskID, decisionID, func(d domain.Decision) error {
		if !d.Request.Offered(option) {
			return domain.ErrDecisionOption
		}
		return nil
	})
}

// CheckAnswerDecisionTextAs is CheckAnswerDecisionAs for an answer in the owner's own words (KIN-515): the request must
// be a choice and the text plain, non-empty and bounded.
func (s *Service) CheckAnswerDecisionTextAs(ctx context.Context, p auth.Principal, taskID, decisionID, text string) (domain.Risk, error) {
	return s.checkAnswer(ctx, p, taskID, decisionID, func(d domain.Decision) error {
		probe := d
		probe.State, probe.ExpiresAt = domain.DecisionOpen, time.Now().Add(time.Hour)
		_, err := probe.AnswerText(text, "", time.Now())
		return err
	})
}

func (s *Service) checkAnswer(ctx context.Context, p auth.Principal, taskID, decisionID string, valid func(domain.Decision) error) (domain.Risk, error) {
	if s.Decisions == nil {
		return "", ErrDecisionsUnavailable
	}
	t, err := s.Repo.Task(ctx, taskID)
	if err != nil {
		return "", err
	}
	if err := s.mayWork(ctx, p, t); err != nil {
		return "", err
	}
	d, err := s.Decisions.Decision(ctx, decisionID)
	if err != nil {
		return "", err
	}
	if d.TaskID != t.ID {
		return "", domain.ErrNotFound
	}
	if err := valid(d); err != nil {
		return "", err
	}
	if d.State != domain.DecisionOpen {
		return "", nil
	}
	if d.Planning() {
		return domain.RiskL0, nil // KIN-518: nothing runs and no plan changes on this answer: no step-up
	}
	e, err := s.Repo.Execution(ctx, d.ExecutionID)
	if err != nil {
		return "", err
	}
	rev, err := s.Repo.Revision(ctx, t.ID, e.PlanRevision)
	if err != nil {
		return "", err
	}
	return rev.Risk(), nil
}

// expireDecision closes an open request past its expiry and fails its step (the task fails with the reason), audited.
func (s *Service) expireDecision(ctx context.Context, d *domain.Decision, now time.Time) error {
	if !d.Expire(now) {
		return nil
	}
	if err := s.saveClosed(ctx, *d); err != nil {
		return err
	}
	msg := "the agent's decision request was " + d.Reason
	if d.Planning() { // the plan discussion simply goes on without an answer
		return s.record(ctx, auditapp.Entry{Actor: auditapp.System(), Kind: KindDecisionExpired, ProjectID: d.ProjectID,
			Subject: auditSubjectTaskPrefix + d.TaskID, Details: map[string]string{"decision": d.ID, "step": d.StepKey}})
	}
	if err := s.updateExecution(ctx, d.StepID, func(_ context.Context, e *domain.Execution, now time.Time) error {
		if st := e.Step(d.StepID); st == nil || e.State != domain.ExecutionRunning {
			return nil
		} else if _, ok := st.PendingDecision(d.Fence); !ok {
			return nil
		}
		return e.FailUndecided(d.StepID, msg, now)
	}); err != nil && !errors.Is(err, domain.ErrNotFound) {
		return err
	}
	return s.record(ctx, auditapp.Entry{Actor: auditapp.System(), Kind: KindDecisionExpired, ProjectID: d.ProjectID,
		Subject: auditSubjectTaskPrefix + d.TaskID, Details: map[string]string{"decision": d.ID, "step": d.StepKey}})
}

// SweepDecisions closes the open requests that are past their expiry (their steps fail) or whose step no longer waits
// for them (cancelled). It returns how many expired; one pass takes at most sweepBatch requests.
func (s *Service) SweepDecisions(ctx context.Context) (int, error) {
	if s.Decisions == nil {
		return 0, nil
	}
	open, err := s.Decisions.OpenDecisions(ctx, sweepBatch)
	if err != nil {
		return 0, err
	}
	expired := 0
	var failed []error
	for _, d := range open {
		expiring := false
		err := s.Tx.InTx(ctx, func(ctx context.Context) error {
			d, err := s.Decisions.Decision(ctx, d.ID)
			if err != nil || d.State != domain.DecisionOpen {
				return err
			}
			now := s.now()
			waits, err := s.decisionWaits(ctx, d)
			if err != nil {
				return err
			}
			if !waits {
				d.Cancel(DecisionStale, now)
				return s.saveClosed(ctx, d)
			}
			if now.Before(d.ExpiresAt) {
				return nil
			}
			expiring = true
			return s.expireDecision(ctx, &d, now)
		})
		switch {
		case err != nil:
			failed = append(failed, fmt.Errorf("closing decision request %s: %w", d.ID, err))
		case expiring: // counted only once the expiry is committed (KIN-635)
			expired++
		}
	}
	return expired, errors.Join(failed...)
}

// stepAnswers are the answered requests of the step (oldest first, at most maxStepDecisions) an implementation's
// prompt carries; none without a decision store.
func (s *Service) stepAnswers(ctx context.Context, st *domain.Step) ([]domain.Decision, error) {
	if s.Decisions == nil {
		return nil, nil
	}
	ds, err := s.Decisions.StepDecisions(ctx, st.ID, maxStepDecisions)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(ds, func(d domain.Decision) bool { return d.State != domain.DecisionAnswered }), nil
}

// decisionsCarried gives the first claim after an answer, on the runner that holds the asking attempt's session, the
// session to resume (a claim that lapsed before its attempt started passes it on). The answers themselves are in the
// prompt (stepAssignment). A reviewer or publisher resumes nothing.
func (s *Service) decisionsCarried(ctx context.Context, st *domain.Step, a *Assignment, answers []domain.Decision, runnerID string, fence int64) error {
	if s.Decisions == nil || len(answers) == 0 || a.Role == domain.StepRoleReviewer || a.Role == domain.StepRolePublisher {
		return nil
	}
	last := answers[len(answers)-1]
	started := slices.ContainsFunc(st.Attempts, func(at domain.Attempt) bool { return at.Fence == last.ResumedFence })
	if last.ResumedFence != 0 && started {
		return nil
	}
	if runnerID == last.RunnerID {
		a.Resume = last.Session
	}
	last.ResumedFence = fence
	return s.Decisions.SaveDecision(ctx, last)
}

// waitingDecisions are the (step, fence) of e's steps waiting for a decision.
func waitingDecisions(e *domain.Execution) map[string]int64 {
	out := map[string]int64{}
	for _, st := range e.Steps {
		if st.State == domain.StepWaiting && st.WaitReason == domain.WaitDecision && len(st.Attempts) > 0 {
			out[st.ID] = st.Attempts[len(st.Attempts)-1].Fence
		}
	}
	return out
}

// decisionsLost cancels, audited, the open requests of the steps that waited for a decision before the change and no
// longer do: the runner holding their session and branch is gone and the steps start over (DecisionRunnerLost), or
// their round ended (DecisionPRMerged).
func (s *Service) decisionsLost(ctx context.Context, before map[string]int64, after *domain.Execution, reason string, now time.Time) error {
	if s.Decisions == nil {
		return nil
	}
	still := waitingDecisions(after)
	for stepID, fence := range before {
		if still[stepID] == fence {
			continue
		}
		ds, err := s.Decisions.StepDecisions(ctx, stepID, maxStepDecisions)
		if err != nil {
			return err
		}
		for _, d := range ds {
			if d.Fence != fence || !d.Cancel(reason, now) {
				continue
			}
			if err := s.saveClosed(ctx, d); err != nil {
				return err
			}
			if err := s.record(ctx, auditapp.Entry{Actor: auditapp.System(), Kind: KindDecisionCancelled, ProjectID: d.ProjectID,
				Subject: auditSubjectTaskPrefix + d.TaskID, Details: map[string]string{"decision": d.ID, "step": d.StepKey,
					"reason": reason}}); err != nil {
				return err
			}
		}
	}
	return nil
}

// DecisionOpen reports whether the request still waits for the owner (open and not past its expiry); an unknown
// request does not (KIN-498: the Alert Center drops the notice of a request closed before it went out).
func (s *Service) DecisionOpen(ctx context.Context, decisionID string) (bool, error) {
	if s.Decisions == nil {
		return false, nil
	}
	d, err := s.Decisions.Decision(ctx, decisionID)
	if errors.Is(err, domain.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return d.State == domain.DecisionOpen && s.now().Before(d.ExpiresAt), nil
}

// DecisionReplaced is why an open planning request is cancelled when the planner offers new options.
const DecisionReplaced = "the planner offered new options"

// planningDecisionWaits: a request of the plan discussion (KIN-518) waits while the task's plan may still change and
// its turn is the task's latest one, finished: a newer message or answer made it stale.
func (s *Service) planningDecisionWaits(ctx context.Context, d domain.Decision) (bool, error) {
	if s.Planning == nil {
		return false, nil
	}
	t, err := s.Repo.Task(ctx, d.TaskID)
	if errors.Is(err, domain.ErrNotFound) {
		return false, nil
	}
	if err != nil || discussable(t) != nil {
		return false, err
	}
	run, err := s.Planning.LatestPlanningRun(ctx, d.TaskID)
	if errors.Is(err, domain.ErrNotFound) {
		return false, nil
	}
	return err == nil && run.StepID() == d.StepID && run.State == domain.PlanningSucceeded, err
}

// planningDecisionAsked stores the options a plan discussion answer offered (KIN-518) as an open request of the
// answering turn, in the completion's transaction: the ids come from the run as the Control Plane knows it, never
// from the agent's block. An earlier open request of the task is replaced; the same turn completing twice stores one.
func (s *Service) planningDecisionAsked(ctx context.Context, t domain.Task, run *domain.PlanningRun, req domain.DecisionRequest,
	now time.Time) error {
	earlier, err := s.Decisions.TaskDecisions(ctx, t.ID, MaxTaskDecisions)
	if err != nil {
		return err
	}
	for _, o := range earlier {
		if o.Planning() && (o.StepID != run.StepID() || o.Fence != run.Fence) && o.Cancel(DecisionReplaced, now) {
			if err := s.saveClosed(ctx, o); err != nil {
				return err
			}
		}
	}
	d := domain.NewDecision(s.NewID(), domain.DecisionRef{TaskID: t.ID, ProjectID: t.ProjectID, ExecutionID: run.StepID(),
		StepID: run.StepID(), StepKey: plannerStepKey, Fence: run.Fence, RunnerID: run.RunnerID, Agent: run.Agent,
		Session: run.Session}, req, now, s.decisionTTL())
	created, err := s.Decisions.CreateDecision(ctx, d)
	if err != nil || !created {
		return err
	}
	return s.record(ctx, auditapp.Entry{Actor: auditapp.Runner(run.RunnerID, ""), Kind: KindDecisionRequested, ProjectID: t.ProjectID,
		Subject: auditSubjectTaskPrefix + t.ID, Details: map[string]string{"decision": d.ID, "step": d.StepKey,
			"kind": string(req.Kind)}})
}

// planningAnswerText is the owner's message that carries the answer to the planner: the platform's words, the option's
// id and label or the owner's own text (all of it data in the prompt's untrusted block).
func planningAnswerText(d domain.Decision) string {
	if d.Text != "" {
		return "Answer to your question (in my own words): " + d.Text
	}
	o, _ := d.Request.Option(d.Choice)
	return fmt.Sprintf("Answer to your question: I choose %q (%s).", o.ID, o.Label)
}
