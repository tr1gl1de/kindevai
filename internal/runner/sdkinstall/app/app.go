// Package app gives an attempt the SDKs its step needs (KB KIN-A-15, KIN-A-18): the version its checkout asks for,
// taken from the runner's SDK directory when it is there and installed from the official source when it is not. A
// step that needs go or node therefore never waits for the machine's owner; only a failed install does, with a
// fixed code that says why.
//
// Nothing here is chosen by the task: the SDK comes from the closed list, the source and the file name from the
// domain, the version from the official index inside the allowed range. The checkout only narrows the version.
package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/sdkinstall/domain"
)

// Source is the SDKs' official sources (adapters/official). Download returns the archive's SHA-256 and nil only
// when what it wrote is verified.
type Source interface {
	Published(ctx context.Context, sdk string, pf domain.Platform) ([]domain.Published, error)
	Download(ctx context.Context, rel domain.Release, w io.Writer, progress func(percent int)) (sha256 string, err error)
}

// Staging is one release being installed (adapters/sdkdir).
type Staging interface {
	io.Writer
	Unpack(ctx context.Context, rel domain.Release) error
	Check(ctx context.Context, rel domain.Release) error
	Activate(rel domain.Release, sha256 string, stable bool, at time.Time) (domain.Installed, error)
	Close()
}

// Store is the runner's SDK directory (adapters/sdkdir). Begin waits for an install of the release another process
// runs; Checked records when the index was asked for a newer version than the release. Remove takes the release
// away at once and returns purge, which deletes its files and takes as long as they need (nil: nothing to delete).
type Store interface {
	Installed(sdk string, pf domain.Platform) []domain.Installed
	Lookup(rel domain.Release) (domain.Installed, error)
	BinDir(rel domain.Release) string
	Touch(rel domain.Release, at time.Time) error
	Checked(rel domain.Release, at time.Time) error
	Remove(rel domain.Release) (purge func(), err error)
	Begin(ctx context.Context, rel domain.Release) (Staging, error)
}

// Journal keeps what was installed and used, for whom (adapters/journal).
type Journal interface {
	Record(domain.Entry) error
}

// Installer installs SDKs and hands them to attempts.
type Installer struct {
	// Source is asked for at every install: the network profile may have changed.
	Source func() (Source, error)
	Store  Store
	// Checkout reads the named version files of the checkout at dir; a file that is not there is left out.
	Checkout func(dir string, names []string) domain.Files
	Journal  Journal
	Platform domain.Platform
	// Off says why this runner installs nothing ("": it does): its operator's flag, or it runs as root.
	Off    string
	Logger *slog.Logger
	Now    func() time.Time

	mu      sync.Mutex
	held    map[domain.Release]int
	flights map[domain.Release]*flight
}

// flight is one install that several requests wait for.
type flight struct {
	done chan struct{}
	in   domain.Installed
	err  error
}

// Request asks for one SDK for an attempt.
type Request struct {
	SDK string
	// Task names the task (and attempt) in the journal.
	Task string
	// Dir is the attempt's checkout, whose version files pick the version.
	Dir string
	// Forbidden: the project's Owner turned installing off.
	Forbidden bool
}

// Use is an SDK an attempt runs with.
type Use struct {
	Installed domain.Installed
	// Source is the official host the SDK came from, as the journal and the panel name it.
	Source string
	// Reused: it was in the directory already; nothing was downloaded for this request.
	Reused bool
	// BinDir goes on the session's PATH.
	BinDir string
	// Tools are the tools it provides, with their paths.
	Tools []Tool
	// Done ends the use: until then the version is not removed. It may be called more than once.
	Done func()
}

// Tool is a command of an installed SDK. Version is the SDK's (npm reports Node's: it is the npm that Node brings).
type Tool struct {
	Name, Version, Path string
}

// Phases of an install, as progress tells them.
const (
	PhasePreparing   = protocol.InstallPreparing
	PhaseDownloading = protocol.InstallDownloading
	PhaseUnpacking   = protocol.InstallUnpacking
	PhaseChecking    = protocol.InstallChecking
)

var (
	errTimeout = errors.New("the install took too long")
	// errGone: the version picked for the request was removed before the request held it.
	errGone = errors.New("the installed SDK version was removed meanwhile")
)

// Installable are the tools this runner can install now, for its capabilities: none when installing is off or the
// SDK has no build for this machine.
func (i *Installer) Installable() []string {
	if i.Off != "" {
		return nil
	}
	var out []string
	for _, sdk := range domain.SDKs() {
		if spec, _ := domain.SpecOf(sdk); spec.Supports(i.Platform) == nil {
			out = append(out, spec.Tools...)
		}
	}
	return out
}

// Tools are the tools of the newest installed version of every SDK, for the runner's capabilities. An attempt gets
// the version its checkout asks for from Ensure.
func (i *Installer) Tools() []Tool {
	var out []Tool
	for _, sdk := range domain.SDKs() {
		if ins := i.Store.Installed(sdk, i.Platform); len(ins) > 0 {
			out = append(out, i.tools(ins[0].Release)...)
		}
	}
	return out
}

func (i *Installer) tools(rel domain.Release) []Tool {
	spec, _ := domain.SpecOf(rel.SDK)
	var out []Tool
	for _, name := range spec.Tools {
		out = append(out, Tool{Name: name, Version: rel.Version.String(), Path: filepath.Join(i.Store.BinDir(rel), name)})
	}
	return out
}

// Ensure returns the SDK of the request in the version its checkout asks for, installing it when the directory does
// not have it. progress (may be nil) is told the steps of an install. The caller calls Use.Done when the attempt
// ended.
func (i *Installer) Ensure(ctx context.Context, req Request, progress func(phase string, percent int, v protocol.Version)) (Use, error) {
	if progress == nil {
		progress = func(string, int, protocol.Version) {}
	}
	ctx, cancel := context.WithTimeoutCause(ctx, domain.Timeout, errTimeout)
	defer cancel()
	use, err := i.ensure(ctx, req, progress)
	if err != nil && ctx.Err() != nil {
		code := domain.ErrInterrupted
		if errors.Is(context.Cause(ctx), errTimeout) {
			code = domain.ErrTimeout
		}
		err = &domain.Error{Code: code, Err: err}
	}
	if err != nil {
		i.Logger.Error("the SDK was not installed", "sdk", req.SDK, "task", req.Task, "code", domain.CodeOf(err), "err", err)
	}
	return use, err
}

// ensure answers the request. A version is picked before it is held, so the pruning of another request (or of
// another process) may remove it in between: use notices, and the request starts over and installs it again.
func (i *Installer) ensure(ctx context.Context, req Request, progress func(string, int, protocol.Version)) (Use, error) {
	for try := 1; ; try++ {
		use, err := i.ensureOnce(ctx, req, progress)
		if !errors.Is(err, errGone) {
			return use, err
		}
		if try == 3 || ctx.Err() != nil {
			return use, domain.Fail(domain.ErrDirectory, "%w", err)
		}
		i.Logger.Info("the SDK version was removed while it was picked; picking again", "sdk", req.SDK, "task", req.Task)
	}
}

func (i *Installer) ensureOnce(ctx context.Context, req Request, progress func(string, int, protocol.Version)) (Use, error) {
	spec, ok := domain.SpecOf(req.SDK)
	if !ok {
		return Use{}, domain.Fail(domain.ErrPlatform, "%q is not an SDK this runner installs", req.SDK)
	}
	if err := spec.Supports(i.Platform); err != nil {
		return Use{}, err
	}
	want := domain.Require(req.SDK, i.Checkout(req.Dir, domain.VersionFiles(req.SDK)))
	_, isFixed := want.Fixed()
	if !spec.Possible(want) { // refused whatever is published: no request for it
		_, err := spec.Choose(want, nil)
		return Use{}, err
	}
	// What is installed answers first: no network for a version that is there. Without a fixed version only a
	// stable one does: a current release another project pinned waits for what the index offers.
	var have *domain.Installed
	installed := i.Store.Installed(req.SDK, i.Platform)
	versions := make([]domain.Published, len(installed))
	for n, in := range installed {
		versions[n] = domain.Published{Version: in.Release.Version, Stable: in.Stable}
	}
	if p, ok := spec.Reusable(want, versions); ok {
		for n := range installed {
			if installed[n].Release.Version == p.Version {
				have = &installed[n]
			}
		}
		if isFixed || have.Stable && have.Fresh(i.Now()) {
			return i.use(*have, spec, req, true)
		}
	}
	if why := i.off(req); why != "" {
		if have != nil { // installed while it was on: using it installs nothing
			return i.use(*have, spec, req, true)
		}
		return Use{}, domain.Fail(domain.ErrDisabled, "%s", why)
	}
	progress(PhasePreparing, 0, protocol.Version{})
	src, chosen, err := i.choose(ctx, spec, want)
	v := chosen.Version
	if err != nil {
		if have != nil && domain.CodeOf(err) != domain.ErrVersion && ctx.Err() == nil {
			i.Logger.Warn("the SDK's source cannot be asked for a newer version; using the installed one", "sdk", req.SDK, "version", have.Release.Version, "err", err)
			return i.use(*have, spec, req, true)
		}
		return Use{}, err
	}
	if have != nil { // asked: it answers for another RefreshAfter, also when the index has nothing newer
		if err := i.Store.Checked(have.Release, i.Now()); err != nil {
			i.Logger.Warn("marking the SDK as checked for a newer version", "sdk", req.SDK, "version", have.Release.Version, "err", err)
		}
	}
	rel, err := spec.Release(i.Platform, v)
	if err != nil {
		return Use{}, err
	}
	if in, err := i.Store.Lookup(rel); err == nil {
		return i.use(in, spec, req, true)
	}
	in, mine, err := i.shared(ctx, rel, func() (domain.Installed, error) { return i.install(ctx, src, rel, chosen.Stable, progress) })
	if err != nil {
		return Use{Installed: domain.Installed{Release: rel}}, err
	}
	use, err := i.use(in, spec, req, !mine)
	if err == nil && mine {
		i.prune(req.SDK)
	}
	return use, err
}

// off says why nothing is installed for the request ("": it may be).
func (i *Installer) off(req Request) string {
	switch {
	case i.Off != "":
		return i.Off
	case req.Forbidden:
		return "installing SDKs is turned off for the project"
	}
	return ""
}

// choose asks the official index and picks the version, with what the index says of it.
func (i *Installer) choose(ctx context.Context, spec domain.Spec, want domain.Requirement) (Source, domain.Published, error) {
	src, err := i.Source()
	if err != nil {
		return nil, domain.Published{}, err
	}
	published, err := src.Published(ctx, spec.SDK, i.Platform)
	if err != nil {
		return nil, domain.Published{}, err
	}
	v, err := spec.Choose(want, published)
	chosen := domain.Published{Version: v}
	if n := slices.IndexFunc(published, func(p domain.Published) bool { return p.Version == v }); err == nil && n >= 0 {
		chosen = published[n]
	}
	return src, chosen, err
}

// shared runs install once for all the requests that ask for rel at the same time. mine: this request ran it.
func (i *Installer) shared(ctx context.Context, rel domain.Release, install func() (domain.Installed, error)) (in domain.Installed, mine bool, err error) {
	for {
		i.mu.Lock()
		if i.flights == nil {
			i.flights = map[domain.Release]*flight{}
		}
		f, running := i.flights[rel]
		if !running {
			f = &flight{done: make(chan struct{})}
			i.flights[rel] = f
		}
		i.mu.Unlock()
		if !running {
			f.in, f.err = install()
			i.mu.Lock()
			delete(i.flights, rel)
			i.mu.Unlock()
			close(f.done)
			return f.in, true, f.err
		}
		select {
		case <-f.done:
		case <-ctx.Done():
			return domain.Installed{}, false, ctx.Err()
		}
		// The attempt that ran the install was stopped: this one, still alive, runs it itself.
		if f.err != nil && (errors.Is(f.err, context.Canceled) || errors.Is(f.err, context.DeadlineExceeded)) && ctx.Err() == nil {
			continue
		}
		return f.in, false, f.err
	}
}

func (i *Installer) install(ctx context.Context, src Source, rel domain.Release, stable bool, progress func(string, int, protocol.Version)) (domain.Installed, error) {
	st, err := i.Store.Begin(ctx, rel)
	if err != nil {
		return domain.Installed{}, err
	}
	defer st.Close()
	if in, err := i.Store.Lookup(rel); err == nil { // another process installed it meanwhile
		return in, nil
	}
	i.Logger.Info("installing an SDK", "sdk", rel.SDK, "version", rel.Version, "file", rel.File())
	progress(PhaseDownloading, 0, rel.Version)
	sum, err := src.Download(ctx, rel, st, func(n int) { progress(PhaseDownloading, n, rel.Version) })
	if err != nil {
		return domain.Installed{}, err
	}
	progress(PhaseUnpacking, 0, rel.Version)
	if err := st.Unpack(ctx, rel); err != nil {
		return domain.Installed{}, err
	}
	progress(PhaseChecking, 0, rel.Version)
	if err := st.Check(ctx, rel); err != nil {
		return domain.Installed{}, err
	}
	return st.Activate(rel, sum, stable, i.Now())
}

// use hands the installed release to the request's attempt: held until Done, marked as used, written to the journal.
// The release is held first and looked up after that: pruning removes nothing that is held, so what is there then
// stays until Done. errGone: it was removed before the hold.
func (i *Installer) use(in domain.Installed, spec domain.Spec, req Request, reused bool) (Use, error) {
	now := i.Now()
	rel := in.Release
	i.mu.Lock()
	if i.held == nil {
		i.held = map[domain.Release]int{}
	}
	i.held[rel]++
	i.mu.Unlock()
	var once sync.Once
	done := func() {
		once.Do(func() {
			i.mu.Lock()
			defer i.mu.Unlock()
			if i.held[rel]--; i.held[rel] <= 0 {
				delete(i.held, rel)
			}
		})
	}
	if err := i.Store.Touch(rel, now); err != nil {
		i.Logger.Warn("marking the SDK as used", "sdk", rel.SDK, "version", rel.Version, "err", err)
	}
	in, err := i.Store.Lookup(rel)
	if err != nil {
		done()
		return Use{Installed: domain.Installed{Release: rel}}, fmt.Errorf("%w: %s %s: %w", errGone, rel.SDK, rel.Version, err)
	}
	entry := domain.Entry{At: now.UTC(), SDK: rel.SDK, Tools: spec.Tools, Version: rel.Version.String(), Source: spec.Source,
		File: rel.File(), SHA256: in.SHA256, Task: req.Task, Reused: reused}
	if err := i.Journal.Record(entry); err != nil { // an install nobody can trace is not handed out
		done()
		return Use{Installed: in}, domain.Fail(domain.ErrDirectory, "writing the SDK install journal: %w", err)
	}
	if reused {
		i.Logger.Info("using an installed SDK", "sdk", rel.SDK, "version", rel.Version, "task", req.Task)
	} else {
		i.Logger.Info("SDK installed", "sdk", rel.SDK, "version", rel.Version, "source", spec.Source, "sha256", in.SHA256, "task", req.Task)
	}
	return Use{Installed: in, Source: spec.Source, Reused: reused, BinDir: i.Store.BinDir(rel), Tools: i.tools(rel), Done: done}, nil
}

// prune removes the versions of sdk nothing uses any more. Whether a version is held is asked and the version
// taken away in one step (use holds a version before it looks it up), so a request never gets a version that is
// being removed. Only that step runs under the lock: it is one rename, the deletion of the files is not.
func (i *Installer) prune(sdk string) {
	held := func(rel domain.Release) bool {
		i.mu.Lock()
		defer i.mu.Unlock()
		return i.held[rel] > 0
	}
	for _, rel := range domain.Stale(i.Store.Installed(sdk, i.Platform), held, i.Now()) {
		i.mu.Lock()
		if i.held[rel] > 0 { // taken since the list was made
			i.mu.Unlock()
			continue
		}
		purge, err := i.Store.Remove(rel)
		i.mu.Unlock()
		if purge != nil { // the files go outside the lock: other attempts get and end their SDKs meanwhile
			purge()
		}
		if err != nil {
			i.Logger.Warn("removing an old SDK version", "sdk", rel.SDK, "version", rel.Version, "err", err)
			continue
		}
		i.Logger.Info("removed an old SDK version", "sdk", rel.SDK, "version", rel.Version)
	}
}
