package main

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	integrationsapp "github.com/tr1gl1de/kindevai/internal/integrations/app"
	integrations "github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	runnersdb "github.com/tr1gl1de/kindevai/internal/runners/adapters/sqlite"
	runnersapp "github.com/tr1gl1de/kindevai/internal/runners/app"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
)

// readSources answers ReadSource by repository and counts the calls.
type readSources struct {
	fakeSources
	read map[string]func() (integrationsapp.CheckoutSource, error)
}

func (s readSources) ReadSource(_ context.Context, project, repo string) (integrationsapp.CheckoutSource, error) {
	if f := s.read[project+" "+repo]; f != nil {
		return f()
	}
	return integrationsapp.CheckoutSource{}, integrations.ErrNotFound
}

// KIN-329: the credentials for other repositories are issued when the assignment is sent, each by the server's own answer;
// what the stored body claims beyond the names does not count, and a refusal never holds the assignment back.
func TestReadsAreFilledWhenAnAssignmentIsSent(t *testing.T) {
	t.Parallel()
	own, _ := integrations.NewSecret("ghs_own")
	tok, _ := integrations.NewSecret("ghs_read")
	fail := func(err error) func() (integrationsapp.CheckoutSource, error) {
		return func() (integrationsapp.CheckoutSource, error) { return integrationsapp.CheckoutSource{}, err }
	}
	src := readSources{fakeSources: fakeSources{"p1 acme/api": {Branch: "dev", Token: own, BotName: "acme-dev[bot]",
		BotEmail: "acme-dev[bot]@users.noreply.github.com"}}, read: map[string]func() (integrationsapp.CheckoutSource, error){
		"p1 acme/lib": func() (integrationsapp.CheckoutSource, error) {
			return integrationsapp.CheckoutSource{Branch: "next", Token: tok}, nil
		},
		"p1 acme/pub": func() (integrationsapp.CheckoutSource, error) {
			return integrationsapp.CheckoutSource{Branch: "dev"}, nil
		},
		"p1 acme/off":  fail(integrations.ErrReadAccessOff),
		"p1 acme/down": fail(errors.New("github down")),
		"p2 acme/alien": func() (integrationsapp.CheckoutSource, error) {
			return integrationsapp.CheckoutSource{Branch: "dev", Token: tok}, nil
		},
	}}
	ch := &runnersapp.Channel{}
	attachCheckoutSource(ch, src, func(_ context.Context, runnerID string) (bool, error) {
		return runnerID == "new", map[bool]error{true: errors.New("db")}[runnerID == "unknown"]
	})
	prepare := func(runner, adapter string, reads ...protocol.RepositoryRead) protocol.Assign {
		t.Helper()
		stored := assignCmd(t, protocol.Assign{Step: "s", Fence: 1, Project: "p1", Repository: "acme/api", Adapter: adapter, Reads: reads})
		b, err := ch.Prepare(t.Context(), runner, stored)
		var got protocol.Assign
		if err != nil || json.Unmarshal(b, &got) != nil || got.Base != "dev" || got.Credential.Token != "ghs_own" ||
			got.BotIdentity == nil || got.BotIdentity.Name != "acme-dev[bot]" { // KIN-438: the runner's fallback identity

			t.Fatalf("%s %v", b, err)
		}
		return got
	}
	forged := protocol.RepositoryRead{Repository: "acme/alien", Base: "main", Credential: &protocol.GitCredential{Token: "ghs_forged"}}
	got := prepare("new", protocol.AdapterClaude, protocol.RepositoryRead{Repository: "acme/lib"}, protocol.RepositoryRead{Repository: "acme/pub"},
		protocol.RepositoryRead{Repository: "acme/off"}, protocol.RepositoryRead{Repository: "acme/down"}, forged).Reads
	if len(got) != 5 || got[0].Base != "next" || got[0].Credential == nil || got[0].Credential.Token != "ghs_read" || got[1].Base != "dev" || got[1].Credential != nil {
		t.Fatalf("%+v", got)
	}
	for i, want := range map[int]string{2: protocol.ReadMissingOff, 3: protocol.ReadMissingNoAccess, 4: protocol.ReadMissingNotInProject} {
		if got[i].Missing != want || got[i].Base != "" || got[i].Credential != nil {
			t.Errorf("%s: %+v, want %s", got[i].Repository, got[i], want)
		}
	}
	for name, a := range map[string]protocol.Assign{
		"a runner without the capability": prepare("old", protocol.AdapterClaude, protocol.RepositoryRead{Repository: "acme/lib"}),
		"a runner nothing is known of":    prepare("unknown", protocol.AdapterClaude, protocol.RepositoryRead{Repository: "acme/lib"}),
		"the mock agent":                  prepare("new", protocol.AdapterMock, protocol.RepositoryRead{Repository: "acme/lib"}),
		"a push":                          prepare("new", protocol.AdapterPublish, protocol.RepositoryRead{Repository: "acme/lib"}),
	} {
		if len(a.Reads) != 0 {
			t.Errorf("%s gets %+v", name, a.Reads)
		}
	}
}

// KIN-329: credentials never make an assignment too large for the channel.
func TestReadsGiveWayToThePrompt(t *testing.T) {
	t.Parallel()
	long, _ := integrations.NewSecret("ghs_" + strings.Repeat("x", 2000))
	src := readSources{fakeSources: fakeSources{"p1 acme/api": {Branch: "dev"}}, read: map[string]func() (integrationsapp.CheckoutSource, error){}}
	var reads []protocol.RepositoryRead
	for i := range protocol.MaxReads + 5 {
		name := "acme/r" + strings.Repeat("i", i+1)
		src.read["p1 "+name] = func() (integrationsapp.CheckoutSource, error) {
			return integrationsapp.CheckoutSource{Branch: "dev", Token: long}, nil
		}
		reads = append(reads, protocol.RepositoryRead{Repository: name})
	}
	ch := &runnersapp.Channel{}
	attachCheckoutSource(ch, src, func(context.Context, string) (bool, error) { return true, nil })
	b, err := ch.Prepare(t.Context(), "r", assignCmd(t, protocol.Assign{Step: "s", Fence: 1, Project: "p1", Repository: "acme/api",
		Adapter: protocol.AdapterClaude, Prompt: strings.Repeat("p", protocol.MaxPromptBytes), Reads: reads}))
	var got protocol.Assign
	if err != nil || json.Unmarshal(b, &got) != nil || len(b) > protocol.MaxBodyBytes-readRoom || len(got.Reads) != protocol.MaxReads {
		t.Fatalf("%d bytes, %d repositories, %v", len(b), len(got.Reads), err)
	}
	if got.Reads[0].Credential == nil || got.Reads[len(got.Reads)-1].Missing != protocol.ReadMissingNoAccess {
		t.Fatalf("first %+v, last %+v", got.Reads[0], got.Reads[len(got.Reads)-1])
	}
}

// KIN-329: the command log holds names only, and nothing for an agent that cannot read them.
func TestAssignBodyNamesRepositoriesToRead(t *testing.T) {
	t.Parallel()
	a := workflowapp.Assignment{StepID: "s", Fence: 1, Agent: "claude", Reads: []string{"acme/lib"}}
	if b := assignBody(a); len(b.Reads) != 1 || b.Reads[0] != (protocol.RepositoryRead{Repository: "acme/lib"}) {
		t.Fatalf("%+v", b.Reads)
	}
	a.Agent = workflowapp.AgentMock
	if b := assignBody(a); b.Reads != nil {
		t.Fatalf("mock: %+v", b.Reads)
	}
}

// KIN-345: every runner that may keep copies is told to delete them, whatever projects it works for now; a runner that does
// not know the command keeps none, and does not stop the Owner's change.
func TestRunnersAreToldToForgetCopies(t *testing.T) {
	t.Parallel()
	cp, runnerID, _, _ := chatCP(t, t.TempDir())
	repo := runnersdb.New(cp.inst.DB)
	forget := forgetReads(repo, cp.channel)
	cp.channel.Agents = repo
	queued := func() []string {
		t.Helper()
		cmds, err := repo.CommandsAfter(t.Context(), runnerID, 0, 1000)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, c := range cmds {
			if c.Kind == protocol.CommandReadsForget {
				out = append(out, string(c.Body))
			}
		}
		return out
	}
	advertise(t, cp, runnerID, protocol.CommandAssign, protocol.CapabilityReads)
	if err := forget(t.Context(), "p2", ""); err != nil || len(queued()) != 0 {
		t.Fatalf("a runner that keeps nothing: %v %v", queued(), err)
	}
	advertise(t, cp, runnerID, protocol.CommandAssign, protocol.CapabilityReads, protocol.CommandReadsForget)
	if err := errors.Join(forget(t.Context(), "p2", ""), forget(t.Context(), "p2", "acme/lib")); err != nil {
		t.Fatal(err)
	}
	if got := queued(); !slices.Equal(got, []string{`{"project":"p2"}`, `{"project":"p2","repository":"acme/lib"}`}) {
		t.Fatalf("%q", got)
	}
}
