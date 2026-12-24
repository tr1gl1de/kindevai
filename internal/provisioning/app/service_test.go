package app_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/provisioning/app"
	"github.com/tr1gl1de/kindevai/internal/provisioning/domain"
)

const (
	fp1 = "SHA256:nThbg6kXUpJWGl7E1IGOCspRomTxdCARLviKw6E5SY8"
	fp2 = "SHA256:AAAAg6kXUpJWGl7E1IGOCspRomTxdCARLviKw6E5SY8"
)

var owner = auth.Principal{UserID: "u1", Login: "owner", Owner: true}

type memStore struct {
	mu        sync.Mutex
	known     map[string]domain.KnownHost
	jobs      map[string]domain.Job
	failFinal bool         // SaveJob refuses a final status
	dump      bytes.Buffer // every saved value, JSON-encoded, for the credential scanner
}

func newStore() *memStore {
	return &memStore{known: map[string]domain.KnownHost{}, jobs: map[string]domain.Job{}}
}

func (m *memStore) record(v any) {
	b, _ := json.Marshal(v)
	m.dump.Write(b)
	fmt.Fprintf(&m.dump, "%+v\n", v)
}

func (m *memStore) KnownHost(_ context.Context, h string, p int) (domain.KnownHost, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	k, ok := m.known[domain.HostPort(h, p)]
	if !ok {
		return k, domain.ErrNotFound
	}
	return k, nil
}

func (m *memStore) SaveKnownHost(_ context.Context, k domain.KnownHost) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.record(k)
	m.known[domain.HostPort(k.Host, k.Port)] = k
	return nil
}

func (m *memStore) DeleteKnownHost(_ context.Context, h string, p int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.known, domain.HostPort(h, p))
	return nil
}

func (m *memStore) CreateJob(ctx context.Context, j domain.Job) error { return m.SaveJob(ctx, j) }

func (m *memStore) SaveJob(_ context.Context, j domain.Job) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failFinal && j.Status.Final() {
		return errors.New("disk full")
	}
	m.record(j)
	m.jobs[j.ID] = j
	return nil
}

func (m *memStore) Job(_ context.Context, id string) (domain.Job, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j, ok := m.jobs[id]
	if !ok {
		return j, domain.ErrNotFound
	}
	return j, nil
}

func (m *memStore) Jobs(context.Context, int) ([]domain.Job, error) { return nil, nil }

func (m *memStore) Unfinished(context.Context) ([]domain.Job, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []domain.Job
	for _, j := range m.jobs {
		if !j.Status.Final() {
			out = append(out, j)
		}
	}
	return out, nil
}

// fakeNet is a server whose output echoes the secrets it was given, as a hostile or careless host might.
type fakeNet struct {
	key        domain.HostKey
	connectErr error
	priv       domain.Privilege
	preflight  string
	installErr error
	closeGate  chan struct{} // when set, closing a host session waits for it
	mu         sync.Mutex
	installs   []app.InstallInput
	got        domain.Credentials
}

func (f *fakeNet) ScanHostKey(context.Context, string, int) (domain.HostKey, error) {
	return f.key, nil
}

func (f *fakeNet) Connect(_ context.Context, _ domain.Target, c domain.Credentials, known domain.KnownHost) (app.Host, error) {
	if err := known.Check(f.key); err != nil {
		return nil, err
	}
	if f.connectErr != nil {
		return nil, f.connectErr
	}
	f.mu.Lock()
	f.got = c
	f.mu.Unlock()
	return &fakeHost{f: f, c: c}, nil
}

type fakeHost struct {
	f *fakeNet
	c domain.Credentials
}

func (h *fakeHost) Privilege(context.Context) (domain.Privilege, error) { return h.f.priv, nil }
func (h *fakeHost) Preflight(context.Context) (string, error)           { return h.f.preflight, nil }
func (h *fakeHost) Close() error {
	if g := h.f.closeGate; g != nil {
		<-g
	}
	return nil
}

func (h *fakeHost) Install(_ context.Context, in app.InstallInput, line func(string)) error {
	h.f.mu.Lock()
	in.Token = bytes.Clone(in.Token)
	h.f.installs = append(h.f.installs, in)
	h.f.mu.Unlock()
	line("echo of the token: " + string(in.Token))
	line("echo of the sudo password: " + string(h.c.SudoPasswordFor()))
	if h.f.installErr != nil {
		return fmt.Errorf("%w (password %s)", h.f.installErr, h.c.SudoPasswordFor())
	}
	return nil
}

type fakeTokens struct {
	n       int
	revoked []string
}

func (f *fakeTokens) RevokeEnrollmentToken(_ context.Context, _ auth.Principal, id string) error {
	f.revoked = append(f.revoked, id)
	return nil
}

func (f *fakeTokens) IssueEnrollmentToken(context.Context, auth.Principal) (string, []byte, error) {
	f.n++
	return fmt.Sprint("tok", f.n), []byte("enroll-token-secret-" + fmt.Sprint(f.n)), nil
}

type fakeAudit struct {
	mu    sync.Mutex
	kinds []string
}

func (a *fakeAudit) Record(_ context.Context, e auditapp.Entry) error {
	if err := e.Check(); err != nil { // as strict as the real log
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.kinds = append(a.kinds, e.Kind)
	return nil
}

const preflight = `hostname=build-01
os_id=ubuntu
arch=x86_64
systemd=yes
apt=yes
github=yes
docker=
missing=git
end=ok
`

type fixture struct {
	svc    *app.Service
	store  *memStore
	net    *fakeNet
	tokens *fakeTokens
	audit  *fakeAudit
	logs   *bytes.Buffer
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	key, _ := domain.NewHostKey("ssh-ed25519", fp1)
	f := &fixture{store: newStore(), tokens: &fakeTokens{}, audit: &fakeAudit{}, logs: &bytes.Buffer{},
		net: &fakeNet{key: key, priv: domain.PrivSudoPassword, preflight: preflight}}
	var n int
	var mu sync.Mutex
	f.svc = &app.Service{KnownHosts: f.store, Jobs: f.store, Net: f.net, Tokens: f.tokens, Audit: f.audit,
		Server: "https://cp.example.com", Version: "1.4.0", Installer: []byte("#!/bin/sh\n"),
		Now: time.Now, NewID: func() string { mu.Lock(); defer mu.Unlock(); n++; return fmt.Sprint("job", n) },
		Logger: slog.New(slog.NewTextHandler(&syncWriter{w: f.logs}, nil))}
	return f
}

type syncWriter struct {
	mu sync.Mutex
	w  *bytes.Buffer
}

func (s *syncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}

func (f *fixture) confirmKey(t *testing.T) {
	t.Helper()
	if _, err := f.svc.ConfirmHostKey(t.Context(), owner, "203.0.113.7", 22, f.net.key); err != nil {
		t.Fatal(err)
	}
}

func creds(t *testing.T) domain.Credentials {
	t.Helper()
	c, err := domain.NewCredentials(domain.AuthPassword, "login-pw-secret", "", "", "sudo-pw-secret")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func target(t *testing.T) domain.Target {
	t.Helper()
	tg, err := domain.NewTarget("203.0.113.7", 22, "deploy")
	if err != nil {
		t.Fatal(err)
	}
	return tg
}

func waitStatus(t *testing.T, svc *app.Service, id string, want domain.Status) domain.Job {
	t.Helper()
	ch, stop := svc.Subscribe(id)
	defer stop()
	for {
		j, err := svc.Job(t.Context(), owner, id)
		if err != nil {
			t.Fatal(err)
		}
		if j.Status == want {
			return j
		}
		if j.Status.Final() {
			t.Fatalf("job ended %s (%s: %s), want %s", j.Status, j.ErrorCode, j.Error, want)
		}
		select {
		case <-ch:
		case <-time.After(5 * time.Second):
			t.Fatalf("job stuck in %s, want %s", j.Status, want)
		}
	}
}

func TestHostKeyMustBeConfirmedFirst(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	sk, err := f.svc.ScanHostKey(t.Context(), owner, "203.0.113.7", 0)
	if err != nil || sk.Match() != "new" || sk.Key.Fingerprint != fp1 || sk.Port != 22 {
		t.Fatalf("scan = %+v, %v", sk, err)
	}
	if _, err := f.svc.Start(t.Context(), owner, target(t), creds(t)); !errors.Is(err, domain.ErrHostKeyUnknown) {
		t.Fatalf("start before confirmation: %v", err)
	}
	other, _ := domain.NewHostKey("ssh-ed25519", fp2)
	if _, err := f.svc.ConfirmHostKey(t.Context(), owner, "203.0.113.7", 22, other); !errors.Is(err, domain.ErrHostKeyMismatch) {
		t.Fatalf("confirming a fingerprint the server does not present: %v", err)
	}
	f.confirmKey(t)
	if sk, _ := f.svc.ScanHostKey(t.Context(), owner, "203.0.113.7", 22); sk.Match() != "match" {
		t.Fatalf("after confirmation: %s", sk.Match())
	}
	if _, err := f.svc.ScanHostKey(t.Context(), auth.Principal{UserID: "u2"}, "203.0.113.7", 22); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("non-owner scan: %v", err)
	}
}

// Acceptance 1: a host key different from the confirmed one is refused, never replaced.
func TestHostKeyMismatchFailsTheJob(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.confirmKey(t)
	f.net.key, _ = domain.NewHostKey("ssh-ed25519", fp2) // the server's key changed (or someone is in between)
	if sk, _ := f.svc.ScanHostKey(t.Context(), owner, "203.0.113.7", 22); sk.Match() != "mismatch" {
		t.Fatalf("scan: %s", sk.Match())
	}
	if _, err := f.svc.ConfirmHostKey(t.Context(), owner, "203.0.113.7", 22, f.net.key); !errors.Is(err, domain.ErrHostKeyMismatch) {
		t.Fatalf("re-confirming a changed key: %v", err)
	}
	j, err := f.svc.Start(t.Context(), owner, target(t), creds(t))
	if err != nil {
		t.Fatal(err)
	}
	j = waitFinal(t, f.svc, j.ID)
	if j.Status != domain.StatusFailed || j.ErrorCode != domain.FailHostKey {
		t.Fatalf("job = %s %s", j.Status, j.ErrorCode)
	}
	if err := f.svc.ForgetHostKey(t.Context(), owner, "203.0.113.7", 22); err != nil {
		t.Fatal(err)
	}
	f.confirmKey(t) // after forgetting, the new key can be confirmed
}

func waitFinal(t *testing.T, svc *app.Service, id string) domain.Job {
	t.Helper()
	ch, stop := svc.Subscribe(id)
	defer stop()
	for {
		j, err := svc.Job(t.Context(), owner, id)
		if err != nil {
			t.Fatal(err)
		}
		if j.Status.Final() {
			return j
		}
		select {
		case <-ch:
		case <-time.After(5 * time.Second):
			t.Fatalf("job stuck in %s", j.Status)
		}
	}
}

// all is the Owner's consent to everything a plan may ask for.
var all = domain.Consent{Dangerous: true, DockerAccess: true}

// Acceptance 3 (app level): credentials and the enrollment token never reach the store, the logs or the audit
// log, even when the server echoes them back.
func TestProvisioningKeepsSecretsOutOfStoreAndLogs(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.confirmKey(t)
	j, err := f.svc.Start(t.Context(), owner, target(t), creds(t))
	if err != nil {
		t.Fatal(err)
	}
	j = waitStatus(t, f.svc, j.ID, domain.StatusAwaiting)
	if j.Preflight == nil || j.Plan == nil || !j.Plan.Dangerous() || j.Privilege != domain.PrivSudoPassword {
		t.Fatalf("awaiting job = %+v", j)
	}
	if _, err := f.svc.Confirm(t.Context(), owner, j.ID, domain.Consent{DockerAccess: true}); !errors.Is(err, domain.ErrDangerousNotOK) {
		t.Fatalf("confirm without dangerous: %v", err)
	}
	if _, err := f.svc.Confirm(t.Context(), owner, j.ID, domain.Consent{Dangerous: true}); !errors.Is(err, domain.ErrDockerAccessNotOK) {
		t.Fatalf("confirm without the access to Docker: %v", err)
	}
	if _, err := f.svc.Confirm(t.Context(), owner, j.ID, all); err != nil {
		t.Fatal(err)
	}
	j = waitFinal(t, f.svc, j.ID)
	f.svc.Wait()
	if j.Status != domain.StatusSucceeded || j.TokenID != "tok1" || len(j.Log) != 2 {
		t.Fatalf("job = %s %s %q", j.Status, j.Error, j.Log)
	}
	in := f.net.installs[0]
	if !in.DockerAccess || in.Packages != "git docker.io" || in.Version != "v1.4.0" || in.Server != "https://cp.example.com" || string(in.Token) != "enroll-token-secret-1" {
		t.Fatalf("install input = %+v", in)
	}
	f.net.mu.Lock()
	wiped := len(f.net.got.Secrets()) == 0 || strings.Trim(string(f.net.got.Password), "\x00") == ""
	f.net.mu.Unlock()
	if !wiped {
		t.Fatal("credentials not wiped after the job")
	}
	scan := f.store.dump.String() + f.logs.String() + strings.Join(f.audit.kinds, " ")
	for _, s := range []string{"login-pw-secret", "sudo-pw-secret", "enroll-token-secret"} {
		if strings.Contains(scan, s) {
			t.Fatalf("secret %q stored or logged", s)
		}
	}
	if got := strings.Join(f.audit.kinds, ","); got != "provisioning.host_key_confirmed,provisioning.started,provisioning.confirmed,provisioning.succeeded" {
		t.Fatalf("audit = %s", got)
	}
}

func TestFailedInstallIsScrubbedToo(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.confirmKey(t)
	f.net.installErr = errors.New("apt failed")
	j, _ := f.svc.Start(t.Context(), owner, target(t), creds(t))
	waitStatus(t, f.svc, j.ID, domain.StatusAwaiting)
	if _, err := f.svc.Confirm(t.Context(), owner, j.ID, all); err != nil {
		t.Fatal(err)
	}
	j = waitFinal(t, f.svc, j.ID)
	f.svc.Wait()
	if j.ErrorCode != domain.FailInstall || strings.Contains(j.Error, "sudo-pw-secret") || !strings.Contains(j.Error, "apt failed") {
		t.Fatalf("job = %s %q", j.ErrorCode, j.Error)
	}
	// The token handed to a server whose install failed is revoked (review finding, KIN-210).
	if len(f.tokens.revoked) != 1 || f.tokens.revoked[0] != j.TokenID {
		t.Fatalf("revoked = %v, token %s", f.tokens.revoked, j.TokenID)
	}
}

// Acceptance 4 (plan level): a server that already runs an enrolled agent gets no second registration.
func TestReprovisioningDoesNotEnrollAgain(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.confirmKey(t)
	f.net.preflight = strings.Replace(preflight, "docker=", "docker=27.5.1\nagent_installed=yes\nagent_ci_workloads=yes\nagent_docker_access=yes\nagent_enrolled=yes", 1)
	f.net.preflight = strings.Replace(f.net.preflight, "missing=git\n", "", 1)
	j, _ := f.svc.Start(t.Context(), owner, target(t), creds(t))
	waitStatus(t, f.svc, j.ID, domain.StatusAwaiting)
	if _, err := f.svc.Confirm(t.Context(), owner, j.ID, domain.Consent{}); err != nil {
		t.Fatal(err) // nothing dangerous left to confirm
	}
	j = waitFinal(t, f.svc, j.ID)
	f.svc.Wait()
	if j.Status != domain.StatusSucceeded || j.TokenID != "" || f.tokens.n != 0 {
		t.Fatalf("job = %s token %q issued %d", j.Status, j.TokenID, f.tokens.n)
	}
	if in := f.net.installs[0]; in.DockerAccess || in.Token != nil || in.Packages != "" {
		t.Fatalf("install input = %+v", in)
	}
}

func TestCancelExpireBusyAndRecover(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.confirmKey(t)
	f.svc.MaxRunning = 1
	f.svc.ConfirmTTL = 50 * time.Millisecond
	j, err := f.svc.Start(t.Context(), owner, target(t), creds(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Start(t.Context(), owner, target(t), creds(t)); !errors.Is(err, domain.ErrBusy) {
		t.Fatalf("second job: %v", err)
	}
	f.svc.MaxRunning = 5
	if _, err := f.svc.Start(t.Context(), owner, target(t), creds(t)); !errors.Is(err, domain.ErrBusy) {
		t.Fatalf("second job for the same server: %v", err)
	}
	if j = waitFinal(t, f.svc, j.ID); j.ErrorCode != domain.FailExpired {
		t.Fatalf("unconfirmed job = %s %s", j.Status, j.ErrorCode)
	}
	f.svc.Wait()

	f.svc.ConfirmTTL = time.Hour
	j, err = waitStart(t, f.svc)
	if err != nil {
		t.Fatal(err)
	}
	waitStatus(t, f.svc, j.ID, domain.StatusAwaiting)
	if j, err = f.svc.Cancel(t.Context(), owner, j.ID); err != nil || j.Status != domain.StatusCancelled {
		t.Fatalf("cancel: %v %s", err, j.Status)
	}
	if _, err := f.svc.Confirm(t.Context(), owner, j.ID, all); !errors.Is(err, domain.ErrJobState) {
		t.Fatalf("confirm after cancel: %v", err)
	}

	tg := target(t)
	stale := domain.NewJob("stale", tg, domain.AuthKey, "u1", time.Now())
	_ = f.store.SaveJob(t.Context(), stale)
	if err := f.svc.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got, _ := f.store.Job(t.Context(), "stale"); got.ErrorCode != domain.FailInterrupted {
		t.Fatalf("recovered = %s %s", got.Status, got.ErrorCode)
	}
}

// waitStart retries Start until the previous job has released its slot.
func waitStart(t *testing.T, svc *app.Service) (domain.Job, error) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		j, err := svc.Start(t.Context(), owner, target(t), creds(t))
		if !errors.Is(err, domain.ErrBusy) || time.Now().After(deadline) {
			return j, err
		}
		time.Sleep(5 * time.Millisecond) //nolint:forbidigo // polling with a deadline for the slot release
	}
}

func TestOwnerOnlyAndPublicURL(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.confirmKey(t)
	if _, err := f.svc.Start(t.Context(), auth.Principal{UserID: "u2"}, target(t), creds(t)); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("non-owner start: %v", err)
	}
	f.svc.Server = ""
	if _, err := f.svc.Start(t.Context(), owner, target(t), creds(t)); !errors.Is(err, domain.ErrNoServerURL) {
		t.Fatalf("no public URL: %v", err)
	}
}

func confirmedUnattended(f *fixture) {
	f.net.preflight = strings.Replace(preflight, "docker=", "docker=27.5.1\nagent_installed=yes\nagent_ci_workloads=yes\nagent_docker_access=yes\nagent_enrolled=yes", 1)
	f.net.preflight = strings.Replace(f.net.preflight, "missing=git\n", "", 1)
}

// KIN-522: the final status becomes visible at the very moment the target is free, never before: the run goroutine
// closes the host session first, then saves the status and frees the target together.
func TestFinalStatusVisibleOnlyWhenTargetFree(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.confirmKey(t)
	confirmedUnattended(f)
	gate := make(chan struct{})
	f.net.closeGate = gate
	j, err := f.svc.Start(t.Context(), owner, target(t), creds(t))
	if err != nil {
		t.Fatal(err)
	}
	waitStatus(t, f.svc, j.ID, domain.StatusAwaiting)
	if _, err := f.svc.Confirm(t.Context(), owner, j.ID, domain.Consent{}); err != nil {
		t.Fatal(err)
	}
	// the session is still open: the job must not report a final status, and the target stays busy
	if got, _ := f.svc.Job(t.Context(), owner, j.ID); got.Status.Final() {
		t.Fatalf("final status %s while the host session is open", got.Status)
	}
	if _, err := f.svc.Start(t.Context(), owner, target(t), creds(t)); !errors.Is(err, domain.ErrBusy) {
		t.Fatalf("start while the first job holds the host: %v", err)
	}
	close(gate)
	waitFinal(t, f.svc, j.ID)
	j2, err := f.svc.Start(t.Context(), owner, target(t), creds(t)) // at once, no retry loop
	if err != nil {
		t.Fatalf("start right after the final status: %v", err)
	}
	if _, err := f.svc.Cancel(t.Context(), owner, j2.ID); err != nil {
		t.Fatal(err)
	}
	f.svc.Wait()
}

// KIN-522: Cancel only signals; the target stays held until the job's goroutine has closed its host session.
func TestCancelThenImmediateStartIsBusyUntilGoroutineEnds(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.confirmKey(t)
	gate := make(chan struct{})
	f.net.closeGate = gate
	j, err := f.svc.Start(t.Context(), owner, target(t), creds(t))
	if err != nil {
		t.Fatal(err)
	}
	waitStatus(t, f.svc, j.ID, domain.StatusAwaiting)
	if _, err := f.svc.Cancel(t.Context(), owner, j.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Start(t.Context(), owner, target(t), creds(t)); !errors.Is(err, domain.ErrBusy) {
		t.Fatalf("start while the cancelled job still holds its session: %v", err)
	}
	close(gate)
	f.svc.Wait()
	j2, err := f.svc.Start(t.Context(), owner, target(t), creds(t))
	if err != nil {
		t.Fatalf("start after the goroutine ended: %v", err)
	}
	if _, err := f.svc.Cancel(t.Context(), owner, j2.ID); err != nil {
		t.Fatal(err)
	}
	f.svc.Wait()
}

// KIN-522: when the final status cannot be saved, the store keeps the non-final one and the slot is freed only by
// the goroutine's clean-up, exactly once.
func TestSaveJobFailureKeepsSlotUntilCleanup(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.confirmKey(t)
	confirmedUnattended(f)
	f.svc.MaxRunning = 1
	j, err := f.svc.Start(t.Context(), owner, target(t), creds(t))
	if err != nil {
		t.Fatal(err)
	}
	waitStatus(t, f.svc, j.ID, domain.StatusAwaiting)
	f.store.mu.Lock()
	f.store.failFinal = true
	f.store.mu.Unlock()
	if _, err := f.svc.Confirm(t.Context(), owner, j.ID, domain.Consent{}); err != nil {
		t.Fatal(err)
	}
	f.svc.Wait()
	f.store.mu.Lock()
	f.store.failFinal = false
	got := f.store.jobs[j.ID]
	f.store.mu.Unlock()
	if got.Status.Final() {
		t.Fatalf("store holds %s although saving the final status failed", got.Status)
	}
	j2, err := f.svc.Start(t.Context(), owner, target(t), creds(t)) // the single slot was released exactly once
	if err != nil {
		t.Fatalf("start after the clean-up: %v", err)
	}
	if _, err := f.svc.Cancel(t.Context(), owner, j2.ID); err != nil {
		t.Fatal(err)
	}
	f.svc.Wait()
}

type jobStore = app.Jobs // app.Jobs has a method named Jobs: embed it under another name

// firstCreate holds the first CreateJob until release, then answers it with err.
type firstCreate struct {
	jobStore
	once             sync.Once
	entered, release chan struct{}
	err              error
}

func (f *firstCreate) CreateJob(ctx context.Context, j domain.Job) error {
	first := false
	f.once.Do(func() { first = true })
	if first {
		close(f.entered)
		<-f.release
		if f.err != nil {
			return f.err
		}
	}
	return f.jobStore.CreateJob(ctx, j)
}

// KIN-635: the server is held from the moment a start is accepted, so a second start (a double click) cannot run a
// second installer on it; a start whose job cannot be recorded gives the server back.
func TestOneJobPerServerFromTheMomentItStarts(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.confirmKey(t)
	gate := &firstCreate{jobStore: f.svc.Jobs, entered: make(chan struct{}), release: make(chan struct{}),
		err: errors.New("database is locked")}
	f.svc.Jobs = gate
	tg, c := target(t), creds(t)
	failed := make(chan error, 1)
	go func() {
		_, err := f.svc.Start(t.Context(), owner, tg, c)
		failed <- err
	}()
	<-gate.entered
	_, err := f.svc.Start(t.Context(), owner, target(t), creds(t))
	close(gate.release)
	if !errors.Is(err, domain.ErrBusy) {
		t.Fatalf("second start while the first records its job: %v", err)
	}
	if err := <-failed; err == nil {
		t.Fatal("first start: no error")
	}
	j, err := f.svc.Start(t.Context(), owner, target(t), creds(t))
	if err != nil {
		t.Fatalf("start after the failed one: %v", err)
	}
	if _, err := f.svc.Cancel(t.Context(), owner, j.ID); err != nil {
		t.Fatal(err)
	}
	f.svc.Wait()
}
