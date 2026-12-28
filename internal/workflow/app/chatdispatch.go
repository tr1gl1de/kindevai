package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/platform/plaintext"
	"github.com/tr1gl1de/kindevai/internal/platform/redact"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// The dispatch of the task chat (KIN-419). Each scheduler pass hands the QUEUED turns to a runner: the task chat's CLI
// chain, the runner and CLI that hold the session of the task's latest attempt first (resumed there), else any online
// runner of the project with a permitted CLI, its cool-downs and parallel limit respected. Only a runner that
// advertised execution.assign.chat gets a turn: an older one would run it as an ordinary attempt that may write,
// without the token cap. The assignment (role chat, the answer cap, the context package) goes into the runner's
// durable command log in the turn's transaction. A turn no runner can take stays QUEUED (the API says why); a RUNNING
// one past its cap FAILS and its CLI is stopped. The runner's answer is stored only while the turn is RUNNING under the
// assignment's fencing token: a late answer of a cancelled or failed turn stores nothing. An answer never creates
// steps or changes the plan.

// RoleChat is Assignment.Role of a chat turn (protocol.RoleChat): the runner runs it read-only with the token cap.
const RoleChat = "chat"

// chatStepKey names a chat turn's assignment for logs and fakes (it has no plan step).
const chatStepKey = "chat"

// Audit event kinds of the task chat's answers.
const (
	KindTaskChatAnswered = "task_chat.answered"
	KindTaskChatFailed   = "task_chat.failed"
)

// eventFailed is the runner event kind of a failed attempt (protocol.EventFailed).
const eventFailed = "execution.failed"

// MaxChatTurnsPerPass bounds the active turns one scheduler pass looks at (oldest first).
const MaxChatTurnsPerPass = 200

// DetailNoChatRunner: the project's online runners predate the task chat.
const DetailNoChatRunner = "waiting for a runner that answers chat turns: update the agent of a runner of this project"

// Bounds of what the context package reads.
const (
	chatNotes       = 20
	chatLogEvents   = 400 // the newest events of the attempt the log tail is read from
	chatLogKeep     = 16 << 10
	maxChatFileList = 50
)

// chatCandidates are the runners that may run a chat turn: those that advertised execution.assign.chat.
func chatCandidates(cands []Candidate) []Candidate {
	return slices.DeleteFunc(slices.Clone(cands), func(c Candidate) bool { return !c.Chats })
}

// chatHeld counts what each runner holds: the steps, the running reports and the RUNNING chat turns (each takes a slot of
// its limit).
func (s *Service) chatHeld(ctx context.Context) (map[string]int, error) {
	held, err := s.heldSlots(ctx)
	if err != nil || s.Chats == nil {
		return held, err
	}
	turns, err := s.Chats.ActiveChatTurns(ctx, MaxChatTurnsPerPass)
	if err != nil {
		return nil, err
	}
	for _, c := range turns {
		if c.State == domain.ChatRunning && c.RunnerID != "" {
			held[c.RunnerID]++
		}
	}
	return held, nil
}

// ScheduleChats runs the task chat pass on its own: the demo runner's (KIN-421), whose scheduler is off in demo mode.
func (s *Service) ScheduleChats(ctx context.Context) error { return s.scheduleChats(ctx) }

// scheduleChats is the scheduler's task chat pass.
func (s *Service) scheduleChats(ctx context.Context) error {
	if s.Chats == nil || s.Discussion == nil || s.Dispatcher == nil {
		return nil
	}
	turns, err := s.Chats.ActiveChatTurns(ctx, MaxChatTurnsPerPass)
	if err != nil {
		return err
	}
	var errs []error
	for _, c := range turns {
		if err := s.scheduleChatTurn(ctx, c.ID); err != nil && !errors.Is(err, domain.ErrConflict) {
			errs = append(errs, fmt.Errorf("chat turn %s: %w", c.ID, err))
		}
	}
	return errors.Join(errs...)
}

// scheduleChatTurn ends an overdue RUNNING turn or assigns a QUEUED one, in one transaction.
func (s *Service) scheduleChatTurn(ctx context.Context, id string) error {
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		c, err := s.Chats.ChatTurn(ctx, id)
		if err != nil {
			return err
		}
		lim, err := s.Discussion.DiscussionLimits(ctx)
		if err != nil {
			return err
		}
		now := s.now()
		switch {
		case c.Overdue(now, lim.ChatAnswerTimeout):
			return s.failChatTurn(ctx, &c, "no answer within "+lim.ChatAnswerTimeout.String()+"; send it again", true, now)
		case c.State != domain.ChatQueued:
			return nil
		}
		t, err := s.Repo.Task(ctx, c.TaskID)
		if err != nil {
			return err
		}
		if c.Expired(now, lim.ChatQueueTimeout) { // KIN-419: an abandoned turn does not hold the task's chat for good
			wait, _, err := s.chatWait(ctx, t.ProjectID)
			if err != nil {
				return err
			}
			return s.failChatTurn(ctx, &c, "no runner took the question within "+lim.ChatQueueTimeout.String()+" ("+
				chatWaitWords(wait)+"); send it again", false, now)
		}
		sess, err := s.chatSession(ctx, t)
		if err != nil {
			return err
		}
		cand, choice, _, ok, err := s.routeChat(ctx, t, sess)
		if err != nil || !ok {
			return err
		}
		resume := ""
		if sess.Session != "" && sess.RunnerID == cand.ID && sess.Agent == choice.Agent {
			resume = sess.Session
		}
		in, err := s.chatInput(ctx, t, c, sess, resume != "")
		if err != nil {
			return err
		}
		if err := c.Start(cand.ID, choice.Agent, now); err != nil {
			return err
		}
		if err := s.Chats.SaveChatTurn(ctx, &c); err != nil {
			return err
		}
		return s.Dispatcher.Assign(ctx, cand.ID, Assignment{StepID: c.StepID(), StepKey: chatStepKey, Fence: c.Fence,
			ExecutionID: c.StepID(), TaskID: t.ID, ProjectID: t.ProjectID, Repository: in.Start, Agent: choice.Agent,
			Model: choice.Model, Role: RoleChat, Prompt: domain.ChatPrompt(in), Resume: resume,
			Timeout: lim.ChatAnswerTimeout, MaxTokens: int64(lim.ChatAnswerTokens)})
	})
}

// chatWaitWords says a wait code in words for a turn's reason (routing's detail names runners: it stays out).
func chatWaitWords(w domain.ChatWait) string {
	switch w {
	case domain.ChatWaitNoRunner:
		return "no online runner of the project answers chat turns"
	case domain.ChatWaitNoAgent:
		return "no AI CLI is enabled for answering"
	case domain.ChatWaitCLILimit:
		return "every runner's CLI was at its usage limit"
	case domain.ChatWaitBusy:
		return "every runner that could answer was busy"
	}
	return "a runner could take it, but none did in time"
}

// chatSession is the native CLI session of the task's latest attempt that reported one: the runner and CLI that ran
// it, and the step's repository. Only the task's own executions are read, so a session never comes from another task.
// A session the work is in, or may go on in, is not lent (KIN-422, domain.SessionFree): a question must leave no trace
// there. It is then answered in a fresh session from the context package.
type chatSession struct {
	Session    string
	RunnerID   string
	Agent      string
	Repository string
}

func (s *Service) chatSession(ctx context.Context, t domain.Task) (chatSession, error) {
	e, err := s.Repo.LatestExecution(ctx, t.ID)
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return chatSession{}, nil
	case err != nil:
		return chatSession{}, err
	case e.TaskID != t.ID:
		return chatSession{}, nil
	}
	var out chatSession
	var at time.Time
	for _, st := range e.Steps {
		if !st.SessionFree() {
			continue
		}
		for _, a := range st.Attempts {
			if a.State != domain.AttemptRunning && a.Report.Session != "" && a.Agent != "" && a.RunnerID != "" && !a.StartedAt.Before(at) {
				at = a.StartedAt
				out = chatSession{Session: a.Report.Session, RunnerID: a.RunnerID, Agent: a.Agent, Repository: st.Repository}
			}
		}
	}
	return out, nil
}

// routeChat picks the runner and CLI of a turn: the session's runner and CLI while the chain permits that CLI, it is
// not cooling down and the runner may take one more; otherwise routing over the runners that run chat turns.
func (s *Service) routeChat(ctx context.Context, t domain.Task, sess chatSession) (Candidate, domain.AgentChoice, domain.Reason, bool, error) {
	none := func(r domain.Reason) (Candidate, domain.AgentChoice, domain.Reason, bool, error) {
		return Candidate{}, domain.AgentChoice{}, r, false, nil
	}
	if s.Runners == nil || s.Agents == nil {
		return none(domain.Reason{Code: domain.WaitAgent})
	}
	route, err := s.Agents.Route(ctx, t.ProjectID, RoleTaskChat, "")
	if err != nil {
		return Candidate{}, domain.AgentChoice{}, domain.Reason{}, false, fmt.Errorf("routing the task chat: %w", err)
	}
	if len(route.Chain) == 0 {
		return none(domain.Reason{Code: domain.WaitAgent, Detail: route.Blocked})
	}
	all, err := s.Runners.Candidates(ctx, t.ProjectID)
	if err != nil {
		return Candidate{}, domain.AgentChoice{}, domain.Reason{}, false, fmt.Errorf("runners of project %s: %w", t.ProjectID, err)
	}
	cands := chatCandidates(all)
	if len(cands) == 0 {
		return none(domain.Reason{Code: domain.WaitRunner, Detail: DetailNoChatRunner})
	}
	held, err := s.chatHeld(ctx)
	if err != nil {
		return Candidate{}, domain.AgentChoice{}, domain.Reason{}, false, err
	}
	if sess.Session != "" {
		i := slices.IndexFunc(route.Chain, func(c domain.AgentChoice) bool { return c.Agent == sess.Agent })
		cooling := false
		if route.Cooling != nil {
			_, cooling = route.Cooling(sess.RunnerID, sess.Agent)
		}
		if i >= 0 && !cooling {
			for _, c := range cands {
				if c.ID == sess.RunnerID && c.EligibleForCLI(sess.Agent, nil) && !c.Full(held[c.ID]) {
					return c, route.Chain[i], domain.Reason{}, true, nil
				}
			}
		}
	}
	c, choice, why, ok := domain.PickRoute(cands, nil, held, route.prefer(t.Agent).Chain, route.Cooling, route.NearLimit)
	return c, choice, why, ok, nil
}

// chatInput gathers the turn's context package. Every untrusted text goes through the attempt log's redaction
// (redact.Lines, redact.Text) before it reaches the prompt: no secret a runner, a CLI or a person wrote is repeated.
func (s *Service) chatInput(ctx context.Context, t domain.Task, c domain.ChatTurn, sess chatSession, resumed bool) (domain.ChatInput, error) {
	q, err := s.Chats.ChatMessage(ctx, c.MessageID)
	if err != nil {
		return domain.ChatInput{}, err
	}
	in := domain.ChatInput{Task: t, Question: redact.Lines(q.Text), Resumed: resumed}
	in.Task.Title = redact.Text(t.Title)
	repos, err := s.repositories(ctx, t.ProjectID)
	if err != nil {
		return in, err
	}
	in.Repositories = repos
	if len(repos) > 0 {
		in.Start = domain.StartRepository(repos, t.Repository)
		if resumed && slices.ContainsFunc(repos, func(r domain.RepositoryInfo) bool { return r.Name == sess.Repository }) {
			in.Start = sess.Repository // the resumed attempt's repository
		}
	}
	if t.PlanRevision > 0 {
		rev, err := s.Repo.Revision(ctx, t.ID, t.PlanRevision)
		if err != nil {
			return in, err
		}
		in.Revision, in.Risk, in.Plan = rev.Number(), rev.Risk(), redactPlan(rev.Plan().Cleaned())
	}
	if err := s.chatSteps(ctx, t, &in); err != nil {
		return in, err
	}
	if s.ChangeSets != nil {
		arts, err := s.ChangeSets.TaskArtifacts(ctx, t.ID)
		if err != nil {
			return in, err
		}
		for _, a := range arts {
			if u := redact.Text(a.PRURL); u != "" && !slices.Contains(in.PullRequests, u) {
				in.PullRequests = append(in.PullRequests, u)
			}
		}
	}
	if s.AgentNotes != nil {
		notes, err := s.AgentNotes.AgentNotes(ctx, t.ID, chatNotes)
		if err != nil {
			return in, err
		}
		for _, n := range notes {
			n.Text = redact.Lines(n.Text)
			in.Notes = append(in.Notes, n)
		}
	}
	hist, err := s.Chats.ChatMessages(ctx, t.ID, "", domain.MaxChatHistory+2)
	if err != nil {
		return in, err
	}
	for _, h := range hist {
		if h.ID == q.ID || h.ReplyTo == q.ID {
			continue
		}
		h.Text = redact.Lines(h.Text)
		in.History = append(in.History, h)
	}
	return in, nil
}

// redactPlan masks secrets in every text of the plan that its canonical JSON carries (a plan is the planner's untrusted
// answer, validated but never trusted): the slices are cloned first, so the stored revision is left alone.
func redactPlan(p domain.Plan) domain.Plan {
	texts := func(xs []string) []string {
		if xs == nil {
			return nil
		}
		out := make([]string, len(xs))
		for i, x := range xs {
			out[i] = redact.Text(x)
		}
		return out
	}
	p.Summary = redact.Lines(p.Summary)
	p.Contracts, p.Docs, p.Migrations, p.Tests = texts(p.Contracts), texts(p.Docs), texts(p.Migrations), texts(p.Tests)
	p.Repositories = slices.Clone(p.Repositories)
	for i := range p.Repositories {
		p.Repositories[i].Repository, p.Repositories[i].Why = redact.Text(p.Repositories[i].Repository), redact.Lines(p.Repositories[i].Why)
	}
	p.DroppedCapabilities = slices.Clone(p.DroppedCapabilities)
	for i := range p.DroppedCapabilities {
		d := &p.DroppedCapabilities[i]
		d.Capability, d.Step = redact.Text(d.Capability), redact.Text(d.Step)
	}
	p.Steps = slices.Clone(p.Steps)
	for i := range p.Steps {
		st := &p.Steps[i]
		st.Key, st.Title, st.Repository, st.Role = redact.Text(st.Key), redact.Text(st.Title), redact.Text(st.Repository), redact.Text(st.Role)
		st.Capabilities, st.DependsOn, st.Reads, st.Scope = texts(st.Capabilities), texts(st.DependsOn), texts(st.Reads), texts(st.Scope)
	}
	return p
}

// chatSteps adds the latest execution's steps with their latest attempts' results, and the output tail of the most
// recent attempt.
func (s *Service) chatSteps(ctx context.Context, t domain.Task, in *domain.ChatInput) error {
	e, err := s.Repo.LatestExecution(ctx, t.ID)
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return nil
	case err != nil:
		return err
	}
	var logStep, logID string
	var logFence int64
	var logAt time.Time
	for _, st := range e.Steps {
		r := domain.ChatStepResult{Key: st.Key, Title: redact.Text(st.Title), Repository: st.Repository, State: st.State,
			Reason: redact.Lines(st.Reason), Agent: st.Agent, Attempts: len(st.Attempts)}
		if n := len(st.Attempts); n > 0 {
			a := st.Attempts[n-1]
			r.Result, r.HeadSHA, r.FilesTotal = redact.Lines(a.Report.Result), a.HeadSHA, a.FilesTotal
			for _, f := range a.Files[:min(len(a.Files), maxChatFileList)] {
				r.Files = append(r.Files, redact.Text(plaintext.ShownPath(f)))
			}
			if r.Reason == "" && a.Error != "" {
				r.Reason = redact.Lines(a.Error)
			}
			if !a.StartedAt.Before(logAt) {
				logAt, logStep, logID, logFence = a.StartedAt, st.Key, st.ID, a.Fence
			}
		}
		in.Steps = append(in.Steps, r)
	}
	if logID == "" || s.Log == nil {
		return nil
	}
	tail, err := s.chatLogTail(ctx, logID, logFence)
	if err != nil {
		return err
	}
	in.LogStep, in.Log = logStep, tail
	return nil
}

// chatLogTail is the end of the attempt's output and failure: its newest chatLogEvents events, each redacted on its
// own before it is joined (a secret is never cut in two first), the result cut at a line boundary.
func (s *Service) chatLogTail(ctx context.Context, stepID string, fence int64) (string, error) {
	evs, err := s.Log.AttemptTail(ctx, stepID, fence, chatLogEvents)
	if err != nil {
		return "", fmt.Errorf("the attempt log of %s: %w", stepID, err)
	}
	var b strings.Builder
	for _, ev := range evs {
		switch {
		case ev.Omitted:
		case ev.Data != "":
			b.WriteString(redact.Lines(ev.Data))
		case ev.Kind == eventFailed && ev.Reason != "":
			b.WriteString("\n[failed] " + redact.Text(ev.Reason) + "\n")
		}
	}
	return domain.TailLines(b.String(), chatLogKeep), nil
}

// failChatTurn ends a turn without an answer and audits why; stop also asks its runner to stop the CLI.
func (s *Service) failChatTurn(ctx context.Context, c *domain.ChatTurn, why string, stop bool, now time.Time) error {
	running, runner, fence := c.State == domain.ChatRunning, c.RunnerID, c.Fence
	if err := c.Fail(why, now); err != nil {
		return err
	}
	if err := s.Chats.SaveChatTurn(ctx, c); err != nil {
		return err
	}
	if err := s.chatAudit(ctx, *c, KindTaskChatFailed, map[string]string{"turn": c.ID, "message": c.MessageID,
		"agent": c.Agent, "reason": c.Reason}); err != nil {
		return err
	}
	if stop && running && s.Dispatcher != nil {
		return s.Dispatcher.Cancel(ctx, runner, c.StepID(), fence, CancelReasonCancelled)
	}
	return nil
}

func (s *Service) chatAudit(ctx context.Context, c domain.ChatTurn, kind string, details map[string]string) error {
	t, err := s.Repo.Task(ctx, c.TaskID)
	if err != nil {
		return err
	}
	return s.record(ctx, auditapp.Entry{Actor: auditapp.System(), Kind: kind, ProjectID: t.ProjectID, Subject: "task:" + t.ID,
		Details: details})
}

// updateChatAttempt loads the turn of a chat step and applies fn when the runner's attempt under fence is the turn's
// current one; otherwise the attempt is stale (domain.ErrStaleFence: the runner is told to stop it) and nothing changes.
func (s *Service) updateChatAttempt(ctx context.Context, stepID, runnerID string, fence int64,
	fn func(ctx context.Context, c *domain.ChatTurn, now time.Time) error) error {
	id, ok := domain.ChatTurnID(stepID)
	if !ok || s.Chats == nil {
		return domain.ErrNotFound
	}
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		c, err := s.Chats.ChatTurn(ctx, id)
		if err != nil {
			return err
		}
		if !c.Holds(runnerID, fence) {
			return fmt.Errorf("chat turn %s is %s on %q with token %d: %w", c.ID, c.State, c.RunnerID, c.Fence, domain.ErrStaleFence)
		}
		return fn(ctx, &c, s.now())
	})
}

// CheckChatAttempt verifies that the runner's attempt is the turn's current one (any event of it).
func (s *Service) CheckChatAttempt(ctx context.Context, stepID, runnerID string, fence int64) error {
	return s.updateChatAttempt(ctx, stepID, runnerID, fence, func(context.Context, *domain.ChatTurn, time.Time) error { return nil })
}

// CompleteChatAttempt stores the CLI's answer (r.Result, masked and bounded by the runners context, which hands the
// report over with the attempt's end in the event's transaction) as the turn's assistant message with its usage and
// CLI time, and the turn is ANSWERED — only while it is RUNNING under this assignment. Nothing else changes: no step,
// no plan revision.
func (s *Service) CompleteChatAttempt(ctx context.Context, stepID, runnerID string, fence int64, r domain.AgentReport) error {
	return s.updateChatAttempt(ctx, stepID, runnerID, fence, func(ctx context.Context, c *domain.ChatTurn, now time.Time) error {
		text := strings.TrimSpace(r.Result)
		if text == "" {
			return s.failChatTurn(ctx, c, "the AI gave no answer; send it again", false, now)
		}
		var work time.Duration
		if c.StartedAt != nil {
			work = now.Sub(*c.StartedAt)
		}
		ans := domain.NewChatAnswer(s.NewID(), *c, c.Agent, r.Model, text, r.Usage, work, now)
		ans.FreshSession = r.ResumeMissed
		if err := s.Chats.CreateChatMessage(ctx, ans); err != nil {
			return err
		}
		if err := c.Answer(now); err != nil {
			return err
		}
		if err := s.Chats.SaveChatTurn(ctx, c); err != nil {
			return err
		}
		d := map[string]string{"turn": c.ID, "message": c.MessageID, "answer": ans.ID, "agent": c.Agent,
			"workMs": strconv.FormatInt(work.Milliseconds(), 10)}
		if u := r.Usage; u != (domain.AgentUsage{}) {
			d["inputTokens"], d["outputTokens"] = strconv.FormatInt(u.InputTokens, 10), strconv.FormatInt(u.OutputTokens, 10)
			d["costUsd"] = strconv.FormatFloat(u.CostUSD, 'f', 4, 64)
		}
		return s.chatAudit(ctx, *c, KindTaskChatAnswered, d)
	})
}

// Failure codes of a chat turn's execution.failed (protocol.Failure codes).
const (
	ChatFailureTimeout  = "timeout"
	ChatFailureBudget   = "budget"
	ChatFailureCLILimit = "cli_limit"
	ChatFailureNetwork  = "network"
)

// ChatFailure is how the runner said a chat turn's CLI ended without an answer.
type ChatFailure struct {
	Code     string
	Cause    string // cli_limit: rate_limit | auth | billing
	Reason   string // the runner's words (masked)
	ResetsAt time.Time
}

// FailChatAttempt ends an attempt the runner could not answer. A CLI at its usage limit cools down in routing, as for
// a step, and the turn goes back to the queue (the next dispatch takes another runner or CLI, or waits); so does a
// turn whose runner could not verify its network sandbox (nothing ran). Any other failure FAILS the turn with why (it
// may be sent again).
func (s *Service) FailChatAttempt(ctx context.Context, stepID, runnerID string, fence int64, f ChatFailure) error {
	return s.updateChatAttempt(ctx, stepID, runnerID, fence, func(ctx context.Context, c *domain.ChatTurn, now time.Time) error {
		lim, err := s.Discussion.DiscussionLimits(ctx)
		if err != nil {
			return err
		}
		why := strings.TrimSpace(f.Reason)
		switch f.Code {
		case ChatFailureCLILimit, ChatFailureNetwork:
			if f.Code == ChatFailureCLILimit && s.CLILimits != nil {
				if _, err := s.CLILimits.CLILimitHit(ctx, runnerID, c.Agent, f.Cause, f.ResetsAt, f.Reason); err != nil {
					return err
				}
			}
			if err := c.Requeue(now); err != nil {
				return err
			}
			return s.Chats.SaveChatTurn(ctx, c)
		case ChatFailureTimeout:
			why = "no answer within " + lim.ChatAnswerTimeout.String() + "; send it again"
		case ChatFailureBudget:
			why = "the answer passed its budget of " + strconv.Itoa(lim.ChatAnswerTokens) + " tokens; send a narrower question"
		}
		if why == "" {
			why = "the CLI failed; send it again"
		}
		return s.failChatTurn(ctx, c, why, false, now)
	})
}

// ChatChangedFiles stops a chat turn whose CLI changed files (it must only read): the turn FAILS and its process is
// stopped; nothing it wrote is kept (the runner removes a chat turn's worktree).
func (s *Service) ChatChangedFiles(ctx context.Context, stepID, runnerID string, fence int64, files []string) error {
	return s.updateChatAttempt(ctx, stepID, runnerID, fence, func(ctx context.Context, c *domain.ChatTurn, now time.Time) error {
		return s.failChatTurn(ctx, c, fmt.Sprintf("the CLI changed %d file(s) while answering; it may only read", len(files)), true, now)
	})
}

// reconcileChats applies a runner's reconciliation to its chat attempts: a running process of a turn that is not
// RUNNING there under its token any more is stopped; a turn RUNNING there that the runner neither runs nor kept a
// result of FAILS at once (it restarted and lost it), unless it was assigned so recently that its execution.assign may
// still be on the way (domain.ChatLostAfter).
func (s *Service) reconcileChats(ctx context.Context, runnerID string, reports []AttemptReport) error {
	if s.Chats == nil {
		return nil
	}
	turns, err := s.Chats.ActiveChatTurns(ctx, MaxChatTurnsPerPass)
	if err != nil {
		return err
	}
	type ak struct {
		step  string
		fence int64
	}
	known := map[ak]bool{}
	for _, r := range reports {
		known[ak{r.StepID, r.Fence}] = r.Running || r.Result
	}
	var errs []error
	for _, t := range turns {
		if t.State != domain.ChatRunning || t.RunnerID != runnerID || known[ak{t.StepID(), t.Fence}] {
			continue
		}
		err := s.Tx.InTx(ctx, func(ctx context.Context) error {
			c, err := s.Chats.ChatTurn(ctx, t.ID)
			if err != nil {
				return err
			}
			now := s.now()
			if c.State != domain.ChatRunning || c.RunnerID != runnerID || c.Fence != t.Fence || c.StartedAt == nil ||
				now.Sub(*c.StartedAt) < domain.ChatLostAfter {
				return nil
			}
			return s.failChatTurn(ctx, &c, "the runner lost the answer (it restarted); send it again", false, now)
		})
		if err != nil && !errors.Is(err, domain.ErrConflict) {
			errs = append(errs, err)
		}
	}
	if s.Dispatcher == nil {
		return errors.Join(errs...)
	}
	err = s.Tx.InTx(ctx, func(ctx context.Context) error {
		for _, r := range reports {
			if !r.Running {
				continue
			}
			id, _ := domain.ChatTurnID(r.StepID)
			c, err := s.Chats.ChatTurn(ctx, id)
			if err != nil && !errors.Is(err, domain.ErrNotFound) {
				return err
			}
			if err == nil && c.Holds(runnerID, r.Fence) {
				continue
			}
			if err := s.Dispatcher.Cancel(ctx, runnerID, r.StepID, r.Fence, CancelReasonStale); err != nil {
				return err
			}
		}
		return nil
	})
	return errors.Join(append(errs, err)...)
}

// finishedChatStep tells when a chat step's turn ended (done false while it is active; the zero time for a turn that
// no longer exists).
func (s *Service) finishedChatStep(ctx context.Context, stepID string) (time.Time, bool, error) {
	id, _ := domain.ChatTurnID(stepID)
	if s.Chats == nil {
		return time.Time{}, true, nil
	}
	c, err := s.Chats.ChatTurn(ctx, id)
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return time.Time{}, true, nil
	case err != nil:
		return time.Time{}, false, err
	case c.State.Active():
		return time.Time{}, false, nil
	case c.EndedAt != nil:
		return *c.EndedAt, true, nil
	}
	return c.UpdatedAt, true, nil
}
