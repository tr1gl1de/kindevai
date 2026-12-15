//go:build unix

package cliagent

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"github.com/tr1gl1de/kindevai/internal/runner/session/app"
	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

// Resume tells whether a chat turn (KIN-418) can resume a native session of its task's attempt (app.SessionFinder).
// A sandboxed run sees only its task's session store (KIN-86), a run on the host the CLI's own home. Claude keeps its
// transcripts per working directory (~/.claude/projects/<encoded cwd>/<id>.jsonl) and a chat turn has a working
// directory of its own, so a transcript found under another directory is copied (never moved or linked) to the turn's;
// Codex finds its rollouts by id (sessions/YYYY/MM/DD/rollout-…-<id>.jsonl) wherever they were written. Nothing that is
// not a regular file of the store or home is read; a session that cannot be found or copied is a fresh session.
type Resume struct {
	Store  *SessionStore
	Agents *Agents
}

var _ app.SessionFinder = (*Resume)(nil)

// Bounds of the search: a store or home with more entries than these is not searched further.
const (
	maxResumeEntries = 20000
	// maxResumeCopy bounds a transcript copied for a chat turn (the task's store holds DefaultSessionLimit in all).
	maxResumeCopy = 64 << 20
	// maxClaudeProjectDir: Claude shortens longer encoded directories in its own way; such a turn starts fresh.
	maxClaudeProjectDir = 200
)

var (
	resumeIDRe    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)
	claudeEncodRe = regexp.MustCompile(`[^A-Za-z0-9]`)
)

// Resumable implements app.SessionFinder.
func (r *Resume) Resumable(q app.SessionQuery) bool {
	if !resumeIDRe.MatchString(q.Session) {
		return false
	}
	base, ok := r.base(q)
	if !ok {
		return false
	}
	switch q.Agent {
	case domain.AgentClaude:
		return claudeResumable(base, q)
	case domain.AgentCodex:
		return codexResumable(base, q.Session)
	}
	return false
}

// base is the directory the CLI keeps its sessions in, as the run will see it.
func (r *Resume) base(q app.SessionQuery) (string, bool) {
	d, err := DialectFor(q.Agent)
	if err != nil {
		return "", false
	}
	if q.Confined {
		if r.Store == nil || q.Project == "" || q.Task == "" {
			return "", false
		}
		return filepath.Join(r.Store.Root, storeName(q.Project), storeName(q.Task), q.Agent), true
	}
	if r.Agents == nil || r.Agents.Adapters[q.Agent] == nil {
		return "", false
	}
	cfg := r.Agents.Adapters[q.Agent].Config
	if q.Agent == domain.AgentCodex {
		for _, kv := range cfg.Env {
			if v, ok := strings.CutPrefix(kv, "CODEX_HOME="); ok && filepath.IsAbs(v) {
				return filepath.Join(v, "sessions"), true
			}
		}
	}
	if !filepath.IsAbs(cfg.Home) {
		return "", false
	}
	return filepath.Join(cfg.Home, d.SessionDir()), true
}

// ClaudeProjectDir is the directory name Claude Code keeps the transcripts of a working directory under: every
// character but ASCII letters and digits becomes "-".
func ClaudeProjectDir(workdir string) string { return claudeEncodRe.ReplaceAllString(workdir, "-") }

func claudeResumable(base string, q app.SessionQuery) bool {
	wd := q.Workdir
	if wd == "" { // the working directory Agents.Prepare makes for a run without a worktree
		wd = filepath.Join(q.Dir, "work")
	}
	if p, err := filepath.EvalSymlinks(filepath.Dir(wd)); err == nil { // the CLI sees its real cwd
		wd = filepath.Join(p, filepath.Base(wd))
	}
	project := ClaudeProjectDir(wd)
	if len(project) > maxClaudeProjectDir {
		return false
	}
	name := q.Session + ".jsonl"
	target := filepath.Join(base, project, name)
	if regularFile(target) {
		return true
	}
	src := ""
	err := eachDir(base, func(dir string) bool {
		if p := filepath.Join(base, dir, name); regularFile(p) {
			src = p
			return false
		}
		return true
	})
	if err != nil || src == "" {
		return false
	}
	return copyTranscript(src, target) == nil
}

// eachDir calls fn with the name of each directory directly in dir (no symlink) until it returns false, reading at
// most maxResumeEntries entries.
func eachDir(dir string, fn func(name string) bool) error {
	f, err := os.Open(dir) //nolint:gosec // the CLI's session directory, from the runner's own configuration
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	seen := 0
	for seen < maxResumeEntries {
		ents, err := f.ReadDir(readBatch)
		for _, e := range ents {
			seen++
			if e.Type().IsDir() && !fn(e.Name()) {
				return nil
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
	return nil
}

func regularFile(p string) bool {
	fi, err := os.Lstat(p)
	return err == nil && fi.Mode().IsRegular()
}

// copyTranscript copies src to dst (a new file, owner-only; its directory made owner-only when missing).
func copyTranscript(src, dst string) (err error) {
	in, err := os.OpenFile(src, os.O_RDONLY|syscall.O_NOFOLLOW, 0) //nolint:gosec // checked: a regular file of the store
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	if fi, err := in.Stat(); err != nil || !fi.Mode().IsRegular() || fi.Size() > maxResumeCopy {
		return errors.New("not a transcript to copy")
	}
	dir := filepath.Dir(dst)
	if fi, err := os.Lstat(dir); err == nil && !fi.IsDir() {
		return errors.New("not a directory")
	} else if errors.Is(err, fs.ErrNotExist) {
		if err := os.Mkdir(dir, 0o700); err != nil {
			return err
		}
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600) //nolint:gosec // our path
	if err != nil {
		return err
	}
	defer func() {
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			_ = os.Remove(dst)
		}
	}()
	_, err = io.Copy(out, io.LimitReader(in, maxResumeCopy))
	return err
}

// codexResumable looks for the session's rollout in the dated directories below base (YYYY/MM/DD).
func codexResumable(base, id string) bool {
	suffix := "-" + id + ".jsonl"
	seen := 0
	var walk func(dir string, depth int) bool
	walk = func(dir string, depth int) bool {
		ents, err := os.ReadDir(dir)
		if err != nil {
			return false
		}
		for _, e := range ents {
			if seen++; seen > maxResumeEntries {
				return false
			}
			switch {
			case depth < 3 && e.Type().IsDir():
				if walk(filepath.Join(dir, e.Name()), depth+1) {
					return true
				}
			case depth == 3 && e.Type().IsRegular() && strings.HasPrefix(e.Name(), "rollout-") && strings.HasSuffix(e.Name(), suffix):
				return true
			}
		}
		return false
	}
	return walk(base, 0)
}
