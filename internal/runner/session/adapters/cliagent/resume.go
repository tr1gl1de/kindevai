//go:build unix

package cliagent

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/tr1gl1de/kindevai/internal/runner/platform/secfile"
	"github.com/tr1gl1de/kindevai/internal/runner/session/app"
	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

// Resume lets a chat turn (KIN-418) resume a native session of its task's attempt (app.SessionFinder).
//
// The runner remembers, per task, the sessions its own attempts ran and the working directory each ran in (Remember,
// in Index). A chat turn may resume only such a session, and only from where that attempt kept it: a sandboxed run's
// task session store (KIN-86) or the CLI's home on the host, under the attempt's own directory. A session id the
// runner has no record of for this task (another task's, the operator's own sessions on this machine, a made-up one)
// is missing: the turn answers in a fresh session.
//
// Claude keeps its transcripts per working directory (~/.claude/projects/<encoded cwd>/<id>.jsonl) and a chat turn has
// a working directory of its own, so the attempt's transcript is copied (never moved or linked) to the turn's
// directory, under each name the turn's cwd may be encoded with (its path as given and as resolved). Forget removes
// those directories once the turn ended, with whatever the turn wrote there, so nothing of a turn stays in the CLI's
// home. In the store, a copy that would take the task's store over its quota is not made.
//
// Codex finds its rollouts by id (sessions/YYYY/MM/DD/rollout-…-<id>.jsonl) below CODEX_HOME, and every Codex run has
// a CODEX_HOME of its own whose sessions directory starts empty (KIN-455): SeedCodex copies in the one rollout the run
// resumes (only a session the task's attempts ran, from where that kind of run keeps it), Remember copies an attempt's
// own rollout back there once it ended. A chat turn's rollout is never copied back: it goes with its state directory.
type Resume struct {
	Store  *SessionStore
	Agents *Agents
	// Index is the directory of the per-task session records (in the runner's data directory).
	Index string
	Now   func() time.Time // time.Now when nil

	mu sync.Mutex // the index files
}

var _ app.SessionFinder = (*Resume)(nil)

// Bounds.
const (
	maxResumeEntries = 20000
	// maxResumeCopy bounds a transcript copied for a chat turn (the task's store holds DefaultSessionLimit in all).
	maxResumeCopy = 64 << 20
	// maxClaudeProjectDir: Claude shortens longer encoded directories in its own way; such a turn starts fresh.
	maxClaudeProjectDir = 200
	// maxIndexed bounds the sessions remembered per task (the oldest go first).
	maxIndexed = 256
)

var (
	resumeIDRe    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)
	claudeEncodRe = regexp.MustCompile(`[^A-Za-z0-9]`)
)

// indexed is one session an attempt of the task ran.
type indexed struct {
	Agent    string    `json:"agent"`
	ID       string    `json:"id"`
	Dir      string    `json:"dir"` // the attempt's working directory
	Confined bool      `json:"confined,omitempty"`
	At       time.Time `json:"at"`
}

func (r *Resume) now() time.Time {
	if r.Now == nil {
		return time.Now()
	}
	return r.Now()
}

func (r *Resume) indexFile(project, task string) (string, bool) {
	if r.Index == "" || project == "" || task == "" {
		return "", false
	}
	return filepath.Join(r.Index, storeName(project), storeName(task)+".json"), true
}

func readIndex(name string) []indexed {
	f, err := os.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW, 0) //nolint:gosec // the runner's own index
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	var list []indexed
	if json.NewDecoder(io.LimitReader(f, 1<<20)).Decode(&list) != nil {
		return nil
	}
	return list
}

// Remember records that an attempt of the task ran q.Session in q.Workdir (not for a chat turn: its sessions are
// removed) and, for Codex, copies the attempt's rollout from its own CODEX_HOME (in q.Dir) back to where the task's
// sessions are kept. Best effort: a session that was not recorded is not resumed.
func (r *Resume) Remember(q app.SessionQuery) {
	name, ok := r.indexFile(q.Project, q.Task)
	if !ok || !resumeIDRe.MatchString(q.Session) || !filepath.IsAbs(q.Workdir) {
		return
	}
	if q.Agent == domain.AgentCodex {
		r.keepCodex(q)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	list := slices.DeleteFunc(readIndex(name), func(e indexed) bool { return e.Agent == q.Agent && e.ID == q.Session })
	list = append(list, indexed{Agent: q.Agent, ID: q.Session, Dir: q.Workdir, Confined: q.Confined, At: r.now()})
	if len(list) > maxIndexed {
		list = list[len(list)-maxIndexed:]
	}
	b, err := json.Marshal(list)
	if err != nil {
		return
	}
	for _, d := range []string{r.Index, filepath.Dir(name)} {
		if secfile.EnsureDir(d) != nil {
			return
		}
	}
	tmp := name + ".tmp"
	if os.WriteFile(tmp, b, 0o600) != nil || os.Rename(tmp, name) != nil {
		_ = os.Remove(tmp)
	}
}

// ForgetTask drops the task's records (sessions.purge, KIN-239).
func (r *Resume) ForgetTask(project, task string) {
	if name, ok := r.indexFile(project, task); ok {
		r.mu.Lock()
		defer r.mu.Unlock()
		_ = os.Remove(name)
	}
}

func (r *Resume) lookup(q app.SessionQuery) (indexed, bool) {
	name, ok := r.indexFile(q.Project, q.Task)
	if !ok {
		return indexed{}, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, e := range readIndex(name) {
		if e.Agent == q.Agent && e.ID == q.Session {
			return e, true
		}
	}
	return indexed{}, false
}

// Resumable implements app.SessionFinder.
func (r *Resume) Resumable(q app.SessionQuery) bool {
	if !resumeIDRe.MatchString(q.Session) {
		return false
	}
	rec, ok := r.lookup(q)
	if !ok || rec.Confined != q.Confined { // the session lives where the other kind of run keeps it
		return false
	}
	base, ok := r.base(q)
	if !ok {
		return false
	}
	switch q.Agent {
	case domain.AgentClaude:
		return r.claudeResumable(base, rec, q)
	case domain.AgentCodex:
		return codexRollout(base, q.Session) != ""
	}
	return false
}

// Forget removes what a chat turn left in the CLI's session directory: for Claude the turn's own project directories
// (the copied transcript and anything the turn wrote). A Codex turn wrote only to its own CODEX_HOME, which goes with
// its state directory.
func (r *Resume) Forget(q app.SessionQuery) {
	if q.Agent != domain.AgentClaude {
		return
	}
	base, ok := r.base(q)
	if !ok {
		return
	}
	for _, d := range ClaudeProjectDirs(turnDir(q)) {
		p := filepath.Join(base, d)
		if fi, err := os.Lstat(p); err == nil && fi.IsDir() {
			_ = os.RemoveAll(p)
		}
	}
}

// SeedCodex implements CodexSeeder: the rollout comes from where the task's attempt kept it (the operator's sessions
// on the host, the task's store in the sandbox), never from anywhere else.
func (r *Resume) SeedCodex(project, task, session string, confined bool, home string) bool {
	q := app.SessionQuery{Project: project, Task: task, Agent: domain.AgentCodex, Session: session, Confined: confined}
	if !resumeIDRe.MatchString(session) || !filepath.IsAbs(home) {
		return false
	}
	if rec, ok := r.lookup(q); !ok || rec.Confined != confined {
		return false
	}
	base, ok := r.base(q)
	if !ok {
		return false
	}
	src := codexRollout(base, session)
	if src == "" {
		return false
	}
	rel, err := filepath.Rel(base, src)
	return err == nil && copyRollout(base, filepath.Join(home, codexSessionsDir), rel, nil) == nil
}

// keepCodex copies the rollout of the attempt q from its own CODEX_HOME back to where the task's sessions are kept
// (best effort: a rollout that is not there is not resumed).
func (r *Resume) keepCodex(q app.SessionQuery) {
	if !filepath.IsAbs(q.Dir) {
		return
	}
	own := filepath.Join(q.Dir, CodexHomeDir, codexSessionsDir)
	src := codexRollout(own, q.Session)
	base, ok := r.base(q)
	if src == "" || !ok {
		return
	}
	rel, err := filepath.Rel(own, src)
	if err != nil {
		return
	}
	var room func(int64) bool
	if q.Confined {
		room = func(n int64) bool { return r.roomFor(q, n, 1) }
	} else if os.MkdirAll(base, 0o700) != nil { // the operator's own sessions directory
		return
	}
	_ = copyRollout(own, base, rel, room)
}

// base is the directory the CLI keeps its sessions in, as the run sees it.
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

// ClaudeProjectDirs are the names a run in workdir may keep its transcripts under: its path as given and, when a
// symlink leads to it, as resolved (the CLI names it by the cwd it sees; on the host that is the resolved path, in the
// sandbox the path the worktree is bound at). Names Claude would shorten are left out.
func ClaudeProjectDirs(workdir string) []string {
	paths := []string{workdir}
	if p, err := filepath.EvalSymlinks(filepath.Dir(workdir)); err == nil {
		paths = append(paths, filepath.Join(p, filepath.Base(workdir)))
	}
	var out []string
	for _, p := range paths {
		if d := ClaudeProjectDir(p); len(d) <= maxClaudeProjectDir && !slices.Contains(out, d) {
			out = append(out, d)
		}
	}
	return out
}

// turnDir is the chat turn's working directory ("" Workdir: the one Agents.Prepare makes under Dir).
func turnDir(q app.SessionQuery) string {
	if q.Workdir == "" {
		return filepath.Join(q.Dir, "work")
	}
	return q.Workdir
}

func (r *Resume) claudeResumable(base string, rec indexed, q app.SessionQuery) bool {
	name := q.Session + ".jsonl"
	src := ""
	for _, d := range ClaudeProjectDirs(rec.Dir) { // only where the task's attempt ran
		if p := filepath.Join(base, d, name); regularFile(p) {
			src = p
			break
		}
	}
	targets := ClaudeProjectDirs(turnDir(q))
	if src == "" || len(targets) == 0 {
		return false
	}
	fi, err := os.Lstat(src)
	if err != nil || fi.Size() > maxResumeCopy || q.Confined && !r.roomFor(q, fi.Size()*int64(len(targets)), len(targets)) {
		return false
	}
	for _, d := range targets {
		dst := filepath.Join(base, d, name)
		if dst == src || regularFile(dst) {
			continue
		}
		if copyTranscript(src, dst) != nil {
			r.Forget(q)
			return false
		}
	}
	return true
}

// roomFor reports whether the task's store takes bytes more in files more entries (and their directories) within its
// quota.
func (r *Resume) roomFor(q app.SessionQuery, bytes int64, files int) bool {
	s := r.Store
	taskDir := filepath.Join(s.Root, storeName(q.Project), storeName(q.Task))
	u, over, err := measure(taskDir, false, s.limit(), s.entryLimit())
	return err == nil && !over && u.bytes+bytes <= s.limit() && u.entries+2*int64(files) <= s.entryLimit()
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

// codexRollout is the path of the session's rollout in the dated directories below base (YYYY/MM/DD), "" none.
func codexRollout(base, id string) string {
	suffix := "-" + id + ".jsonl"
	seen := 0
	var walk func(dir string, depth int) string
	walk = func(dir string, depth int) string {
		ents, err := os.ReadDir(dir)
		if err != nil {
			return ""
		}
		for _, e := range ents {
			if seen++; seen > maxResumeEntries {
				return ""
			}
			p := filepath.Join(dir, e.Name())
			switch {
			case depth < 3 && e.Type().IsDir():
				if found := walk(p, depth+1); found != "" {
					return found
				}
			case depth == 3 && e.Type().IsRegular() && strings.HasPrefix(e.Name(), "rollout-") && strings.HasSuffix(e.Name(), suffix):
				return p
			}
		}
		return ""
	}
	return walk(base, 0)
}

// rolloutRelRe is a rollout's path below a sessions directory.
var rolloutRelRe = regexp.MustCompile(`^[0-9]{4}/[0-9]{2}/[0-9]{2}/rollout-[A-Za-z0-9_-]{1,200}\.jsonl$`)

// copyRollout copies the rollout rel from below src to below dst, replacing what is there. Neither side's symlinks lead
// out of its directory (os.Root): the agent may write to both (the attempt's home, the task's store). room, when set,
// says whether a copy of so many bytes fits.
func copyRollout(src, dst, rel string, room func(int64) bool) (err error) {
	if !rolloutRelRe.MatchString(filepath.ToSlash(rel)) {
		return errors.New("not a rollout path")
	}
	sr, err := os.OpenRoot(src)
	if err != nil {
		return err
	}
	defer func() { _ = sr.Close() }()
	in, err := sr.OpenFile(rel, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	fi, err := in.Stat()
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > maxResumeCopy || room != nil && !room(fi.Size()) {
		return errors.New("not a rollout to copy")
	}
	dr, err := os.OpenRoot(dst)
	if err != nil {
		return err
	}
	defer func() { _ = dr.Close() }()
	if err := dr.MkdirAll(filepath.Dir(rel), 0o700); err != nil {
		return err
	}
	tmp := filepath.Join(filepath.Dir(rel), ".copy-"+filepath.Base(rel))
	_ = dr.Remove(tmp)
	out, err := dr.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = dr.Remove(tmp)
		}
	}()
	_, err = io.Copy(out, io.LimitReader(in, maxResumeCopy))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return dr.Rename(tmp, rel)
}
