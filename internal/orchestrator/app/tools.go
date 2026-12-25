package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
)

// A run's tools (KIN-654). The CLI of a run calls the panel's MCP server with a token made for that run alone: the
// token works only while that very run is running on that runner (never after it ended, was stopped or retried, or the
// process restarted), is kept as a hash in memory, and reaches the run's scope with the author's rights of the moment.
// A write is not a second way to act: it becomes the action of the allowlist and goes through the same policy, card,
// limit, audit and executor as an action of the run's answer.

// RunTokenPrefix starts a run's token. It begins like a person's token so that it is masked wherever that one is.
const RunTokenPrefix = "kmcp_run_" //nolint:gosec // G101: the prefix, not a credential

// Limits of a run's tools.
const (
	MaxToolCalls = 40
	// maxRunTokens: a command sent again after a reconnect gets a new token; the earlier one keeps working.
	maxRunTokens = 4
)

// NotCovered is what a tool answers about a project this run does not cover.
const NotCovered = "not_covered: this answer does not cover that project; say so and give nothing about it"

// Errors of the tools. ErrToolRefused is worded for the model.
var (
	ErrToolLimit   = errors.New("this run has made all the tool calls it may: answer with what you have")
	ErrToolRefused = errors.New("refused")
)

// counters are what a message's actions have used of the limits.
type counters struct {
	destructive, creates int
	used                 map[int]bool // the create titles of the owner's words that were taken
}

func (c *counters) clone() *counters {
	out := *c
	out.used = maps.Clone(c.used)
	return &out
}

// runToken is what one token is good for: a run as one runner holds it, under one fence.
type runToken struct {
	hash     [sha256.Size]byte
	runnerID string
	fence    int64
}

// turn is what one run did and may still do with its actions.
type turn struct {
	tokens []runToken // guarded by Runs.mu

	writing sync.Mutex // held while a tool writes, so two identical calls act once; never taken inside a transaction

	mu     sync.Mutex // a short lock: no I/O under it
	calls  int
	writes int
	read   bool // other people's text was read with a tool
	spent  counters
	gate   *domain.Gate // made at the first use: the tracker is read after the run starts
	seeds  []domain.ActionType
	done   map[string]string // action fingerprint -> the record's id
	keys   map[string]bool   // tracker keys this message's create_issue added
}

// newTurn starts from what earlier tries at these messages already did, so that a retry (or a restart) does none of it
// twice and does not get the limits anew.
func (r *Runs) newTurn(ctx context.Context, chat string, group []domain.Message, words string) (*turn, error) {
	t := &turn{spent: counters{used: map[int]bool{}}, done: map[string]string{}, keys: map[string]bool{}}
	recs, err := r.Svc.Repo.Actions(ctx, chat, 0, DefaultPage)
	if err != nil {
		return nil, fmt.Errorf("reading the actions of the messages: %w", err)
	}
	derived := createTitles(words)
	for _, rec := range recs {
		if rec.Status == domain.StatusRejected || !slices.ContainsFunc(group, func(m domain.Message) bool { return m.ID == rec.MessageID }) {
			continue
		}
		for _, payload := range []string{rec.Payload, rec.ModelPayload} {
			a, err := domain.ParseAction([]byte(payload))
			if err != nil {
				continue
			}
			t.done[fingerprint(rec.ProjectID, a)] = rec.ID
		}
		a, err := domain.ParseAction([]byte(rec.Payload))
		if err != nil || rec.Status == domain.StatusPending || rec.Status == domain.StatusDismissed {
			continue // a card used none of the limits
		}
		t.seeds = append(t.seeds, a.Type)
		switch a.Type {
		case domain.ActionCreateTask:
			t.spent.creates++
			if i := derivedTitle(derived, t.spent.used, a.Title); i >= 0 {
				t.spent.used[i] = true
			}
		case domain.ActionCreateIssue:
			if rec.Result != "" {
				t.keys[rec.Result] = true
			}
		case domain.ActionCancelTask, domain.ActionInterruptTask, domain.ActionRevisePlan:
			t.spent.destructive++
		}
	}
	return t, nil
}

func fingerprint(projectID string, a domain.Action) string {
	return projectID + "\n" + a.Fingerprint()
}

// gateOf is the turn's gate; the caller holds t.mu.
func (t *turn) gateOf(words string, board domain.TrackerBoard, main bool) *domain.Gate {
	if t.gate == nil {
		t.gate = domain.NewGate(words, board)
		if main {
			t.gate.Strict()
		}
		for _, typ := range t.seeds {
			t.gate.Spend(typ)
		}
	}
	return t.gate
}

// fork is the turn's gate and counters as a copy: the answer's transaction may still fail.
func (t *turn) fork(words string, board domain.TrackerBoard, main bool) (*domain.Gate, *counters) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.gateOf(words, board, main).Clone(), t.spent.clone()
}

func (t *turn) hasRead() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.read
}

func (t *turn) wasCreated(key string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.keys[key]
}

// did reports that the routed action was already decided for these messages.
func (t *turn) did(a domain.Routed) bool {
	act, err := domain.ParseAction(a.Payload)
	if err != nil {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	_, ok := t.done[fingerprint(a.ProjectID, act)]
	return ok
}

// MintToolToken makes a token for the run that step, runner and fence name; false when that is not a running run.
func (r *Runs) MintToolToken(step, runnerID string, fence int64) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, st, err := r.current(step, runnerID, fence)
	if err != nil || st.turn == nil {
		return "", false
	}
	token := RunTokenPrefix + rand.Text() + rand.Text()
	st.turn.tokens = append(st.turn.tokens, runToken{sha256.Sum256([]byte(token)), runnerID, fence})
	if n := len(st.turn.tokens); n > maxRunTokens {
		st.turn.tokens = st.turn.tokens[n-maxRunTokens:]
	}
	return token, true
}

// toolRun is the run a token belongs to, as it is now.
type toolRun struct {
	chat, runID, messageID, words string
	author                        auth.Principal
	keys                          map[string][]string
	book                          domain.ProjectBook
	board                         domain.TrackerBoard
	named                         bool
	scope                         []domain.ProjectRef
	turn                          *turn
	uncovered                     []string // projects of the chat the run was not told of
}

// lookup finds the running run a token was made for; domain.ErrStaleRun for every other token.
func (r *Runs) lookup(token string) (toolRun, error) {
	if !strings.HasPrefix(token, RunTokenPrefix) {
		return toolRun{}, domain.ErrStaleRun
	}
	hash := sha256.Sum256([]byte(token))
	r.mu.Lock()
	defer r.mu.Unlock()
	for chat, st := range r.projects {
		run := st.run
		if run == nil || run.State != domain.RunRunning || st.turn == nil ||
			!slices.Contains(st.turn.tokens, runToken{hash, run.RunnerID, run.Fence}) {
			continue
		}
		if r.Svc.Now().After(st.deadline) {
			break
		}
		scope, left := st.scope, []string(nil)
		if _, main := domain.MainOwner(chat); main { // only what the run was told of (KIN-653)
			out := func(p domain.ProjectRef) bool { return !slices.Contains(run.Projects, p.ID) }
			scope = slices.DeleteFunc(slices.Clone(st.scope), out)
			for _, p := range st.scope {
				if out(p) {
					left = append(left, p.ID)
				}
			}
		}
		return toolRun{uncovered: left, chat: chat, runID: run.ID, messageID: st.messageID, words: st.ownerText, author: st.author, keys: st.keys,
			book: st.book.Clone(), board: st.board, named: hasTasks(st.input), scope: scope, turn: st.turn}, nil
	}
	return toolRun{}, domain.ErrStaleRun
}

// ToolSession is one request of a run's token: on whose behalf and in which projects.
type ToolSession struct {
	RunID      string
	Principal  auth.Principal
	ProjectIDs []string
	// NotCovered are projects of a main chat this run was not told of (KIN-653): refused as such, not as unknown.
	NotCovered []string
}

func (r *Runs) session(ctx context.Context, token string) (toolRun, ToolSession, error) {
	run, err := r.lookup(token)
	if err != nil {
		return toolRun{}, ToolSession{}, err
	}
	// The author as they are now, never as they were when they wrote.
	actor := run.author
	if r.Actors != nil {
		if actor, err = r.Actors.Principal(ctx, run.author.UserID); err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				err = domain.ErrStaleRun
			}
			return toolRun{}, ToolSession{}, err
		}
	}
	now, err := r.Svc.scope(ctx, run.chat, actor.UserID)
	if err != nil {
		return toolRun{}, ToolSession{}, fmt.Errorf("checking access: %w", err)
	}
	var reach []string
	for _, id := range ids(run.scope) {
		if within([]string{id}, now) {
			reach = append(reach, id)
		}
	}
	if len(reach) == 0 {
		return toolRun{}, ToolSession{}, domain.ErrStaleRun
	}
	run.author = actor
	return run, ToolSession{RunID: run.runID, Principal: actor, ProjectIDs: reach, NotCovered: run.uncovered}, nil
}

// ToolSession authenticates a request made with a run's token; domain.ErrStaleRun for a token that is not good now.
func (r *Runs) ToolSession(ctx context.Context, token string) (ToolSession, error) {
	_, s, err := r.session(ctx, token)
	return s, err
}

// AdmitToolCall counts one call of the run; ErrToolLimit past MaxToolCalls.
func (r *Runs) AdmitToolCall(token string) error {
	run, err := r.lookup(token)
	if err != nil {
		return err
	}
	run.turn.mu.Lock()
	defer run.turn.mu.Unlock()
	if run.turn.calls >= MaxToolCalls {
		return ErrToolLimit
	}
	run.turn.calls++
	return nil
}

// NoteToolRead records that the run was given text other people wrote: from here on even the mild actions need their
// task named by the owner.
func (r *Runs) NoteToolRead(token string) {
	if run, err := r.lookup(token); err == nil {
		run.turn.mu.Lock()
		defer run.turn.mu.Unlock()
		run.turn.read = true
	}
}

// ToolWrite decides and, when the policy lets it, runs what a write tool asks for in projectID, which the caller has
// admitted to the token's scope. It returns the decisions: one, or a card for each candidate the owner's words leave
// open. Errors wrapping ErrToolRefused are for the model. Never call it in a transaction.
func (r *Runs) ToolWrite(ctx context.Context, token, tool, projectID string, args json.RawMessage) ([]domain.ActionRecord, error) {
	payload, err := domain.ToolAction(tool, args)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrToolRefused, err)
	}
	run, s, err := r.session(ctx, token)
	if err != nil {
		return nil, err
	}
	turn := run.turn
	turn.writing.Lock()
	defer turn.writing.Unlock()
	if run, s, err = r.session(ctx, token); err != nil { // stopped while it waited
		return nil, err
	}
	if slices.Contains(s.NotCovered, projectID) {
		return nil, fmt.Errorf("%w: %s", ErrToolRefused, NotCovered)
	}
	if !slices.Contains(s.ProjectIDs, projectID) {
		return nil, fmt.Errorf("%w: not a project of this chat", ErrToolRefused)
	}
	_, main := domain.MainOwner(run.chat)
	words := run.words
	if main {
		words = run.book.Words
	}
	turn.mu.Lock()
	if turn.writes >= domain.MaxActionsPerRun {
		turn.mu.Unlock()
		return nil, ErrToolLimit
	}
	turn.writes++
	expanded := turn.gateOf(words, run.board, main).Expand(payload)
	turn.mu.Unlock()
	var actions []domain.Routed
	for _, a := range expanded {
		if !main {
			actions = append(actions, domain.Routed{ProjectID: projectID, Payload: withoutProject(a)})
			continue
		}
		routed, err := r.route(ctx, run.book, a)
		if err != nil {
			return nil, err
		}
		for _, a := range routed {
			if a.ProjectID == "" {
				a.ProjectID = projectID // the tool named it, and it is one of the run's
			}
			if slices.Contains(s.ProjectIDs, a.ProjectID) {
				actions = append(actions, a)
			}
		}
	}
	if len(actions) == 0 {
		return nil, fmt.Errorf("%w: %s", ErrToolRefused, NotCovered)
	}
	policy := r.policy(policyInput{words: run.words, own: words, keys: run.keys, main: main, gate: turn.gate, spent: &turn.spent,
		told: func() bool { return main || run.named || turn.read },
		allow: func() bool {
			r.mu.Lock()
			defer r.mu.Unlock()
			return r.state(run.chat).allowAuto(r.Svc.Now())
		},
		created: func(key string) bool { return turn.keys[key] }})
	locked := func(a *domain.Action) (Verdict, string) {
		turn.mu.Lock()
		defer turn.mu.Unlock()
		return policy(a)
	}
	var out []domain.ActionRecord
	for _, a := range actions[:min(len(actions), domain.MaxActionsPerRun)] {
		if _, err := r.lookup(token); err != nil { // stopped or answered meanwhile (KIN-665)
			return out, err
		}
		rec, err := r.submitOnce(ctx, token, run, s.Principal, a, locked)
		if err != nil {
			return out, err
		}
		out = append(out, rec)
	}
	return out, nil
}

// submitOnce submits the action unless these messages already had it decided, then answers that decision.
func (r *Runs) submitOnce(ctx context.Context, token string, run toolRun, actor auth.Principal, a domain.Routed, policy Policy) (domain.ActionRecord, error) {
	act, perr := domain.ParseAction(a.Payload)
	turn := run.turn
	var print string
	if perr == nil {
		print = fingerprint(a.ProjectID, act)
		turn.mu.Lock()
		id, ok := turn.done[print]
		turn.mu.Unlock()
		if ok {
			return r.Svc.Repo.Action(ctx, id)
		}
		if act.Type == domain.ActionStartTask && turn.wasCreated(act.Key) {
			ctx = context.WithValue(ctx, createdKey{}, true)
		}
	}
	// Checked again inside the transaction that stores the decision: a stop or the run's answer wrote either before it,
	// and nothing is done, or after it, and then sees what was decided here and does not repeat it.
	guarded, reserved := false, ""
	ctx = context.WithValue(ctx, guardKey{}, func(rec domain.ActionRecord) error {
		if guarded {
			return nil // what follows from a decision already stored
		}
		guarded = true
		if _, err := r.lookup(token); err != nil {
			return err
		}
		if perr == nil && rec.Status != domain.StatusRejected {
			turn.mu.Lock()
			defer turn.mu.Unlock()
			turn.done[print], reserved = rec.ID, rec.ID
		}
		return nil
	})
	rec, err := r.Svc.SubmitIn(ctx, actor, run.chat, a.ProjectID, run.messageID, a.Payload, policy)
	if errors.Is(err, domain.ErrStaleRun) {
		return rec, err
	}
	if err != nil && reserved != "" && rec.Status == "" { // not stored: free to be asked again
		turn.mu.Lock()
		delete(turn.done, print)
		turn.mu.Unlock()
	}
	if errors.Is(err, domain.ErrNotFound) {
		return rec, fmt.Errorf("%w: you may not use this project", ErrToolRefused)
	}
	if err != nil && rec.ID == "" {
		return rec, err
	}
	if err != nil {
		r.log().Warn("orchestrator action not decided", "project", run.chat, "type", rec.Type, "err", err)
	}
	turn.mu.Lock()
	defer turn.mu.Unlock()
	if perr == nil && rec.ID != "" && rec.Status != domain.StatusRejected {
		turn.done[print] = rec.ID
		if act.Type == domain.ActionCreateIssue && rec.Status == domain.StatusApplied && rec.Result != "" {
			turn.keys[rec.Result] = true
		}
	}
	return rec, nil
}

// withoutProject drops the project hint a create carries for the main chat's routing.
func withoutProject(raw []byte) []byte {
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return raw
	}
	delete(m, "project")
	b, err := json.Marshal(m)
	if err != nil {
		return raw
	}
	return b
}
