package app

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// A task over two repositories (KIN-326, KIN-327): web depends on api.
func apiThenWeb() domain.Plan {
	return domain.Plan{Risk: domain.RiskL1, MaxParallel: 2, Summary: "Sign in", Contracts: []string{"POST /login returns {token}"}, Steps: []domain.PlanStep{
		{Key: "web", Title: "Form", Repository: "web", DependsOn: []string{"api"}, Scope: []string{"src/"}},
		{Key: "api", Title: "Endpoint", Repository: "api", Scope: []string{"src/"}}}}
}

type sections struct {
	mu   sync.Mutex
	text map[string]string // "repository#number"
	err  error
}

func (s *sections) SetPullRequestSection(_ context.Context, x PullRequestSection) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	if s.text == nil {
		s.text = map[string]string{}
	}
	s.text[fmt.Sprintf("%s#%d", x.Repository, x.Number)] = x.Text
	return nil
}

// publishStep runs the step of the task through implementation, an approving review and the push of head, and returns the
// implementer's assignment.
func (e publishEnv) publishStep(t *testing.T, task domain.Task, key, head string) Assignment {
	t.Helper()
	var impl Assignment
	for i, answer := range []string{`{"summary":"did ` + key + `"}`, approve} {
		e.schedule(t)
		got := e.disp.takeAssigned()
		if len(got) != 1 || got[0].StepKey != key {
			t.Fatalf("%s: assignments %+v", key, got)
		}
		if i == 0 {
			impl = got[0]
		}
		runAssigned(t, e.schedEnv, task.ID, key, "r1", answer, nil, domain.WorkChanges{BaseSHA: "b0", HeadSHA: head, Files: []string{key + ".go"}, Total: 1})
	}
	e.schedule(t)
	got := e.disp.takeAssigned()
	if len(got) != 1 || got[0].Role != domain.StepRolePublisher {
		t.Fatalf("%s: publish assignments %+v", key, got)
	}
	if err := e.push(t, got[0], domain.Push{Repository: got[0].Repository, Branch: domain.WorkBranchPrefix + task.ID + "--" + got[0].StepID, HeadSHA: head}); err != nil {
		t.Fatal(err)
	}
	return impl
}

// queued runs the handler for every message of the topic queued so far.
func (e publishEnv) queued(t *testing.T, topic string, handle func(context.Context, messaging.Delivery) error) error {
	t.Helper()
	e.out.mu.Lock()
	msgs := append([]messaging.Message(nil), e.out.msgs...)
	e.out.mu.Unlock()
	for _, m := range msgs {
		if m.Topic != topic {
			continue
		}
		if err := handle(t.Context(), messaging.Delivery{Topic: m.Topic, Key: m.Key, Payload: m.Payload, Attempt: 1}); err != nil {
			return err
		}
	}
	return nil
}

func severalEnv(t *testing.T) (publishEnv, *sections, domain.Task) {
	t.Helper()
	e := newPublishEnv()
	sec := &sections{}
	e.svc.PullSections = sec
	yes, no := true, false
	e.svc.Catalog = catalog{"p1": {{Name: "api", Public: &no}, {Name: "web", Public: &no}, {Name: "site", Public: &yes}}}
	e.pool.set("p1", cliRunner("r1", "claude", "codex"))
	return e, sec, e.task(t, apiThenWeb())
}

func TestTheDependentStepIsToldTheContractAndTheHandoff(t *testing.T) {
	t.Parallel()
	e, _, task := severalEnv(t)
	first := e.publishStep(t, task, "api", "h-api")
	if !strings.Contains(first.Prompt, "POST /login returns {token}") || strings.Contains(first.Prompt, "Done before this step") {
		t.Fatalf("first step:\n%s", first.Prompt)
	}
	second := e.publishStep(t, task, "web", "h-web")
	for _, want := range []string{"POST /login returns {token}", "Step api in api:", "did api", "Changed files: api.go"} {
		if !strings.Contains(second.Prompt, want) {
			t.Errorf("second step: no %q in\n%s", want, second.Prompt)
		}
	}
}

func TestPullRequestsOfATaskNameEachOther(t *testing.T) {
	t.Parallel()
	e, sec, task := severalEnv(t)
	e.publishStep(t, task, "api", "h-api")
	if err := e.deliver(t); err != nil {
		t.Fatal(err)
	}
	if err := e.queued(t, TopicPullRequestLinks, e.svc.HandlePullRequestLinks); err != nil || len(sec.text) != 0 {
		t.Fatalf("one pull request has nothing to name: %v %v", sec.text, err)
	}
	e.publishStep(t, task, "web", "h-web")
	if err := e.deliver(t); err != nil {
		t.Fatal(err)
	}
	if err := e.queued(t, TopicPullRequestLinks, e.svc.HandlePullRequestLinks); err != nil {
		t.Fatal(err)
	}
	if got := sec.text["api#40"]; !strings.Contains(got, "1. **this pull request**\n2. web#41\n") {
		t.Fatalf("api: %q", got)
	}
	if got := sec.text["web#41"]; !strings.Contains(got, "1. api#40\n2. **this pull request**\n") {
		t.Fatalf("web: %q", got)
	}

	// Links that cannot be written do not disturb the task.
	sec.err = messaging.Permanent(fmt.Errorf("no access"))
	if err := e.queued(t, TopicPullRequestLinks, e.svc.HandlePullRequestLinks); err != nil {
		t.Fatal(err)
	}
	if got := e.audit.last(KindPullRequestLinksFailed); got.Details["error"] != "no access" {
		t.Fatalf("audit %+v", got)
	}
}

func TestAPublicPullRequestDoesNotNamePrivateRepositories(t *testing.T) {
	t.Parallel()
	yes, no := true, false
	arts := []domain.GitArtifact{{Repository: "acme/secret", State: domain.ArtifactOpen, PRNumber: 1}, {Repository: "acme/site", State: domain.ArtifactOpen, PRNumber: 2},
		{Repository: "acme/new", State: domain.ArtifactOpen, PRNumber: 3}, {Repository: "acme/docs", State: domain.ArtifactOpening}}
	repos := []domain.RepositoryInfo{{Name: "acme/secret", Public: &no}, {Name: "acme/site", Public: &yes}, {Name: "acme/new"}, {Name: "acme/docs", Public: &yes}}
	for self, name := range map[int]string{1: "public", 2: "not read yet"} {
		got := pullRequestLinks(arts, self, repos)
		if strings.Contains(got, "secret") || self == 1 && strings.Contains(got, "acme/new") || !strings.Contains(got, "4. acme/docs (not open yet)") {
			t.Errorf("%s: %s", name, got)
		}
	}
	if got := pullRequestLinks(arts, 0, repos); !strings.Contains(got, "2. acme/site#2\n3. acme/new#3\n") || strings.Contains(got, "not named here") {
		t.Errorf("private: %s", got)
	}
}
