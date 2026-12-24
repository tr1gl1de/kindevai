package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/provisioning/domain"
)

// Defaults for Service limits.
const (
	DefaultMaxRunning     = 2
	DefaultConfirmTTL     = 15 * time.Minute // credentials are dropped when the plan is not confirmed in time
	DefaultCheckTimeout   = 3 * time.Minute  // connect, privilege and preflight
	DefaultInstallTimeout = 20 * time.Minute
)

// Service runs provisioning. Create it with its exported fields set, then call Recover once at start-up.
type Service struct {
	KnownHosts KnownHosts
	Jobs       Jobs
	Net        Connector
	Tokens     TokenIssuer
	Audit      AuditLog
	Server     string // the Control Plane's public URL; empty disables provisioning
	Version    string // the Control Plane's release, the runner version to install ("dev": the latest)
	Installer  []byte // the runner installer script
	Now        func() time.Time
	NewID      func() string
	Logger     *slog.Logger

	MaxRunning                               int
	ConfirmTTL, CheckTimeout, InstallTimeout time.Duration

	once sync.Once
	wg   sync.WaitGroup
	sem  chan struct{}
	mu   sync.Mutex
	live map[string]*live
	subs map[string][]chan struct{}
}

// live is a job that is running in this process, with its credentials in memory.
type live struct {
	id      string        // never changes
	target  domain.Target // never changes
	mu      sync.Mutex
	saved   time.Time // when the log was last written to the store
	job     domain.Job
	actor   auth.Principal
	confirm chan struct{}
	cancel  context.CancelFunc
	free    func() // drops the live entry and the running slot, once; the caller holds Service.mu
}

func (s *Service) init() {
	s.once.Do(func() {
		n := s.MaxRunning
		if n <= 0 {
			n = DefaultMaxRunning
		}
		s.sem = make(chan struct{}, n)
		s.live, s.subs = map[string]*live{}, map[string][]chan struct{}{}
		if s.ConfirmTTL <= 0 {
			s.ConfirmTTL = DefaultConfirmTTL
		}
		if s.CheckTimeout <= 0 {
			s.CheckTimeout = DefaultCheckTimeout
		}
		if s.InstallTimeout <= 0 {
			s.InstallTimeout = DefaultInstallTimeout
		}
		if s.Logger == nil {
			s.Logger = slog.New(slog.DiscardHandler)
		}
	})
}

func ownerOnly(p auth.Principal) error {
	if !p.Owner {
		return domain.ErrForbidden
	}
	return nil
}

// ScannedKey is a server's host key and how it compares with the confirmed one.
type ScannedKey struct {
	Host  string
	Port  int
	Key   domain.HostKey
	Known *domain.KnownHost // the confirmed key, nil when none
}

// Match reports "new" (nothing confirmed), "match" or "mismatch".
func (k ScannedKey) Match() string {
	switch {
	case k.Known == nil:
		return "new"
	case k.Known.Check(k.Key) == nil:
		return "match"
	default:
		return "mismatch"
	}
}

// ScanHostKey reads the key a server presents (no login), for the Owner to compare before confirming it.
func (s *Service) ScanHostKey(ctx context.Context, actor auth.Principal, host string, port int) (ScannedKey, error) {
	if err := ownerOnly(actor); err != nil {
		return ScannedKey{}, err
	}
	t, err := domain.NewTarget(host, port, "root")
	if err != nil {
		return ScannedKey{}, err
	}
	key, err := s.Net.ScanHostKey(ctx, t.Host, t.Port)
	if err != nil {
		return ScannedKey{}, err
	}
	out := ScannedKey{Host: t.Host, Port: t.Port, Key: key}
	switch k, err := s.KnownHosts.KnownHost(ctx, t.Host, t.Port); {
	case err == nil:
		out.Known = &k
	case !errors.Is(err, domain.ErrNotFound):
		return ScannedKey{}, err
	}
	return out, nil
}

// ConfirmHostKey records the Owner's confirmation of the fingerprint they saw. The server is asked again, so a key
// that changed in between is refused; a different key already confirmed is never replaced (forget it first).
func (s *Service) ConfirmHostKey(ctx context.Context, actor auth.Principal, host string, port int, key domain.HostKey) (domain.KnownHost, error) {
	sk, err := s.ScanHostKey(ctx, actor, host, port)
	if err != nil {
		return domain.KnownHost{}, err
	}
	if _, err := domain.NewHostKey(key.Type, key.Fingerprint); err != nil {
		return domain.KnownHost{}, err
	}
	if sk.Key != key {
		return domain.KnownHost{}, fmt.Errorf("%w: the server now presents %s %s", domain.ErrHostKeyMismatch, sk.Key.Type, sk.Key.Fingerprint)
	}
	if sk.Known != nil {
		if err := sk.Known.Check(key); err != nil {
			return domain.KnownHost{}, err
		}
		return *sk.Known, nil
	}
	kh, err := domain.NewKnownHost(sk.Host, sk.Port, key, actor.UserID, s.Now())
	if err != nil {
		return domain.KnownHost{}, err
	}
	if err := s.KnownHosts.SaveKnownHost(ctx, kh); err != nil {
		return domain.KnownHost{}, err
	}
	s.audit(ctx, actor, KindHostKeyConfirmed, "ssh_host:"+domain.HostPort(kh.Host, kh.Port),
		map[string]string{"key_type": key.Type, "fingerprint": key.Fingerprint})
	return kh, nil
}

// ForgetHostKey removes a confirmed key, e.g. after the server was reinstalled; the next job asks again.
func (s *Service) ForgetHostKey(ctx context.Context, actor auth.Principal, host string, port int) error {
	if err := ownerOnly(actor); err != nil {
		return err
	}
	t, err := domain.NewTarget(host, port, "root")
	if err != nil {
		return err
	}
	if err := s.KnownHosts.DeleteKnownHost(ctx, t.Host, t.Port); err != nil {
		return err
	}
	s.audit(ctx, actor, KindHostKeyForgotten, "ssh_host:"+t.Address(), nil)
	return nil
}

// Start begins a job: connect, find root, run the preflight. The job then waits for Confirm with the credentials
// in memory, for at most ConfirmTTL. The credentials belong to the job from here on and are wiped when it ends.
func (s *Service) Start(ctx context.Context, actor auth.Principal, t domain.Target, c domain.Credentials) (domain.Job, error) {
	s.init()
	if err := ownerOnly(actor); err != nil {
		c.Wipe()
		return domain.Job{}, err
	}
	if s.Server == "" {
		c.Wipe()
		return domain.Job{}, domain.ErrNoServerURL
	}
	known, err := s.KnownHosts.KnownHost(ctx, t.Host, t.Port)
	if err != nil {
		c.Wipe()
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Job{}, domain.ErrHostKeyUnknown
		}
		return domain.Job{}, err
	}
	j := domain.NewJob(s.NewID(), t, c.Method, actor.UserID, s.Now())
	runCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	l := &live{id: j.ID, target: t, job: j, actor: actor, confirm: make(chan struct{}, 1), cancel: cancel}
	l.free = sync.OnceFunc(func() {
		delete(s.live, l.id)
		<-s.sem
	})
	if err := s.reserve(l); err != nil {
		cancel()
		c.Wipe()
		return domain.Job{}, err
	}
	if err := s.Jobs.CreateJob(ctx, j); err != nil {
		s.mu.Lock()
		l.free()
		s.mu.Unlock()
		cancel()
		c.Wipe()
		return domain.Job{}, err
	}
	s.audit(ctx, actor, KindStarted, "provisioning_job:"+j.ID, map[string]string{"target": t.String(), "auth": string(c.Method)})
	s.wg.Go(func() { s.run(runCtx, l, c, known) })
	return j, nil
}

// reserve takes the target and one of the running slots for l, in one step: two starts cannot both pass the check.
func (s *Service) reserve(l *live) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, other := range s.live {
		if other.target.Host == l.target.Host && other.target.Port == l.target.Port {
			return fmt.Errorf("%w: a job for %s is still running", domain.ErrBusy, l.target.Address())
		}
	}
	select {
	case s.sem <- struct{}{}:
	default:
		return domain.ErrBusy
	}
	s.live[l.id] = l
	return nil
}

// Wait blocks until every job goroutine has finished its clean-up (credentials wiped, slot released).
func (s *Service) Wait() { s.wg.Wait() }

// run is the job's goroutine; it owns c and wipes it on every way out.
func (s *Service) run(ctx context.Context, l *live, c domain.Credentials, known domain.KnownHost) {
	start := s.snapshot(l) // ID and Target never change
	id, subject := start.ID, "provisioning_job:"+start.ID
	secrets := c.Secrets()
	defer func() {
		c.Wipe()
		for _, x := range secrets {
			clear(x)
		}
		l.cancel()
		s.mu.Lock()
		l.free() // the fallback: normally finish already did, together with the final status
		s.mu.Unlock()
		s.notify(id)
	}()
	var host Host
	// finish ends the job: the host session is closed first, then — atomically under Service.mu, so nobody sees the
	// final status while the target is still held, or the target free while the status is not final — the final status
	// is saved and the target and slot are freed. When it cannot be saved the slot stays held until the clean-up.
	finish := func(fn func(*domain.Job) error) bool {
		if host != nil {
			_ = host.Close()
		}
		s.mu.Lock()
		ok := s.save(ctx, l, fn)
		if ok {
			l.free()
		}
		s.mu.Unlock()
		if ok {
			s.notify(id)
		}
		return ok
	}
	fail := func(code string, err error) {
		msg := domain.Scrub(err.Error(), secrets)
		if finish(func(j *domain.Job) error { return j.Fail(code, msg, s.Now()) }) {
			s.audit(ctx, l.actor, KindFailed, subject, map[string]string{"code": code})
		}
	}

	checkCtx, stop := context.WithTimeout(ctx, s.CheckTimeout)
	var err error
	host, err = s.Net.Connect(checkCtx, start.Target, c, known)
	if err != nil {
		stop()
		fail(connectFailure(err), err)
		return
	}
	defer func() { _ = host.Close() }()
	priv, err := host.Privilege(checkCtx)
	if err != nil {
		stop()
		code := domain.FailConnect
		if errors.Is(err, domain.ErrNoRoot) {
			code = domain.FailNoRoot
		}
		fail(code, err)
		return
	}
	raw, err := host.Preflight(checkCtx)
	stop()
	if err != nil {
		fail(domain.FailPreflight, err)
		return
	}
	pf, err := domain.ParsePreflight(raw)
	if err != nil {
		fail(domain.FailPreflight, err)
		return
	}
	if !s.update(ctx, l, func(j *domain.Job) error { return j.Checked(pf, priv, s.Now()) }) {
		return
	}

	timer := time.NewTimer(s.ConfirmTTL)
	defer timer.Stop()
	select {
	case <-l.confirm:
	case <-timer.C:
		const msg = "the plan was not confirmed in time; the credentials were dropped"
		if finish(func(j *domain.Job) error {
			if j.Status != domain.StatusAwaiting {
				return domain.ErrJobState // confirmed at this very moment: install
			}
			return j.Fail(domain.FailExpired, msg, s.Now())
		}) {
			s.audit(ctx, l.actor, KindFailed, subject, map[string]string{"code": domain.FailExpired})
			return
		}
		if s.snapshot(l).Status != domain.StatusInstalling {
			return
		}
	case <-ctx.Done():
		return // cancelled: Cancel already recorded it
	}

	installCtx, stopInstall := context.WithTimeout(ctx, s.InstallTimeout)
	defer stopInstall()
	plan := *s.snapshot(l).Plan
	in := InstallInput{Server: s.Server, Version: releaseVersion(s.Version), Packages: plan.Packages(), Installer: s.Installer,
		DockerAccess: plan.GrantsDocker()} // Confirm had the Owner's consent to it
	if plan.Runs(domain.StepEnroll) {
		if s.Tokens == nil {
			fail(domain.FailEnrollment, errors.New("enrollment tokens are not available"))
			return
		}
		id, tok, err := s.Tokens.IssueEnrollmentToken(installCtx, l.actor)
		if err != nil {
			fail(domain.FailEnrollment, err)
			return
		}
		defer clear(tok)
		secrets = append(secrets, tok)
		in.Token = tok
		s.update(ctx, l, func(j *domain.Job) error { j.TokenID = id; return nil })
	}
	err = host.Install(installCtx, in, func(line string) { s.log(ctx, l, domain.Scrub(line, secrets)) })
	if err != nil {
		// The token was handed to a server in an unknown state: revoke it before the job ends. A token the runner
		// already used is not revocable and stays as it is.
		if id := s.snapshot(l).TokenID; id != "" {
			if rerr := s.Tokens.RevokeEnrollmentToken(ctx, l.actor, id); rerr != nil {
				s.Logger.Info("enrollment token of a failed provisioning job not revoked", "job", start.ID, "err", rerr)
			}
		}
		fail(domain.FailInstall, err)
		return
	}
	if finish(func(j *domain.Job) error { return j.Succeed(s.Now()) }) {
		s.audit(ctx, l.actor, KindSucceeded, subject, map[string]string{"target": start.Target.String()})
	}
}

func connectFailure(err error) string {
	switch {
	case errors.Is(err, domain.ErrHostKeyMismatch):
		return domain.FailHostKey
	case errors.Is(err, domain.ErrAuth):
		return domain.FailAuth
	default:
		return domain.FailConnect
	}
}

var releaseRe = regexp.MustCompile(`^v?[0-9]+\.[0-9]+\.[0-9]+$`)

// releaseVersion is the runner release matching this Control Plane, or "" (the latest) for a development build.
func releaseVersion(v string) string {
	if !releaseRe.MatchString(v) {
		return ""
	}
	return "v" + strings.TrimPrefix(v, "v")
}

// logFlush is how often install output is written to the store; watchers see each line at once.
const logFlush = time.Second

// log appends a line of install output; the job is saved at most once per logFlush (the next status change saves
// the rest), so a chatty apt-get does not turn into a database write per line.
func (s *Service) log(ctx context.Context, l *live, line string) {
	l.mu.Lock()
	l.job.AddLog(line)
	if now := time.Now(); now.Sub(l.saved) >= logFlush {
		l.saved = now
		// Saved under the lock, like update, so an older snapshot never overwrites a newer status.
		if err := s.Jobs.SaveJob(ctx, l.job); err != nil {
			s.Logger.Error("saving provisioning job", "job", l.id, "err", err)
		}
	}
	l.mu.Unlock()
	s.notify(l.id)
}

// update changes the live job under its lock and saves it; false when the change was refused or not saved.
func (s *Service) update(ctx context.Context, l *live, fn func(*domain.Job) error) bool {
	if !s.save(ctx, l, fn) {
		return false
	}
	s.notify(l.id)
	return true
}

// save is update without the notification (it may run under Service.mu).
func (s *Service) save(ctx context.Context, l *live, fn func(*domain.Job) error) bool {
	l.mu.Lock()
	next := l.job
	next.Log = append([]string(nil), l.job.Log...)
	if err := fn(&next); err != nil {
		l.mu.Unlock()
		return false
	}
	err := s.Jobs.SaveJob(ctx, next)
	if err == nil {
		l.job = next
	}
	l.mu.Unlock()
	if err != nil {
		s.Logger.Error("saving provisioning job", "job", next.ID, "err", err)
		return false
	}
	return true
}

// Confirm starts the install of an awaiting job; c is the Owner's separate consent to what changes the system and to the
// runner's access to Docker.
func (s *Service) Confirm(ctx context.Context, actor auth.Principal, id string, c domain.Consent) (domain.Job, error) {
	s.init()
	if err := ownerOnly(actor); err != nil {
		return domain.Job{}, err
	}
	l, err := s.running(ctx, id)
	if err != nil {
		return domain.Job{}, err
	}
	var cerr error
	ok := s.update(ctx, l, func(j *domain.Job) error { cerr = j.Confirm(c, s.Now()); return cerr })
	if cerr != nil {
		return domain.Job{}, cerr
	}
	if !ok {
		return domain.Job{}, fmt.Errorf("saving provisioning job %s", id)
	}
	s.audit(ctx, actor, KindConfirmed, "provisioning_job:"+id, map[string]string{"dangerous": fmt.Sprint(c.Dangerous),
		"dockerAccess": fmt.Sprint(c.DockerAccess)})
	l.confirm <- struct{}{}
	return s.snapshot(l), nil
}

// CheckConfirm reports whether Confirm could run now, so a refusal does not use up a step-up grant.
func (s *Service) CheckConfirm(ctx context.Context, actor auth.Principal, id string, c domain.Consent) error {
	s.init()
	if err := ownerOnly(actor); err != nil {
		return err
	}
	l, err := s.running(ctx, id)
	if err != nil {
		return err
	}
	j := s.snapshot(l)
	return j.Confirm(c, s.Now())
}

// Cancel ends a job that has not started installing and drops its credentials.
func (s *Service) Cancel(ctx context.Context, actor auth.Principal, id string) (domain.Job, error) {
	s.init()
	if err := ownerOnly(actor); err != nil {
		return domain.Job{}, err
	}
	l, err := s.running(ctx, id)
	if err != nil {
		return domain.Job{}, err
	}
	var cerr error
	s.update(ctx, l, func(j *domain.Job) error { cerr = j.Cancel(s.Now()); return cerr })
	if cerr != nil {
		return domain.Job{}, cerr
	}
	l.cancel()
	s.audit(ctx, actor, KindCancelled, "provisioning_job:"+id, nil)
	return s.snapshot(l), nil
}

func (s *Service) running(ctx context.Context, id string) (*live, error) {
	s.mu.Lock()
	l, ok := s.live[id]
	s.mu.Unlock()
	if ok {
		return l, nil
	}
	if _, err := s.Jobs.Job(ctx, id); err != nil {
		return nil, err
	}
	return nil, domain.ErrJobState // ended, or from before a restart
}

func (s *Service) snapshot(l *live) domain.Job {
	l.mu.Lock()
	defer l.mu.Unlock()
	j := l.job
	j.Log = append([]string(nil), l.job.Log...)
	return j
}

// Job returns a job.
func (s *Service) Job(ctx context.Context, actor auth.Principal, id string) (domain.Job, error) {
	s.init()
	if err := ownerOnly(actor); err != nil {
		return domain.Job{}, err
	}
	s.mu.Lock()
	l, ok := s.live[id]
	s.mu.Unlock()
	if ok {
		return s.snapshot(l), nil
	}
	return s.Jobs.Job(ctx, id)
}

// List returns the latest jobs.
func (s *Service) List(ctx context.Context, actor auth.Principal) ([]domain.Job, error) {
	if err := ownerOnly(actor); err != nil {
		return nil, err
	}
	return s.Jobs.Jobs(ctx, 50)
}

// Subscribe returns a channel signalled (coalesced) whenever job id changes, and a function to unsubscribe.
func (s *Service) Subscribe(id string) (<-chan struct{}, func()) {
	s.init()
	ch := make(chan struct{}, 1)
	s.mu.Lock()
	s.subs[id] = append(s.subs[id], ch)
	s.mu.Unlock()
	return ch, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		subs := s.subs[id]
		for i, c := range subs {
			if c == ch {
				s.subs[id] = append(subs[:i:i], subs[i+1:]...)
				break
			}
		}
		if len(s.subs[id]) == 0 {
			delete(s.subs, id)
		}
	}
}

func (s *Service) notify(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.subs[id] {
		select {
		case c <- struct{}{}:
		default:
		}
	}
}

// Recover fails the jobs a previous process left unfinished: their credentials died with it (start again).
func (s *Service) Recover(ctx context.Context) error {
	s.init()
	jobs, err := s.Jobs.Unfinished(ctx)
	if err != nil {
		return err
	}
	for _, j := range jobs {
		if err := j.Fail(domain.FailInterrupted, "the Control Plane restarted during the job; start it again", s.Now()); err != nil {
			continue
		}
		if err := s.Jobs.SaveJob(ctx, j); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) audit(ctx context.Context, actor auth.Principal, kind, subject string, details map[string]string) {
	if s.Audit == nil {
		return
	}
	if err := s.Audit.Record(ctx, auditapp.Entry{Actor: auditapp.UserActor(actor), Kind: kind, Subject: subject, Details: details}); err != nil {
		s.Logger.Error("recording provisioning audit event", "kind", kind, "err", err)
	}
}
