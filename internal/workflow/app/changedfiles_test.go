package app

import (
	"slices"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

func (e env) withExecution(t *testing.T, rev int, steps ...domain.Step) {
	t.Helper()
	ex := &domain.Execution{ID: "ex1", TaskID: "t1", PlanRevision: rev, CreatedAt: t0, Steps: steps}
	if err := e.repo.CreateExecution(t.Context(), ex); err != nil {
		t.Fatal(err)
	}
}

// KIN-514: the files the merge is judged by are the union of every attempt's reported files, per step.
func TestTaskChangedFilesUnionsAttemptsAndKeepsTheLatestHead(t *testing.T) {
	t.Parallel()
	e := newEnv()
	e.withExecution(t, 2,
		domain.Step{ID: "s1", Key: "backend", Repository: "api", Attempts: []domain.Attempt{
			{Files: []string{"b.go", "a.go"}, FilesTotal: 2, HeadSHA: "h1"},
			{Files: []string{"a.go", "ci.yml"}, FilesTotal: 2, HeadSHA: "h2"}}}, // a fix round
		domain.Step{ID: "s2", Key: "ui", Repository: "web", Attempts: []domain.Attempt{
			{Files: []string{"x.ts"}, FilesTotal: 1, HeadSHA: "w1"}}},
		domain.Step{ID: "s3", Key: "idle", Repository: "docs"}) // reported nothing: left out
	got, err := e.svc.TaskChangedFiles(t.Context(), "t1", 2)
	if err != nil || len(got) != 2 {
		t.Fatalf("%+v %v", got, err)
	}
	if got[0].Repository != "api" || !slices.Equal(got[0].Files, []string{"a.go", "b.go", "ci.yml"}) || got[0].Head != "h2" || got[0].Truncated {
		t.Errorf("api: %+v", got[0])
	}
	if got[1].Repository != "web" || got[1].Head != "w1" {
		t.Errorf("web: %+v", got[1])
	}
}

func TestTaskChangedFilesFlagsATruncatedReport(t *testing.T) {
	t.Parallel()
	e := newEnv()
	e.withExecution(t, 1, domain.Step{ID: "s1", Repository: "api", Attempts: []domain.Attempt{
		{Files: []string{"a.go"}, FilesTotal: 500}}})
	got, err := e.svc.TaskChangedFiles(t.Context(), "t1", 1)
	if err != nil || len(got) != 1 || !got[0].Truncated {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestTaskChangedFilesOfAnotherRevisionOrNoExecutionIsNothing(t *testing.T) {
	t.Parallel()
	e := newEnv()
	if got, err := e.svc.TaskChangedFiles(t.Context(), "t1", 1); err != nil || got != nil {
		t.Fatalf("no execution: %+v %v", got, err)
	}
	e.withExecution(t, 1, domain.Step{ID: "s1", Repository: "api", Attempts: []domain.Attempt{{Files: []string{"a.go"}, FilesTotal: 1}}})
	if got, err := e.svc.TaskChangedFiles(t.Context(), "t1", 2); err != nil || got != nil {
		t.Fatalf("revision mismatch: %+v %v", got, err)
	}
}

// A conflict-resolution, CI-fix or publish commit moves the pull request's head without a new file name: the head of
// every artifact of the execution is part of what the Owner's approval is bound to.
func TestTaskChangedFilesListsTheArtifactHeadsAndAStepsHeadWithoutFiles(t *testing.T) {
	t.Parallel()
	e := newEnv()
	cs := &memChangeSets{}
	e.svc.ChangeSets = cs
	e.withExecution(t, 1,
		domain.Step{ID: "s1", Repository: "api", Attempts: []domain.Attempt{{Files: []string{"a.go"}, FilesTotal: 1, HeadSHA: "h1"}}},
		domain.Step{ID: "s2", Repository: "web", Attempts: []domain.Attempt{{HeadSHA: "w9"}}}) // a head, no files
	_ = cs.SaveArtifact(t.Context(), domain.GitArtifact{ExecutionID: "ex1", TaskID: "t1", Repository: "api", Branch: "b", HeadSHA: "pr7"})
	_ = cs.SaveArtifact(t.Context(), domain.GitArtifact{ExecutionID: "old", TaskID: "t1", Repository: "api", Branch: "b2", HeadSHA: "x"})
	got, err := e.svc.TaskChangedFiles(t.Context(), "t1", 1)
	if err != nil {
		t.Fatal(err)
	}
	var heads []string
	for _, c := range got {
		heads = append(heads, c.Repository+":"+c.Head)
	}
	if !slices.Equal(heads, []string{"api:h1", "web:w9", "api:pr7"}) {
		t.Fatalf("heads %v", heads)
	}
}
