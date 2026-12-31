package main

import (
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
)

// KIN-79: an assignment for an AI CLI carries the CLI run; anything else runs the mock agent.
func TestAssignBodyCarriesTheCLIRun(t *testing.T) {
	t.Parallel()
	a := workflowapp.Assignment{StepID: "s1", StepKey: "api", Fence: 2, Agent: "claude", Model: "sonnet", Role: "implementer",
		Prompt: "# Task", BranchHead: "abc123", CommitMessage: "KIN-7: Build the form"}
	got := assignBody(a)
	if got.Adapter != protocol.AdapterClaude || got.Scenario != "" || got.Model != "sonnet" || got.Role != "implementer" ||
		got.Prompt != "# Task" || got.BranchHead != "abc123" || got.CommitMessage != "KIN-7: Build the form" { // KIN-438 // KIN-106: a CI fix round continues the published branch
		t.Fatalf("assign %+v", got)
	}
	for _, agent := range []string{"", "mock"} {
		a.Agent = agent
		if got := assignBody(a); got.Adapter != protocol.AdapterMock || got.Prompt != "" || got.Scenario != protocol.ScenarioSuccess ||
			got.BranchHead != "" {
			t.Fatalf("%q: assign %+v", agent, got)
		}
	}
}

func TestAgentSummaryIsOneBoundedLine(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		ev   protocol.AgentEvent
		want string
	}{
		{protocol.AgentEvent{Kind: "session", Session: "s1", Model: "sonnet", Version: "2.1.0"}, "session · s1 · sonnet · v2.1.0"},
		{protocol.AgentEvent{Kind: "tool_use", Tool: "Edit", Input: "{\"a\":\n1}"}, "tool_use · Edit · {\"a\": 1}"},
		{protocol.AgentEvent{Kind: "failure", Code: "cli_limit", Cause: "rate_limit", Message: "limit"}, "failure · cli_limit · rate_limit · limit"},
		{protocol.AgentEvent{Kind: "result", Text: "done", Usage: &protocol.AgentUsage{InputTokens: 5, OutputTokens: 2, Turns: 1, CostUSD: 0.5}},
			"result · done · 5 in / 2 out tokens, 1 turns, $0.5000"},
	} {
		if got := agentSummary(c.ev); got != c.want {
			t.Errorf("%q, want %q", got, c.want)
		}
	}
	long := agentSummary(protocol.AgentEvent{Kind: "text", Text: strings.Repeat("é", 1000)})
	if len(long) > maxAgentSummary+len("…") || !utf8.ValidString(long) {
		t.Fatalf("summary of %d bytes", len(long))
	}
}

// KIN-79: only a CLI's limit cools a runner's CLI down; the mock agent has none.
func TestCLICooldownsIgnoreTheMockAgent(t *testing.T) {
	t.Parallel()
	if h, err := (cliCooldowns{}).CLILimitHit(t.Context(), "r1", "mock", "auth", time.Now().Add(time.Hour), "x"); err != nil || h.Known {
		t.Fatal(h, err)
	}
	if err := (cliCooldowns{}).CLIWorked(t.Context(), "r1", "mock"); err != nil {
		t.Fatal(err)
	}
}

// KIN-479: the Owner's permission bypass reaches the runner only for an implementer's AI CLI; the mock agent and a
// read-only role (reviewer, chat) never carry it, whatever the assignment says.
func TestAssignBodyCarriesTheBypassOnlyForAnImplementersCLI(t *testing.T) {
	t.Parallel()
	a := workflowapp.Assignment{StepID: "s1", StepKey: "api", Fence: 1, Agent: "claude", Role: "implementer", Prompt: "# Task",
		BypassPermissions: true}
	if got := assignBody(a); !got.BypassPermissions {
		t.Fatalf("implementer %+v", got)
	}
	for _, c := range []struct{ agent, role string }{{"mock", "implementer"}, {"", "implementer"}, {"claude", "reviewer"},
		{"claude", protocol.RoleChat}, {"claude", "planner"}, {"publish", "publisher"}} {
		a.Agent, a.Role = c.agent, c.role
		if got := assignBody(a); got.BypassPermissions {
			t.Errorf("%s/%s carries the bypass", c.agent, c.role)
		}
	}
}

// The assignment names the step's tools and the project's on/off for installing a missing SDK, and nothing else about
// it: no URL, no command, no version. Unknown capabilities are dropped, a publish attempt and the mock agent carry
// none, and a runner that did not advertise the SDK install gets an assignment without the fields.
func TestAssignBodyCarriesTheStepCapabilitiesAndTheSDKPolicy(t *testing.T) {
	t.Parallel()
	a := workflowapp.Assignment{StepID: "s1", StepKey: "api", Fence: 1, Agent: "claude", Role: "implementer", Prompt: "# Task",
		Capabilities: []string{"go", "https://evil.example/install.sh", "node"}, SDKInstall: protocol.SDKInstallOn}
	got := assignBody(a)
	if !slices.Equal(got.Capabilities, []string{"go", "node"}) || got.SDKInstall != protocol.SDKInstallOn ||
		!slices.Equal(got.NeededSDKs(), []string{"go", "node"}) || !got.SDKInstallAllowed() {
		t.Fatalf("on: %+v", got)
	}
	for _, policy := range []string{protocol.SDKInstallOff, "", "yes", "ON"} { // anything but an exact "on" forbids
		a.SDKInstall = policy
		if got := assignBody(a); got.SDKInstall != protocol.SDKInstallOff || got.SDKInstallAllowed() {
			t.Errorf("policy %q: %q", policy, got.SDKInstall)
		}
	}
	a.SDKInstall = protocol.SDKInstallOn
	a.Capabilities = nil
	if got := assignBody(a); got.Capabilities != nil || got.SDKInstall != "" {
		t.Fatalf("a step without capabilities: %+v", got)
	}
	a.Capabilities, a.Agent = []string{"go"}, workflowapp.AgentMock
	if got := assignBody(a); got.Capabilities != nil || got.SDKInstall != "" {
		t.Fatalf("mock: %+v", got)
	}
	a.Agent = "claude"
	body := assignBody(a)
	for _, c := range []struct {
		advertised []string
		known      bool
		want       bool
	}{{[]string{protocol.CommandAssign, protocol.CapabilitySDKInstall}, true, true}, {[]string{protocol.CommandAssign}, true, false},
		{nil, true, false}, {[]string{protocol.CapabilitySDKInstall}, false, false}} {
		got := sdkFieldsFor(body, c.advertised, c.known)
		if (len(got.Capabilities) > 0) != c.want || (got.SDKInstall != "") != c.want {
			t.Errorf("advertised %v known %t: %+v", c.advertised, c.known, got)
		}
		if got.Prompt != body.Prompt || got.Adapter != body.Adapter {
			t.Errorf("the rest of the assignment changed: %+v", got)
		}
	}
	if len(body.Capabilities) != 1 {
		t.Fatal("sdkFieldsFor changed its argument")
	}
}
