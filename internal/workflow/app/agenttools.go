package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"strings"
	"sync"

	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// The tracker tools of a task's agent and chat (KIN-655, KB KIN-A-14). An implementer's attempt and a chat turn of a
// task get a token of their own for the panel's MCP server. What it opens is decided by the caller (reads of the task's
// project); here it only says who holds it: the token works while that very attempt or turn runs on that runner under
// that fence, and is kept as a hash in memory. A restart of the process forgets every token: a CLI that is running then
// goes on without the tools (its token cannot be replaced: the runner holds it in the CLI's environment), and the next
// assignment gets a new one.

// AgentTokenPrefix starts such a token. It begins like a person's token so that it is masked wherever that one is.
const AgentTokenPrefix = "kmcp_task_" //nolint:gosec // G101: the prefix, not a credential

// Limits of the tools.
const (
	MaxAgentToolCalls = 60 // per attempt or turn
	maxAgentTokens    = 2048
)

// Errors of the tools.
var (
	ErrAgentRunOver   = errors.New("this run is over")
	ErrAgentToolLimit = errors.New("this run has made all the tool calls it may: go on with what you have")
)

// AgentRun is what a running attempt or chat turn stands for: the task, its project and whose rights it reads with
// (who set the task; who asked the question).
type AgentRun struct{ TaskID, ProjectID, UserID string }

// AgentRun returns what runnerID runs as step under fence; ErrAgentRunOver when it does not.
func (s *Service) AgentRun(ctx context.Context, step, runnerID string, fence int64) (AgentRun, error) {
	over := func(err error) (AgentRun, error) {
		if err == nil || errors.Is(err, domain.ErrNotFound) {
			err = ErrAgentRunOver
		}
		return AgentRun{}, err
	}
	var taskID, userID string
	if turnID, ok := strings.CutPrefix(step, domain.ChatStepPrefix); ok {
		if s.Chats == nil {
			return over(nil)
		}
		c, err := s.Chats.ChatTurn(ctx, turnID)
		if err != nil || c.State != domain.ChatRunning || c.RunnerID != runnerID || c.Fence != fence {
			return over(err)
		}
		taskID, userID = c.TaskID, c.CreatedBy
	} else {
		e, err := s.Repo.ExecutionByStep(ctx, step)
		if err != nil || e.State != domain.ExecutionRunning {
			return over(err)
		}
		if st := e.Step(step); st == nil || !st.Holds(runnerID, fence) {
			return over(nil)
		}
		taskID = e.TaskID
	}
	t, err := s.Repo.Task(ctx, taskID)
	if err != nil || t.State == domain.TaskCancelled && !strings.HasPrefix(step, domain.ChatStepPrefix) {
		return over(err)
	}
	if userID == "" {
		userID = t.CreatedBy
	}
	if userID == "" {
		return over(nil)
	}
	return AgentRun{TaskID: t.ID, ProjectID: t.ProjectID, UserID: userID}, nil
}

// NoteToolsUnreachable tells the task's conversation that an attempt works without the tracker tools.
func (s *Service) NoteToolsUnreachable(ctx context.Context, taskID string) error {
	if s.Discussion == nil {
		return nil
	}
	t, err := s.Repo.Task(ctx, taskID)
	if err != nil {
		return err
	}
	m := domain.NewTaskNotice(s.NewID(), t.ID, t.PlanRevision, domain.NoticeTrackerToolsOff, nil, s.now())
	m.Text = "The agent works without the tracker tools: the strict network profile of this run does not reach the panel."
	return s.Discussion.CreateMessage(ctx, &m)
}

// AgentRuns is what AgentTools asks about a token's run.
type AgentRuns interface {
	AgentRun(ctx context.Context, step, runnerID string, fence int64) (AgentRun, error)
}

type agentKey struct {
	step, runner string
	fence        int64
}

// AgentTools are the tokens of the running attempts and turns. The zero value with Runs set is ready.
type AgentTools struct {
	Runs AgentRuns

	mu     sync.Mutex
	tokens map[[sha256.Size]byte]agentKey
	order  [][sha256.Size]byte // oldest first
	calls  map[agentKey]int
	noted  map[agentKey]bool
}

// Mint makes a token for the attempt or turn; ErrAgentRunOver when that runner does not run it.
func (a *AgentTools) Mint(ctx context.Context, step, runnerID string, fence int64) (string, AgentRun, error) {
	run, err := a.Runs.AgentRun(ctx, step, runnerID, fence)
	if err != nil {
		return "", AgentRun{}, err
	}
	// A command sent again after a reconnect gets a new token; the earlier one, and the count of calls, stay.
	token := AgentTokenPrefix + rand.Text() + rand.Text()
	hash := sha256.Sum256([]byte(token))
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.tokens == nil {
		a.tokens, a.calls = map[[sha256.Size]byte]agentKey{}, map[agentKey]int{}
	}
	a.tokens[hash] = agentKey{step, runnerID, fence}
	a.order = append(a.order, hash)
	if len(a.order) > maxAgentTokens { // the oldest is long over
		old := a.tokens[a.order[0]]
		delete(a.tokens, a.order[0])
		delete(a.calls, old)
		delete(a.noted, old)
		a.order = a.order[1:]
	}
	return token, run, nil
}

func (a *AgentTools) key(token string) (agentKey, bool) {
	hash := sha256.Sum256([]byte(token))
	a.mu.Lock()
	defer a.mu.Unlock()
	k, ok := a.tokens[hash]
	return k, ok
}

// Resolve authenticates a request made with a token: ErrAgentRunOver for one that is not good now.
func (a *AgentTools) Resolve(ctx context.Context, token string) (AgentRun, error) {
	k, ok := a.key(token)
	if !ok {
		return AgentRun{}, ErrAgentRunOver
	}
	return a.Runs.AgentRun(ctx, k.step, k.runner, k.fence)
}

// Admit counts one call of the token's attempt; ErrAgentToolLimit past MaxAgentToolCalls.
func (a *AgentTools) Admit(token string) error {
	k, ok := a.key(token)
	if !ok {
		return ErrAgentRunOver
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.calls[k] >= MaxAgentToolCalls {
		return ErrAgentToolLimit
	}
	a.calls[k]++
	return nil
}

// FirstNote reports the first time the attempt is noted: a command sent again is noted once.
func (a *AgentTools) FirstNote(step, runnerID string, fence int64) bool {
	k := agentKey{step, runnerID, fence}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.noted[k] {
		return false
	}
	if a.noted == nil || len(a.noted) >= maxAgentTokens {
		a.noted = map[agentKey]bool{}
	}
	a.noted[k] = true
	return true
}
