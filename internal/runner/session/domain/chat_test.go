package domain

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func chat(agent string, more func(a *Assignment)) func(a *Assignment) {
	return cli(agent, func(a *Assignment) {
		a.Role, a.Scope = RoleChat, nil
		if more != nil {
			more(a)
		}
	})
}

// KIN-418: a chat turn only reads. Whatever the question says, the Control Plane can ask for nothing that writes,
// runs tests, pushes or merges; such an assignment is refused, never downgraded silently.
func TestChatAssignmentOnlyReads(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		mutate func(a *Assignment)
		want   error
	}{
		{"claude chat", chat(AgentClaude, nil), nil},
		{"codex chat resuming a session", chat(AgentCodex, func(a *Assignment) { a.Resume = "0199a-b2" }), nil},
		{"chat in a read-only worktree of the base", chat(AgentClaude, func(a *Assignment) { a.Base = "dev" }), nil},
		{"chat with a token budget", chat(AgentClaude, func(a *Assignment) { a.TokenBudget = 200_000 }), nil},
		{"chat on the mock agent", func(a *Assignment) { a.Role = RoleChat }, ErrInvalidAssignment},
		{"chat asking for the bypass", chat(AgentClaude, func(a *Assignment) { a.BypassPermissions = true }), ErrInvalidAssignment},
		{"chat with a test command", chat(AgentClaude, func(a *Assignment) { a.TestCommand = "make test" }), ErrInvalidAssignment},
		{"chat continuing a branch", chat(AgentClaude, func(a *Assignment) { a.Base, a.BranchHead = "dev", "abc123" }), ErrInvalidAssignment},
		{"chat merging", chat(AgentClaude, func(a *Assignment) { a.Base, a.Merge = "dev", true }), ErrInvalidAssignment},
		{"chat with a scope", chat(AgentClaude, func(a *Assignment) { a.Scope = []string{"src/"} }), ErrInvalidAssignment},
		{"negative token budget", cli(AgentClaude, func(a *Assignment) { a.TokenBudget = -1 }), ErrInvalidAssignment},
		{"token budget over the maximum", cli(AgentClaude, func(a *Assignment) { a.TokenBudget = MaxTokenBudget + 1 }), ErrInvalidAssignment},
		{"mock agent with a token budget", func(a *Assignment) { a.TokenBudget = 10 }, ErrInvalidAssignment},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			a := valid()
			c.mutate(&a)
			err := CheckAssignment(a, Policy{})
			if c.want == nil && err != nil || c.want != nil && !errors.Is(err, c.want) {
				t.Fatalf("CheckAssignment = %v, want %v", err, c.want)
			}
		})
	}
}

func TestChatIsReadOnlyWithItsOwnDefaultTimeout(t *testing.T) {
	t.Parallel()
	a := valid()
	chat(AgentClaude, nil)(&a)
	if !a.ReadOnly() || !a.Chat() {
		t.Fatal("a chat turn must run read-only")
	}
	if got := a.AgentTimeout(); got != DefaultChatTimeout {
		t.Fatalf("default chat timeout = %v, want %v", got, DefaultChatTimeout)
	}
	a.Timeout = 90 * time.Second
	if got := a.AgentTimeout(); got != 90*time.Second {
		t.Fatalf("chat timeout = %v", got)
	}
}

func TestSpentTokensLeaveOutCacheReads(t *testing.T) {
	t.Parallel()
	u := Usage{InputTokens: 1000, OutputTokens: 200, CacheReadTokens: 600, CacheWriteTokens: 50}
	if got := SpentTokens(AgentClaude, u); got != 1250 { // Claude's input excludes the cache
		t.Fatalf("claude spent %d", got)
	}
	if got := SpentTokens(AgentCodex, u); got != 600 { // Codex's input includes its cached part
		t.Fatalf("codex spent %d", got)
	}
	if got := SpentTokens(AgentCodex, Usage{InputTokens: 10, CacheReadTokens: 50}); got != 0 {
		t.Fatalf("codex spent %d with more cached than input", got)
	}
}

func TestTokenBudget(t *testing.T) {
	t.Parallel()
	use := func(in, out int64) AgentEvent {
		return AgentEvent{Kind: EventUsage, Usage: &Usage{InputTokens: in, OutputTokens: out}}
	}
	t.Run("usage adds up until the limit is passed", func(t *testing.T) {
		t.Parallel()
		b := TokenBudget{Limit: 1000, Agent: AgentClaude}
		if b.Observe(use(400, 100)) || b.Observe(AgentEvent{Kind: EventText, Text: "x"}) || b.Observe(use(400, 100)) {
			t.Fatal("over the budget at exactly the limit")
		}
		if !b.Observe(use(1, 0)) {
			t.Fatal("not over the budget past the limit")
		}
		if r := b.Reason(); !strings.Contains(r, "1001") || !strings.Contains(r, "1000") {
			t.Fatalf("reason %q", r)
		}
	})
	t.Run("a result's total counts once", func(t *testing.T) {
		t.Parallel()
		b := TokenBudget{Limit: 1000, Agent: AgentCodex}
		total := AgentEvent{Kind: EventResult, Usage: &Usage{InputTokens: 900, CacheReadTokens: 300, OutputTokens: 50}}
		for range 2 {
			if b.Observe(total) {
				t.Fatal("a repeated cumulative total was added twice")
			}
		}
		if !b.Observe(AgentEvent{Kind: EventResult, Usage: &Usage{InputTokens: 1500, CacheReadTokens: 300, OutputTokens: 50}}) {
			t.Fatal("a later total over the limit was not seen")
		}
	})
	t.Run("no limit is never over", func(t *testing.T) {
		t.Parallel()
		var b TokenBudget
		if b.Observe(use(1<<40, 1<<40)) {
			t.Fatal("over without a limit")
		}
	})
}

func TestTranscriptKeepsUsageOfAStoppedRun(t *testing.T) {
	t.Parallel()
	var tr Transcript
	tr.Apply(AgentEvent{Kind: EventSession, Session: "s-1"})
	tr.Apply(AgentEvent{Kind: EventUsage, Usage: &Usage{InputTokens: 10, OutputTokens: 5}})
	tr.Apply(AgentEvent{Kind: EventUsage, Usage: &Usage{InputTokens: 3, OutputTokens: 1}})
	res := tr.Result(End{Exit: Exit{Signaled: true}, Cancelled: "budget"})
	if res.Usage.InputTokens != 13 || res.Usage.OutputTokens != 6 {
		t.Fatalf("usage of a stopped run %+v", res.Usage)
	}
}
