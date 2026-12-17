package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	sessionapp "github.com/tr1gl1de/kindevai/internal/runner/session/app"
	sessiondomain "github.com/tr1gl1de/kindevai/internal/runner/session/domain"
	"github.com/tr1gl1de/kindevai/internal/runner/workspace/adapters/fsstore"
	"github.com/tr1gl1de/kindevai/internal/runner/workspace/adapters/gitcli"
	"github.com/tr1gl1de/kindevai/internal/runner/workspace/adapters/scan"
	workspaceapp "github.com/tr1gl1de/kindevai/internal/runner/workspace/app"
	workspacedomain "github.com/tr1gl1de/kindevai/internal/runner/workspace/domain"
)

// changesEvery is how often a running attempt reports its changed files (only when they changed): the Control Plane
// stops a step that leaves its approved scope within about this long instead of at its end (KIN-51).
const changesEvery = 30 * time.Second

// newWorkspaces wires the workspace context (KIN-29): bare repository caches in repos/, attempt worktrees in
// workspaces/, git driven with the ai-runner binary as its credential helper (`ai-runner git-credential`). Seeds
// (KIN-167) fill a repository's first mirror from the operator's local checkout; logger (nil: discarded) gets the
// seeds that cannot be used.
func newWorkspaces(dataDir, exe, gitBaseURL string, minFreeMiB uint64, seeds workspacedomain.Seeds,
	logger *slog.Logger) (sessionWorkspaces, error) {
	g, err := gitcli.New(gitBaseURL, []string{exe, gitcli.HelperCommand})
	if err != nil {
		return sessionWorkspaces{}, err
	}
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	g.Seeds, g.Warn = seeds, logger.Warn
	return sessionWorkspaces{m: &workspaceapp.Manager{Git: g, Scanner: scan.Scanner{}, Store: fsstore.Store{DataDir: dataDir},
		MinFree: minFreeMiB << 20, Logger: logger}, git: g, logger: logger}, nil
}

// repoSeedsEnv configures seeds when no --repo-seed is given: comma-separated owner/name=/abs/path.
const repoSeedsEnv = "KINDEV_RUNNER_REPO_SEEDS"

// repoSeeds parses the --repo-seed values or, when there are none, the environment's value (KIN-167). Seeds are
// the runner operator's configuration only: nothing from the Control Plane ever names a local path.
func repoSeeds(flags []string, env string) (workspacedomain.Seeds, error) {
	vals, source := flags, "--repo-seed"
	if len(vals) == 0 {
		vals, source = splitList(env), repoSeedsEnv+" (comma-separated: a path cannot contain a comma)"
	}
	s, err := workspacedomain.ParseSeeds(vals)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", source, err)
	}
	return s, nil
}

// seedFlags collects repeated --repo-seed values.
type seedFlags []string

func (f *seedFlags) String() string     { return strings.Join(*f, ",") }
func (f *seedFlags) Set(v string) error { *f = append(*f, v); return nil }

// sessionWorkspaces adapts the workspace context's Manager to the session context's port.
type sessionWorkspaces struct {
	m      *workspaceapp.Manager
	git    *gitcli.Git
	logger *slog.Logger
}

// SeededRepos lists the repositories whose seed is usable now (names only: runner.capabilities, KIN-167).
func (w sessionWorkspaces) SeededRepos(ctx context.Context) []string {
	var out []string
	for _, r := range w.git.Seeds.Repositories() {
		if w.git.CheckSeed(ctx, r, w.git.Seeds.For(r)) == nil {
			out = append(out, r)
		}
	}
	return out
}

// CheckSeeds logs every configured seed that cannot be used (it is skipped: the mirror is cloned as usual).
func (w sessionWorkspaces) CheckSeeds(ctx context.Context) {
	for _, r := range w.git.Seeds.Repositories() {
		if err := w.git.CheckSeed(ctx, r, w.git.Seeds.For(r)); err != nil {
			w.logger.Warn("repository seed not usable, the repository will be cloned from the remote", "repository", r, "err", err)
		}
	}
}

var (
	_ sessionapp.Workspaces = sessionWorkspaces{}
	_ sessionapp.Pusher     = sessionWorkspaces{}

	_ sessionapp.RepositoryReader = sessionWorkspaces{}
)

// readMissing is the protocol's code of why a repository could not be copied for reading.
func readMissing(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return protocol.ReadMissingTimeout
	case errors.Is(err, workspacedomain.ErrReadTooLarge):
		return protocol.ReadMissingTooLarge
	case errors.Is(err, workspacedomain.ErrReadNoSpace):
		return protocol.ReadMissingNoSpace
	case errors.Is(err, workspaceapp.ErrFetch):
		return protocol.ReadMissingFetch
	}
	return protocol.ReadMissingFailed
}

// PrepareReads copies the project's other repositories for the attempt's agent to read (KIN-329).
func (w sessionWorkspaces) PrepareReads(ctx context.Context, a sessiondomain.Assignment) sessiondomain.Reads {
	want := make([]workspaceapp.Read, 0, len(a.Reads))
	for _, r := range a.Reads {
		want = append(want, workspaceapp.Read{Repository: r.Repository, Base: r.Base, Token: workspaceapp.NewToken(r.Token.Reveal()),
			Missing: r.Missing})
	}
	dir, copies := w.m.PrepareReads(ctx, workspaceapp.ReadsRequest{Step: a.Step, Fence: a.Fence, Project: a.Project,
		Epoch: a.ReadsEpoch, Own: a.Repository, Reads: want})
	out := sessiondomain.Reads{Dir: dir}
	for _, c := range copies {
		x := sessiondomain.ReadRepository{Repository: c.Repository, Branch: c.Branch, SHA: c.SHA, Dir: c.Dir, LeftOut: c.LeftOut, Missing: c.Missing}
		if c.Err != nil {
			x.Missing = readMissing(c.Err)
			w.logger.Warn("a repository to read is missing; the attempt runs without it", "step", a.Step, "fence", a.Fence,
				"repository", c.Repository, "err", c.Err)
		}
		out.Repositories = append(out.Repositories, x)
	}
	return out
}

// ReadsEpoch and ForgetReads: what is kept of other repositories for later attempts (KIN-345).
func (w sessionWorkspaces) ReadsEpoch(project string) uint64 { return w.m.ReadsEpoch(project) }

// ForgetReads implements sessionapp.RepositoryReader.
func (w sessionWorkspaces) ForgetReads(project, repository string) {
	w.m.ForgetReads(project, repository)
}

func (w sessionWorkspaces) Prepare(ctx context.Context, r sessionapp.WorkspaceRequest) (string, protocol.WorkspacePrepared, error) {
	p, err := w.m.Prepare(ctx, workspaceapp.Request{Step: r.Step, Fence: r.Fence, Task: r.Task, Repository: r.Repository,
		Base: r.Base, Token: workspaceapp.NewToken(r.Token.Reveal()), Progress: r.Progress, ReadOnly: r.ReadOnly,
		BranchHead: r.BranchHead, Merge: r.Merge, CommitMessage: r.CommitMessage,
		Identity: workspacedomain.Identity{Name: r.Identity.Name, Email: r.Identity.Email}})
	if err != nil {
		return "", protocol.WorkspacePrepared{}, err
	}
	rules := repoRules(p.Settings)
	if w.logger != nil {
		logRepoRules(w.logger, r.Step, r.Fence, rules)
	}
	if r.Settings != nil { // KIN-424: applied to the CLI over the platform floor and the machine's settings
		r.Settings(rules)
	}
	if r.GitDir != nil { // KIN-488: Claude's git is pinned to the worktree's administrative directory
		r.GitDir(p.Admin)
	}
	var merge *protocol.MergeReport
	if p.Merge != nil {
		merge = &protocol.MergeReport{Into: p.Merge.Into, Total: p.Merge.Total, Conflicts: []protocol.ConflictFile{}}
		for _, c := range p.Merge.Conflicts {
			merge.Conflicts = append(merge.Conflicts, protocol.ConflictFile{Path: c.Path, Lines: c.Lines, Binary: c.Binary})
		}
	}
	files := make([]protocol.InstructionFile, 0, len(p.Instructions))
	for _, i := range p.Instructions {
		files = append(files, protocol.InstructionFile{Path: i.Path, SHA256: i.SHA256, Size: i.Size, Symlink: i.Symlink})
	}
	return p.Dir, protocol.WorkspacePrepared{Repository: p.Repository, Branch: p.Branch, Base: p.Base, BaseSHA: p.BaseSHA,
		Instructions: files, InstructionsTruncated: p.InstructionsTruncated, Merge: merge}, nil
}

// MergeContext gives a conflict resolution's agent both sides of its conflicts (KIN-389).
func (w sessionWorkspaces) MergeContext(ctx context.Context, step string, fence int64, limit int) (string, error) {
	return w.m.MergeContext(ctx, step, fence, limit)
}

func (w sessionWorkspaces) Finish(ctx context.Context, step string, fence int64) (*protocol.WorkspaceChanges, error) {
	res, err := w.m.Finish(ctx, step, fence)
	if err != nil || res == nil {
		return nil, err
	}
	return changes(res), nil
}

// Changes reports a running attempt's worktree changes (KIN-51).
func (w sessionWorkspaces) Changes(ctx context.Context, step string, fence int64) (*protocol.WorkspaceChanges, error) {
	res, err := w.m.Changes(ctx, step, fence)
	if err != nil || res == nil {
		return nil, err
	}
	ch := changes(res)
	ch.Interim = true
	return ch, nil
}

func changes(res *workspaceapp.Result) *protocol.WorkspaceChanges {
	files := make([]protocol.ChangedFile, 0, len(res.Files))
	for _, f := range res.Files {
		files = append(files, protocol.ChangedFile{Path: f.Path, Status: f.Status})
	}
	var ichanged []protocol.InstructionChange
	for _, c := range res.InstructionsChanged {
		ichanged = append(ichanged, protocol.InstructionChange{Path: c.Path, Before: c.Before, After: c.After})
	}
	var merge *protocol.MergeOutcome
	if res.Merge != nil {
		merge = &protocol.MergeOutcome{Into: res.Merge.Into, Unresolved: res.Merge.Unresolved}
	}
	return &protocol.WorkspaceChanges{Branch: res.Branch, BaseSHA: res.BaseSHA, HeadSHA: res.HeadSHA, Files: files,
		FilesTotal: res.Total, Truncated: res.Truncated, InstructionsChanged: ichanged, Merge: merge}
}

// Diff is the diff a reviewer reviews (KIN-35).
func (w sessionWorkspaces) Diff(ctx context.Context, step string, fence int64, from, to string, limit int) (string, bool, error) {
	return w.m.Diff(ctx, step, fence, from, to, limit)
}

// Push publishes a step's reviewed work branch (KIN-36), refused when the work holds a copy of one of the task's
// plan chat attachments (KIN-229).
func (w sessionWorkspaces) Push(ctx context.Context, r sessionapp.PushRequest) (protocol.WorkspacePushed, error) {
	req := workspaceapp.PushRequest{Step: r.Step, Task: r.Task, Repository: r.Repository, Head: r.Head,
		Token: workspaceapp.NewToken(r.Token.Reveal()), Base: r.Base}
	for _, f := range r.Forbidden {
		req.Forbidden = append(req.Forbidden, workspacedomain.FileDigest{SHA256: f.SHA256, Size: f.Size})
	}
	branch, err := w.m.Push(ctx, req)
	if err != nil {
		return protocol.WorkspacePushed{}, err
	}
	return protocol.WorkspacePushed{Repository: r.Repository, Branch: branch, HeadSHA: r.Head}, nil
}
