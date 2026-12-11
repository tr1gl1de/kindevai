package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/workloads/domain"
)

// reasonError carries the state reason of a failed operation.
type reasonError struct {
	reason string
	err    error
}

func (e *reasonError) Error() string { return e.err.Error() }
func (e *reasonError) Unwrap() error { return e.err }

func withReason(reason string, err error) error {
	if err == nil {
		return nil
	}
	return &reasonError{reason: reason, err: err}
}

func reasonFrom(err error) string {
	if r, ok := errors.AsType[*reasonError](err); ok {
		return r.reason
	}
	if code(err) != "" || errors.Is(err, ErrUnavailable) {
		return reasonOf(err)
	}
	return ""
}

// wanted reports whether the runner should run, and if not, how it is reported (event and reason).
func wanted(r Runner, refused string, host Host) (bool, domain.Event, string, string) {
	switch {
	case refused != "":
		return false, domain.EvDisabled, "", "this node refuses workloads: " + refused
	case r.Spec.EffectiveDockerMode() == protocol.DockerModeHostSocket && !host.AllowHostSocket:
		return false, domain.EvDisabled, "", domain.ErrHostSocketNotAllowed.Error() // KIN-225: fail closed
	case r.Spec.Desired != protocol.DesiredEnabled:
		return false, domain.EvDisabled, protocol.ReasonManual, ""
	case r.Spec.ManualOff || r.Hold == HoldManual:
		return false, domain.EvDisabled, protocol.ReasonManual, ""
	case r.Hold == HoldBoot:
		return false, domain.EvSuspended, protocol.ReasonHostShutdown, "host booted: starts once resources allow"
	case r.Hold == HoldBootOff:
		return false, domain.EvSuspended, protocol.ReasonHostShutdown, "host booted: on_boot stay_off, start it by hand"
	case r.Hold != "":
		return false, domain.EvSuspended, r.Hold, ""
	}
	return true, "", "", ""
}

func runnerContainer(cs []Container) *Container {
	for i := range cs {
		if cs[i].Role == domain.RoleRunner {
			return &cs[i]
		}
	}
	return nil
}

func anyRunning(cs []Container) bool {
	for _, c := range cs {
		if c.Running {
			return true
		}
	}
	return false
}

// step brings one runner towards its desired state (its lock held). A failure is recorded in the runner's state
// (failed, with backoff) and returned.
func (m *Manager) step(ctx context.Context, id string) error {
	r, ok := m.get(id)
	if !ok || ctx.Err() != nil {
		return ctx.Err()
	}
	if r.RetryAt > m.now().UnixMilli() {
		return nil // backing off after a failure (removals too)
	}
	if r.Spec.Desired == protocol.DesiredRemoved {
		return m.failed(id, m.remove(ctx, id))
	}
	cs, err := m.Engine.Containers(ctx, id)
	if err != nil {
		if r.Actual.Running() {
			m.move(id, domain.EvLost, "", "docker: "+err.Error())
		}
		return err
	}
	run := runnerContainer(cs)
	want, ev, reason, why := wanted(r, m.refusal(ctx), m.host())
	if !want {
		if anyRunning(cs) {
			forced, err := m.drainStop(ctx, id, run != nil && run.Running)
			if err != nil {
				return m.failed(id, err)
			}
			if forced {
				reason = protocol.ReasonJobForceTerminated
			}
		} else if r.Actual == ev2state(ev) {
			reason, why = r.Reason, r.Detail // already there: keep why it got there
		}
		m.reach(id, ev, reason, why)
		return nil
	}
	switch {
	case run == nil:
		err = m.provision(ctx, id)
	case r.Deployed != Fingerprint(r.Spec):
		err = m.recreate(ctx, id, run.Running)
	case r.RegisteredRepo != 0 && r.RegisteredRepo != r.Spec.Repository.ID:
		err = m.reregister(ctx, id, run.Running)
	case !run.Running:
		err = m.restart(ctx, id, r, *run)
	default:
		err = m.ensure(ctx, id)
	}
	return m.failed(id, err)
}

// failed records a failed operation (nil: nothing) and returns it.
func (m *Manager) failed(id string, err error) error {
	if err == nil || errors.Is(err, context.Canceled) {
		return err
	}
	m.log().Warn("workloads: runner operation failed", "runner", id, "err", err)
	m.update(id, func(r *Runner) {
		r.Failures++
		r.RetryAt = m.now().Add(domain.FailureBackoff(r.Failures)).UnixMilli()
	})
	m.move(id, domain.EvFail, reasonFrom(err), err.Error())
	return err
}

// reach moves the runner to the state ev leads to, through stopping if it is still running.
func (m *Manager) reach(id string, ev domain.Event, reason, why string) {
	r, ok := m.get(id)
	if !ok {
		return
	}
	if _, err := domain.Next(r.Actual, ev); err != nil {
		if _, err := domain.Next(r.Actual, domain.EvStop); err == nil {
			m.move(id, domain.EvStop, reason, why)
		}
	}
	m.move(id, ev, reason, why)
}

func (m *Manager) plan(r Runner) (domain.Plan, error) {
	img, err := domain.ParseImageRef(r.Spec.Image)
	if err != nil {
		return domain.Plan{}, err
	}
	res := r.Spec.Resources
	s := domain.Spec{ID: r.Spec.ID, Image: img, Mode: r.Spec.EffectiveDockerMode(), TrustedHostSocket: r.Spec.TrustedHostSocket,
		Resources: domain.Resources{CPUMillis: res.CPUMillis, MemoryBytes: res.MemoryBytes, SwapBytes: res.SwapBytes,
			CPUWeight: res.CPUWeight},
		Cmd: domain.RunnerCmd(m.RunProgram)}
	if s.Mode == domain.ModeDind {
		if s.SidecarImage, err = domain.ParseImageRef(r.Spec.SidecarImage); err != nil {
			return domain.Plan{}, err
		}
	}
	host := m.host()
	if s.Mode == domain.ModeHostSocket && host.HostWorkRoot != "" {
		s.HostWorkDir = path.Join(host.HostWorkRoot, r.Spec.ID, "work")
	}
	h := domain.Host{Node: m.Node, CgroupParent: m.Slices.Parent(r.Spec.ID), DindSupported: host.DindSupported,
		HostSocketPath: host.HostSocketPath, HostSocketGID: host.HostSocketGID, AllowHostSocket: host.AllowHostSocket,
		DindImageRepos: host.DindImageRepos}
	return domain.NewPlan(h, s)
}

// pull pulls the runner's images once its spec plans on this node: nothing is pulled for a runner the agent
// refuses (a sidecar image outside the allowlist, host-socket without the node's opt-in; KIN-225).
func (m *Manager) pull(ctx context.Context, r Runner) error {
	if _, err := m.plan(r); err != nil {
		return err
	}
	s := r.Spec
	refs := []string{s.Image}
	if s.EffectiveDockerMode() == protocol.DockerModeDind {
		refs = append(refs, s.SidecarImage)
	}
	for _, ref := range refs {
		if err := m.Engine.Pull(ctx, ref); err != nil {
			return withReason(protocol.ReasonImagePullFailed, fmt.Errorf("pulling %s: %w", ref, err))
		}
	}
	return nil
}

// build creates the runner's slice and containers from its spec and starts them.
func (m *Manager) build(ctx context.Context, id string) error {
	r, _ := m.get(id)
	p, err := m.plan(r)
	if err != nil {
		return err
	}
	if err := m.Slices.Apply(ctx, id, domainResources(r.Spec.Resources)); err != nil {
		return err
	}
	if err := prepareHostWorkDir(p); err != nil {
		return err
	}
	if err := m.Engine.Create(ctx, p); err != nil {
		return err
	}
	if err := m.Engine.Start(ctx, p); err != nil {
		return err
	}
	m.update(id, func(x *Runner) { x.Deployed = Fingerprint(r.Spec) })
	return nil
}

func domainResources(r protocol.WorkloadResources) domain.Resources {
	return domain.Resources{CPUMillis: r.CPUMillis, MemoryBytes: r.MemoryBytes, SwapBytes: r.SwapBytes, CPUWeight: r.CPUWeight}
}

// provision deploys a runner that has no containers: pull, slice, containers, registration.
func (m *Manager) provision(ctx context.Context, id string) error {
	r, _ := m.get(id)
	m.move(id, domain.EvProvision, "", "")
	if err := m.pull(ctx, r); err != nil {
		return err
	}
	// The containers are gone, and their config volume may be too: the registration is read from the volume again
	// (adopted when it survived), never assumed from the state (a listener would wait forever for its files).
	m.update(id, func(x *Runner) { x.GitHubRunnerID = 0 })
	if err := m.build(ctx, id); err != nil {
		return err
	}
	m.move(id, domain.EvStart, "", "")
	return m.ensure(ctx, id)
}

// restart starts a runner whose containers exist but stopped. One that exited on its own while it should run is
// reported offline first and restarted after a backoff; a registration GitHub deleted is registered again.
func (m *Manager) restart(ctx context.Context, id string, r Runner, run Container) error {
	if r.Actual.Running() {
		now := m.now()
		why := fmt.Sprintf("the runner exited with code %d", run.ExitCode)
		if run.OOMKilled {
			why += " (out of memory)"
		}
		m.update(id, func(x *Runner) {
			if x.ExitedAt != 0 && now.Sub(time.UnixMilli(x.ExitedAt)) > time.Hour {
				x.Failures = 0
			}
			x.ExitedAt = now.UnixMilli()
			x.Failures++
			x.RetryAt = now.Add(domain.FailureBackoff(x.Failures - 1)).UnixMilli()
		})
		m.move(id, domain.EvLost, "", why)
		if r.GitHubRunnerID != 0 { // did GitHub delete the registration? (the listener exits then)
			if err := m.CP.Labels(ctx, id, protocol.LabelsRestore); code(err) == protocol.LabelsCodeRunnerNotFound {
				m.log().Warn("workloads: the runner's registration is gone on GitHub; registering again", "runner", id)
				return withReason(protocol.ReasonRegistrationLost, m.reregister(ctx, id, false))
			}
		}
		return nil
	}
	p, err := m.plan(r)
	if err != nil {
		return err
	}
	if err := m.Slices.Apply(ctx, id, domainResources(r.Spec.Resources)); err != nil {
		return err
	}
	if err := m.Engine.Start(ctx, p); err != nil {
		return err
	}
	_, _ = m.exec(ctx, id, domain.ReleaseCmd(), nil) // a hold left by an interrupted operation
	m.move(id, domain.EvStart, "", "")
	return m.ensure(ctx, id)
}

// exec runs a command as the runner user and fails on a non-zero exit.
func (m *Manager) exec(ctx context.Context, id string, cmd, env []string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, ExecTimeout)
	defer cancel()
	code, out, err := m.Engine.Exec(ctx, id, cmd, env, domain.RunnerUser)
	if err != nil {
		return out, err
	}
	if code != 0 {
		return out, fmt.Errorf("%s exited with code %d", cmd[0], code)
	}
	return out, nil
}

// ensure keeps a running runner registered, labelled as its spec says and its state observed (idle or busy).
func (m *Manager) ensure(ctx context.Context, id string) error {
	r, _ := m.get(id)
	if r.GitHubRunnerID == 0 {
		if gh, ok := m.registration(ctx, id); ok { // registered before the state was lost: adopt it
			m.update(id, func(x *Runner) { x.GitHubRunnerID, x.RegisteredRepo = gh, x.Spec.Repository.ID })
		} else if err := m.register(ctx, id); err != nil {
			return err
		}
		r, _ = m.get(id)
	}
	if r.Drained {
		return nil
	}
	// A failed restore is retried with backoff: the Control Plane limits token and labels requests per node.
	if (r.LabelsRemoved || !sameLabels(r.Labels, r.Spec.Labels)) && m.now().UnixMilli() >= r.LabelsRetryAt {
		err := m.CP.Labels(ctx, id, protocol.LabelsRestore)
		switch {
		case code(err) == protocol.LabelsCodeRunnerNotFound:
			m.log().Warn("workloads: the runner's registration is gone on GitHub; registering again", "runner", id)
			return withReason(protocol.ReasonRegistrationLost, m.reregister(ctx, id, true))
		case err != nil:
			m.log().Warn("workloads: labels not restored yet", "runner", id, "err", err)
			m.update(id, func(x *Runner) {
				x.LabelsFailures++
				x.LabelsRetryAt = m.now().Add(domain.FailureBackoff(x.LabelsFailures)).UnixMilli()
			})
		default:
			m.update(id, func(x *Runner) {
				x.LabelsRemoved, x.Labels = false, append([]string(nil), x.Spec.Labels...)
				x.LabelsFailures, x.LabelsRetryAt = 0, 0
			})
		}
	}
	return m.observe(ctx, id)
}

// observe sets idle or busy from the runner container's processes.
func (m *Manager) observe(ctx context.Context, id string) error {
	procs, err := m.Engine.Processes(ctx, id)
	if err != nil {
		return err
	}
	r, _ := m.get(id)
	busy := domain.JobRunning(procs)
	switch {
	case busy:
		m.move(id, domain.EvJobStarted, "", "")
	case r.Actual == domain.Busy:
		m.move(id, domain.EvJobFinished, "", "")
	default:
		m.move(id, domain.EvReady, "", "")
	}
	if r.Failures > 0 && (r.ExitedAt == 0 || m.now().Sub(time.UnixMilli(r.ExitedAt)) > 10*time.Minute) {
		m.update(id, func(x *Runner) { x.Failures, x.RetryAt = 0, 0 })
	}
	return nil
}

// registration reads the runner's GitHub id from its config volume (false: not registered).
func (m *Manager) registration(ctx context.Context, id string) (int64, bool) {
	out, err := m.exec(ctx, id, domain.ReadRunnerFileCmd(), nil)
	if err != nil {
		return 0, false
	}
	gh, err := domain.ParseRunnerFile(out)
	return gh, err == nil
}

// register registers the runner with a registration token minted just now; the token goes only into config.sh's
// environment and is dropped afterwards.
func (m *Manager) register(ctx context.Context, id string) error {
	r, _ := m.get(id)
	p, err := m.plan(r)
	if err != nil {
		return err
	}
	build := m.Register
	if build == nil {
		build = domain.RegisterCmd
	}
	cmd, err := build(domain.Registration{URL: "https://github.com/" + r.Spec.Repository.FullName, Name: r.Spec.Name,
		Labels: r.Spec.Labels, WorkDir: p.WorkDir})
	if err != nil {
		return err
	}
	// Hold the listener while config.sh writes the files (the runner command would start on a half-written set).
	if _, err := m.exec(ctx, id, domain.HoldCmd(), nil); err != nil {
		return err
	}
	tok, err := m.CP.Token(ctx, id, protocol.TokenRegistration)
	if err != nil {
		reason := reasonOf(err)
		if code(err) == protocol.TokenCodeNotPermitted && r.Spec.GitHubRunnerID != 0 {
			// The Control Plane counts the runner registered, but its registration (config volume) is gone here:
			// registration_lost makes it send reregister, which permits a new token (KIN-217).
			reason = protocol.ReasonRegistrationLost
		}
		return withReason(reason, fmt.Errorf("registration token: %w", err))
	}
	out, err := m.exec(ctx, id, cmd, domain.TokenEnv(tok.Token))
	if err != nil {
		m.log().Warn("workloads: config.sh failed", "runner", id, "output", redact(out, tok.Token))
		return fmt.Errorf("registering with GitHub: %w", err)
	}
	gh, ok := m.registration(ctx, id)
	if !ok {
		return errors.New("registering with GitHub: no .runner afterwards")
	}
	if _, err := m.exec(ctx, id, domain.ReleaseCmd(), nil); err != nil {
		return err
	}
	m.update(id, func(x *Runner) {
		x.GitHubRunnerID, x.RegisteredRepo, x.LabelsRemoved = gh, x.Spec.Repository.ID, false
		x.Labels = append([]string(nil), x.Spec.Labels...)
	})
	m.log().Info("workloads: runner registered with GitHub", "runner", id, "githubRunnerId", gh)
	return nil
}

// redact removes the token from config.sh's output and bounds it for the log.
func redact(out []byte, token string) string {
	if token != "" {
		out = bytes.ReplaceAll(out, []byte(token), []byte("[redacted]"))
	}
	s := strings.ToValidUTF8(string(out[:min(len(out), 1024)]), "")
	return s
}

// holdRestart restarts the runner container with the listener held back (it waits for the hold file to go), so
// the agent can (re-)register or unregister while no listener runs.
func (m *Manager) holdRestart(ctx context.Context, id string, running bool) error {
	r, _ := m.get(id)
	p, err := m.plan(r)
	if err != nil {
		return err
	}
	if !running {
		if err := m.Engine.Start(ctx, p); err != nil {
			return err
		}
	}
	if _, err := m.exec(ctx, id, domain.HoldCmd(), nil); err != nil {
		return err
	}
	if err := m.Engine.Stop(ctx, id, domain.StopTimeoutSec); err != nil {
		return err
	}
	return m.Engine.Start(ctx, p)
}

// reregister drops the registration and registers again (GitHub deleted it, or the repository changed).
func (m *Manager) reregister(ctx context.Context, id string, running bool) error {
	if running {
		if _, err := m.drain(ctx, id); err != nil {
			return err
		}
	}
	if err := m.holdRestart(ctx, id, running); err != nil {
		return err
	}
	m.update(id, func(x *Runner) { x.GitHubRunnerID, x.RegisteredRepo = 0, 0 })
	if err := m.register(ctx, id); err != nil { // never adopts the old files: config.sh --replace overwrites them
		return err
	}
	m.reach(id, domain.EvStart, "", "")
	return m.ensure(ctx, id)
}

// recreate replaces the containers with the spec's (op update): the new images are pulled first, so a failed pull
// leaves the runner as it was; the registration stays in the config volume, the externals volume is emptied so the
// new image fills it again.
func (m *Manager) recreate(ctx context.Context, id string, running bool) error {
	r, _ := m.get(id)
	if err := m.pull(ctx, r); err != nil {
		return err
	}
	if running {
		if _, err := m.drainStop(ctx, id, true); err != nil {
			return err
		}
	}
	m.reach(id, domain.EvUpdate, "", "")
	if err := m.Engine.Remove(ctx, id, false); err != nil {
		return err
	}
	if err := m.Engine.RemoveVolume(ctx, id, domain.VolumeExternals); err != nil {
		return err
	}
	if want, _, _, _ := wanted(r, "", m.host()); !want {
		m.update(id, func(x *Runner) { x.Deployed = "" }) // built on the next start
		return nil
	}
	if err := m.build(ctx, id); err != nil {
		return err
	}
	_, _ = m.exec(ctx, id, domain.ReleaseCmd(), nil)
	m.move(id, domain.EvStart, "", "")
	m.log().Info("workloads: runner updated", "runner", id, "image", r.Spec.Image)
	return m.ensure(ctx, id)
}

func (m *Manager) drainTimeout(r Runner) time.Duration {
	if r.Spec.DrainTimeoutSec > 0 {
		return time.Duration(r.Spec.DrainTimeoutSec) * time.Second
	}
	if m.DrainTimeout > 0 {
		return m.DrainTimeout
	}
	return DefaultDrainTimeout
}

// drain removes the runner's labels on GitHub, so it gets no new job, and waits until no job runs (no
// Runner.Worker process, IdleConfirmations polls in a row). After the drain timeout the job is killed with the
// runner (forced, reason job_force_terminated, a decision for the event log).
//
// Residual race (documented, KB KIN-A-31): GitHub may assign a job between the label removal and the last poll;
// it shows up as a Worker and is waited for, but one assigned after the last poll and before the stop's SIGTERM is
// cancelled by the listener (the runner has no native drain).
func (m *Manager) drain(ctx context.Context, id string) (forced bool, err error) {
	r, _ := m.get(id)
	m.reach(id, domain.EvDrain, r.Reason, "")
	switch err := m.CP.Labels(ctx, id, protocol.LabelsRemove); {
	case err == nil || code(err) == protocol.LabelsCodeRunnerNotFound:
		m.update(id, func(x *Runner) { x.LabelsRemoved = true })
	default:
		m.log().Warn("workloads: labels not removed; draining anyway (GitHub may still assign a job)", "runner", id,
			"err", err)
	}
	timeout := m.drainTimeout(r)
	deadline := m.now().Add(timeout)
	poll := m.DrainPoll
	if poll <= 0 {
		poll = DefaultDrainPoll
	}
	for idle := 0; ; {
		procs, err := m.Engine.Processes(ctx, id)
		if err != nil && ctx.Err() != nil {
			return false, ctx.Err()
		}
		if err != nil && !m.runnerRunning(ctx, id) {
			return false, nil // not running: nothing to wait for
		}
		if err != nil {
			// Docker did not answer: the job may still run. Not an idle poll; the deadline still applies.
			idle = 0
			m.log().Warn("workloads: cannot see the runner's processes while draining", "runner", id, "err", err)
		} else if domain.JobRunning(procs) {
			idle = 0
			m.move(id, domain.EvDrain, "", "waiting for the running job")
		} else if idle++; idle >= IdleConfirmations {
			return false, nil
		}
		if !m.now().Before(deadline) {
			break
		}
		if err := m.sleep(ctx, poll); err != nil {
			return false, err
		}
	}
	m.log().Warn("workloads: drain timed out; killing the job", "runner", id, "timeout", timeout)
	if err := m.Engine.Kill(ctx, id); err != nil {
		return true, err
	}
	m.decide(id, protocol.DecisionForceStop, protocol.ReasonJobForceTerminated, "drain timeout "+timeout.String())
	m.move(id, domain.EvStop, protocol.ReasonJobForceTerminated, "drain timeout "+timeout.String())
	return true, nil
}

// runnerRunning reports whether the runner container is confirmed running (an error counts as running).
func (m *Manager) runnerRunning(ctx context.Context, id string) bool {
	cs, err := m.Engine.Containers(ctx, id)
	if err != nil {
		return true
	}
	run := runnerContainer(cs)
	return run != nil && run.Running
}

// drainStop drains a running runner, then stops its containers; forced: the drain timed out and the job was killed.
func (m *Manager) drainStop(ctx context.Context, id string, running bool) (forced bool, err error) {
	if running {
		if forced, err = m.drain(ctx, id); err != nil {
			return forced, err
		}
	}
	if !forced {
		r, _ := m.get(id)
		m.reach(id, domain.EvStop, r.Reason, "")
	}
	return forced, m.Engine.Stop(ctx, id, domain.StopTimeoutSec)
}

// ev2state is the state a stop event settles in.
func ev2state(ev domain.Event) domain.State {
	if ev == domain.EvSuspended {
		return domain.Suspended
	}
	return domain.Disabled
}

// remove deletes the runner: drained and stopped, its GitHub registration removed with a remove token, then its
// containers, volumes, network and slice, and finally the agent's record of it.
func (m *Manager) remove(ctx context.Context, id string) error {
	r, _ := m.get(id)
	m.reach(id, domain.EvRemove, "", "")
	cs, err := m.Engine.Containers(ctx, id)
	if err != nil {
		return err
	}
	if run := runnerContainer(cs); run != nil {
		if run.Running {
			if _, err := m.drain(ctx, id); err != nil {
				return err
			}
		}
		if err := m.unregister(ctx, id, r, m.runnerRunning(ctx, id)); err != nil {
			return err
		}
	}
	m.cleanHostWorkDir(ctx, id, r)
	if err := m.Engine.Remove(ctx, id, true); err != nil {
		return err
	}
	m.removeHostWorkDir(ctx, r)
	if err := m.Slices.Remove(ctx, id); err != nil {
		return err
	}
	m.mu.Lock()
	delete(m.st.Runners, id)
	delete(m.locks, id) // the caller still holds the old lock; a recreated runner gets a new one
	delete(m.disk, id)
	if err := m.saveLocked(); err != nil {
		m.log().Error("workloads state not saved", "err", err)
	}
	m.mu.Unlock()
	m.notify()
	m.log().Info("workloads: runner removed", "runner", id)
	return nil
}

// unregister removes the GitHub registration from inside the held runner container. A registration GitHub no
// longer knows, or an unregistration that keeps failing (3 tries), does not block the removal: the Control Plane
// deletes a leftover registration through the API.
func (m *Manager) unregister(ctx context.Context, id string, r Runner, running bool) error {
	err := m.tryUnregister(ctx, id, running)
	if err == nil || errors.Is(err, context.Canceled) {
		return err
	}
	if r.UnregisterFailures+1 < MaxUnregisterTries {
		m.update(id, func(x *Runner) { x.UnregisterFailures++ })
		return err
	}
	m.log().Warn("workloads: the GitHub registration could not be removed; removing the runner anyway, the Control "+
		"Plane deletes the registration", "runner", id, "err", err)
	return nil
}

// MaxUnregisterTries: failed attempts (with backoff) before a removal leaves the registration to the Control Plane.
const MaxUnregisterTries = 3

func (m *Manager) tryUnregister(ctx context.Context, id string, running bool) error {
	if err := m.holdRestart(ctx, id, running); err != nil {
		return err
	}
	gh, ok := m.registration(ctx, id)
	if !ok {
		return nil
	}
	// The config volume is writable by the job: a .runner naming another registration than the one this agent
	// made would have config.sh remove delete another runner with a repository-wide token. Left to the Control
	// Plane, which deletes only a registration GitHub lists under this runner's name (KIN-221).
	if r, _ := m.get(id); r.GitHubRunnerID != 0 && gh != r.GitHubRunnerID {
		m.log().Warn("workloads: the runner's .runner names another GitHub runner than it registered; not removing it "+
			"from here", "runner", id, "githubRunnerId", r.GitHubRunnerID, "found", gh)
		return nil
	}
	tok, err := m.CP.Token(ctx, id, protocol.TokenRemove)
	switch c := code(err); {
	case err == nil:
	case c == protocol.TokenCodeRepoUnavailable || c == protocol.TokenCodeUnknownRunner || c == protocol.TokenCodeNotPermitted:
		m.log().Warn("workloads: the registration cannot be removed from here; left to the Control Plane", "runner", id,
			"code", c)
		return nil
	default:
		return withReason(reasonOf(err), fmt.Errorf("remove token: %w", err))
	}
	cmd := m.Unregister
	if cmd == nil {
		cmd = domain.UnregisterCmd()
	}
	if out, err := m.exec(ctx, id, cmd, domain.TokenEnv(tok.Token)); err != nil {
		m.log().Warn("workloads: config.sh remove failed", "runner", id, "output", redact(out, tok.Token))
		return fmt.Errorf("removing the GitHub registration: %w", err)
	}
	return nil
}

// perform runs one workloads.action (the runner's lock held).
func (m *Manager) perform(ctx context.Context, a protocol.WorkloadsAction) error {
	r, ok := m.get(a.RunnerID)
	if !ok {
		return &CodeError{Code: protocol.TokenCodeUnknownRunner}
	}
	id := a.RunnerID
	running := func() bool {
		cs, err := m.Engine.Containers(ctx, id)
		run := runnerContainer(cs)
		return err == nil && run != nil && run.Running
	}
	switch a.Op {
	case protocol.OpStart:
		if r.Spec.Desired != protocol.DesiredEnabled || r.Spec.ManualOff {
			return fmt.Errorf("%w: the desired state keeps the runner off", errRejected)
		}
		m.update(id, func(x *Runner) { x.Hold, x.Drained, x.Failures, x.RetryAt = "", false, 0, 0 })
		return m.step(ctx, id)
	case protocol.OpStop:
		m.update(id, func(x *Runner) { x.Hold, x.Drained = HoldManual, false })
		return m.step(ctx, id)
	case protocol.OpDrain:
		if !running() {
			return fmt.Errorf("%w: the runner is not running", errRejected)
		}
		m.update(id, func(x *Runner) { x.Drained = true })
		_, err := m.drain(ctx, id)
		return err
	case protocol.OpForceStop:
		m.update(id, func(x *Runner) { x.Hold, x.Drained = HoldManual, false })
		procs, _ := m.Engine.Processes(ctx, id)
		busy := domain.JobRunning(procs) || r.Actual == domain.Busy
		if err := m.Engine.Kill(ctx, id); err != nil {
			return err
		}
		if err := m.Engine.Stop(ctx, id, 0); err != nil {
			return err
		}
		reason := protocol.ReasonManual
		if busy {
			reason = protocol.ReasonJobForceTerminated
			m.decide(id, protocol.DecisionForceStop, protocol.ReasonJobForceTerminated, "force_stop action")
		}
		m.reach(id, domain.EvDisabled, reason, "")
		return nil
	case protocol.OpRestart:
		if running() {
			if _, err := m.drainStop(ctx, id, true); err != nil {
				return err
			}
			m.reach(id, domain.EvDisabled, protocol.ReasonManual, "restarting")
		}
		m.update(id, func(x *Runner) { x.Hold, x.Drained, x.Failures, x.RetryAt = "", false, 0, 0 })
		return m.step(ctx, id)
	case protocol.OpUpdate:
		m.update(id, func(x *Runner) { x.Deployed, x.Failures, x.RetryAt = "", 0, 0 })
		return m.step(ctx, id)
	case protocol.OpReregister:
		cs, err := m.Engine.Containers(ctx, id)
		if err != nil {
			return err
		}
		if runnerContainer(cs) == nil {
			return m.step(ctx, id) // provisioning registers
		}
		return m.reregister(ctx, id, running())
	case protocol.OpRemove:
		m.update(id, func(x *Runner) { x.Hold = HoldManual })
		return m.remove(ctx, id)
	case protocol.OpLogs:
		tail := a.TailLines
		if tail == 0 {
			tail = DefaultLogsTail
		}
		out, err := m.Engine.Logs(ctx, id, tail, protocol.MaxLogsBytes)
		if err != nil {
			return err
		}
		data := strings.ToValidUTF8(string(out), "")
		truncated := len(data) > protocol.MaxLogsBytes
		if truncated {
			data = strings.ToValidUTF8(data[len(data)-protocol.MaxLogsBytes:], "")
		}
		return m.CP.Logs(ctx, protocol.WorkloadsLogs{ActionID: a.ActionID, RunnerID: id, Data: data, Truncated: truncated})
	}
	return fmt.Errorf("%w: unknown op %q", errRejected, a.Op)
}

// shutdown stops the running runners on a host shutdown, all at once and within ShutdownGrace: the listener gets
// SIGTERM, which cancels a running job (the runner has no native drain; the job is lost, reason host_shutdown).
// The runners start again after the boot (their spec still wants them).
func (m *Manager) shutdown() {
	grace := m.ShutdownGrace
	if grace <= 0 {
		grace = DefaultShutdownGrace
	}
	ctx, cancel := context.WithTimeout(context.Background(), grace)
	defer cancel()
	m.mu.Lock()
	var ids []string
	for id, r := range m.st.Runners {
		if r.Actual.Running() {
			ids = append(ids, id)
		}
	}
	m.mu.Unlock()
	stopSec := max(1, int(grace.Seconds())-5)
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Go(func() {
			m.move(id, domain.EvStop, protocol.ReasonHostShutdown, "")
			if err := m.Engine.Stop(ctx, id, stopSec); err != nil {
				m.log().Warn("workloads: runner not stopped on shutdown", "runner", id, "err", err)
			}
			m.move(id, domain.EvSuspended, protocol.ReasonHostShutdown, "")
		})
	}
	wg.Wait()
}
