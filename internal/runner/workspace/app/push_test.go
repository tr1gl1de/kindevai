package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/runner/workspace/domain"
)

func (g *fakeGit) Push(_ context.Context, mirror, repository, branch, sha string, tok Token) error {
	g.log("push " + mirror + " " + repository + " " + branch + " " + sha)
	g.mu.Lock()
	g.tokens = append(g.tokens, tok.Reveal())
	g.mu.Unlock()
	return g.fetchErr
}

// KIN-36: the publish step pushes the reviewed head to the step's own work branch from the repository cache, with
// the assignment's token.
func TestPushPublishesTheStepBranch(t *testing.T) {
	t.Parallel()
	m, g, _, _ := newManager()
	branch, err := m.Push(t.Context(), PushRequest{Step: "st1", Task: "KIN-29", Repository: "acme/api",
		Head: "abc", Token: NewToken("ghs_x")})
	if err != nil || branch != "feature/KIN-29--st1" {
		t.Fatalf("%q %v", branch, err)
	}
	if !slices.Equal(g.calls, []string{"push /r/acme/api.git acme/api feature/KIN-29--st1 abc"}) || g.tokens[0] != "ghs_x" {
		t.Fatalf("%v %v", g.calls, g.tokens)
	}
	g.fetchErr = errors.New("rejected")
	if _, err := m.Push(t.Context(), PushRequest{Step: "st1", Task: "KIN-29", Repository: "acme/api", Head: "abc"}); err == nil {
		t.Fatal("a rejected push succeeded")
	}
	for _, r := range []PushRequest{{Step: "st1", Task: "KIN-29", Repository: "bad"}, {Step: "a--b", Task: "KIN-29", Repository: "acme/api"}} {
		if _, err := m.Push(t.Context(), r); err == nil {
			t.Errorf("%+v pushed", r)
		}
	}
}

// leakGit is a fakeGit that checks work for copies of files (KIN-229).
type leakGit struct {
	*fakeGit
	leaks []string
	asked []string
}

func (g *leakGit) Leaks(_ context.Context, mirror, base, head string, files []domain.FileDigest) ([]string, error) {
	g.asked = append(g.asked, mirror+" "+base+" "+head+" "+files[0].SHA256)
	return g.leaks, nil
}

// AC 5 (KIN-229): a push whose work contains a copy of one of the task's attachments is refused before git pushes,
// naming the files; without such files it goes on; a runner whose git cannot check refuses rather than leak.
func TestPushRefusesCopiesOfTheTasksAttachments(t *testing.T) {
	t.Parallel()
	m, g, _, _ := newManager()
	lg := &leakGit{fakeGit: g, leaks: []string{"docs/secret.env"}}
	m.Git = lg
	r := PushRequest{Step: "st1", Task: "KIN-29", Repository: "acme/api", Base: "dev", Head: "abc",
		Forbidden: []domain.FileDigest{{SHA256: "ab", Size: 3}}}
	_, err := m.Push(t.Context(), r)
	if !errors.Is(err, ErrAttachmentInWork) || !strings.Contains(err.Error(), "docs/secret.env") {
		t.Fatalf("leak pushed: %v", err)
	}
	if len(g.calls) != 0 || !slices.Equal(lg.asked, []string{"/r/acme/api.git dev abc ab"}) {
		t.Fatalf("calls %v asked %v", g.calls, lg.asked)
	}
	lg.leaks = nil
	if _, err := m.Push(t.Context(), r); err != nil || len(g.calls) != 1 {
		t.Fatalf("clean work: %v %v", err, g.calls)
	}
	m.Git = g // cannot check
	if _, err := m.Push(t.Context(), r); err == nil {
		t.Fatal("pushed unchecked")
	}
	r.Base = ""
	m.Git = lg
	if _, err := m.Push(t.Context(), r); err == nil {
		t.Fatal("pushed without a base to check against")
	}
}
