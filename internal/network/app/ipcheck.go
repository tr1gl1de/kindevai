package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/network/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/protocol"
)

// The egress address check of a runner (KIN-289, KB KIN-A-22): the Owner confirms the public IPv4 its AI CLIs leave
// from, or explicitly skips the check; until then a new runner gets no AI work. The address is the runner's effective
// expected IPv4, so it lives in a network profile like any other. The runner enforces the check and reports what it
// measured; the Control Plane judges that report itself and never lets a report change a decision.

// KindRunnerCheckChanged: the Owner confirmed a runner's address, set or lifted its skip.
const KindRunnerCheckChanged = "network.runner_check_changed"

// EgressStatusFresh is how long a reported measurement says something about the runner's egress (three reports).
const EgressStatusFresh = 15 * time.Minute

// States of CheckView.
const (
	CheckPassed  = "passed"
	CheckFailed  = "failed"
	CheckUnknown = "unknown" // nothing measured lately
)

// EgressStatuses keeps the last runner.egress.status of every runner in memory: the observed addresses are neither
// stored nor logged, and a runner reports again on every connect.
type EgressStatuses struct {
	mu   sync.Mutex
	last map[string]egressReport
}

type egressReport struct {
	status protocol.EgressStatus
	at     time.Time
	state  string // the last state told to the Alert Center
}

func (e *EgressStatuses) get(runnerID string) (egressReport, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	r, ok := e.last[runnerID]
	return r, ok
}

// put records the report and returns the state told to the Alert Center before.
func (e *EgressStatuses) put(runnerID string, r egressReport) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.last == nil {
		e.last = map[string]egressReport{}
	}
	was := e.last[runnerID].state
	e.last[runnerID] = r
	return was
}

func (e *EgressStatuses) forget(runnerID string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if r, ok := e.last[runnerID]; ok {
		r.state = ""
		e.last[runnerID] = r
	}
}

// CheckRoute is one measured way out with its verdict ("" passed).
type CheckRoute struct {
	protocol.EgressRoute
	Verdict string
}

// CheckView is a runner's egress address check as the Owner sees it.
type CheckView struct {
	RunnerID  string
	Mode      domain.CheckMode
	DecidedAt time.Time
	// Supported: the runner's agent implements the check; without it the runner can only be skipped.
	Supported    bool
	Strict       bool // strict egress: the address is the one behind the profile's proxy
	ExpectedIPv4 string
	ExpectedIPv6 string
	State        string
	Code         string
	Routes       []CheckRoute
	CheckedAt    *time.Time
}

// expected is the runner's own effective address lists.
func expected(e domain.Effective) (v4, v6 string) {
	if e.Enforcement == domain.EnforcementStrict {
		return e.ExpectedIPv4, e.ExpectedIPv6
	}
	first := func(l []string) string {
		if len(l) == 0 {
			return ""
		}
		return l[0]
	}
	return first(e.RequireIPv4), first(e.RequireIPv6)
}

func (s *Service) checkView(st state, r RunnerRef) CheckView {
	c := st.check(r.ID)
	e := st.resolve(r.ID, "", "")
	v := CheckView{RunnerID: r.ID, Mode: c.Mode, DecidedAt: c.DecidedAt, Supported: r.EgressCheck,
		Strict: e.Enforcement == domain.EnforcementStrict, State: CheckUnknown, Routes: []CheckRoute{}}
	v.ExpectedIPv4, v.ExpectedIPv6 = expected(e)
	rep, ok := s.egress().get(r.ID)
	if !ok {
		return v
	}
	at := rep.at
	v.CheckedAt = &at
	want := protocol.NetworkProfile{}
	if v.ExpectedIPv4 != "" {
		want.RequireIPv4 = []string{v.ExpectedIPv4}
	}
	if v.ExpectedIPv6 != "" {
		want.RequireIPv6 = []string{v.ExpectedIPv6}
	}
	for _, rt := range rep.status.Routes {
		x := CheckRoute{EgressRoute: rt, Verdict: protocol.EgressVerdict(want, rt)}
		v.Routes = append(v.Routes, x)
		if v.Code == "" {
			v.Code = x.Verdict
		}
	}
	if len(v.Routes) == 0 || s.Now().Sub(rep.at) > EgressStatusFresh {
		v.Code = ""
		return v
	}
	if v.State = CheckPassed; v.Code != "" {
		v.State = CheckFailed
	}
	return v
}

func (s *Service) egress() *EgressStatuses {
	s.egressOnce.Do(func() {
		if s.Egress == nil {
			s.Egress = &EgressStatuses{}
		}
	})
	return s.Egress
}

// RunnerChecks lists the check of every approved or disabled runner.
func (s *Service) RunnerChecks(ctx context.Context, a auth.Principal) ([]CheckView, error) {
	if err := owner(a); err != nil {
		return nil, err
	}
	rs, err := s.Runners.Runners(ctx)
	if err != nil {
		return nil, err
	}
	st, err := s.load(ctx)
	if err != nil {
		return nil, err
	}
	out := []CheckView{}
	for _, r := range rs {
		if r.Active {
			out = append(out, s.checkView(st, r))
		}
	}
	return out, nil
}

// CheckRequest is the Owner's decision. IPv4 and IPv6 are the addresses to confirm with CheckOn (IPv4 "" keeps the
// runner's current expected addresses).
type CheckRequest struct {
	Mode string
	IPv4 string
	IPv6 string
}

// SetRunnerCheck records the Owner's decision for a runner and re-delivers the configuration. steppedUp says that the
// Owner's identity was confirmed for this very action; without it setting or lifting the skip returns
// domain.ErrStepUpRequired.
func (s *Service) SetRunnerCheck(ctx context.Context, a auth.Principal, runnerID string, req CheckRequest, steppedUp bool) (CheckView, error) {
	if err := owner(a); err != nil {
		return CheckView{}, err
	}
	mode, err := domain.NewCheckMode(req.Mode)
	if err != nil {
		return CheckView{}, err
	}
	v4, err := domain.ExpectedIPs("ipv4", req.IPv4, true)
	if err != nil {
		return CheckView{}, err
	}
	v6, err := domain.ExpectedIPs("ipv6", req.IPv6, false)
	if err != nil {
		return CheckView{}, err
	}
	var view CheckView
	err = s.Tx.InTx(ctx, func(ctx context.Context) error {
		r, err := s.Runners.Runner(ctx, runnerID)
		if err != nil {
			return err
		}
		if !r.Active {
			return &domain.ValidationError{Field: "runnerId", Code: "runner_inactive"}
		}
		st, err := s.load(ctx)
		if err != nil {
			return err
		}
		was := st.check(r.ID).Mode
		if domain.NeedsStepUp(was, mode) && !steppedUp {
			return domain.ErrStepUpRequired
		}
		details := map[string]string{"runner": r.ID, "mode": string(mode), "previousMode": string(was)}
		if mode == domain.CheckOn {
			if !r.EgressCheck { // an older agent would not enforce it: never pretend
				return &protocol.UnsupportedCommandError{RunnerID: r.ID, Kind: protocol.CommandEgressCheck}
			}
			if err := s.confirmAddress(ctx, a, st, r, v4, v6); err != nil {
				return err
			}
		}
		c := domain.RunnerCheck{RunnerID: r.ID, Mode: mode, DecidedBy: a.UserID, DecidedAt: s.Now().UTC()}
		if err := s.Repo.SetRunnerCheck(ctx, c); err != nil {
			return err
		}
		if st, err = s.load(ctx); err != nil {
			return err
		}
		view = s.checkView(st, r)
		if mode == domain.CheckOn {
			details["expectedIpv4"], details["expectedIpv6"] = view.ExpectedIPv4, view.ExpectedIPv6
		} else if err := s.egressIPAlert(ctx, r.ID, CheckPassed, ""); err != nil { // nothing is checked any more
			return err
		}
		if err := s.Audit.Record(ctx, auditapp.Entry{Actor: auditapp.UserActor(a), Kind: KindRunnerCheckChanged,
			Subject: "runner:" + r.ID, Details: details}); err != nil {
			return err
		}
		return s.pushAll(ctx)
	})
	if err == nil {
		s.egress().forget(runnerID) // the next report is told to the Alert Center under the new decision
	}
	return view, err
}

// confirmAddress makes v4 (and v6) the runner's expected addresses: in the profile assigned to the runner alone, or in
// a new one when it has none.
func (s *Service) confirmAddress(ctx context.Context, a auth.Principal, st state, r RunnerRef, v4, v6 string) error {
	e := st.resolve(r.ID, "", "")
	have4, have6 := expected(e)
	if v4 == "" {
		if have4 == "" {
			return &domain.ValidationError{Field: "ipv4", Code: "required"}
		}
		return nil
	}
	if v4 == have4 && v6 == have6 {
		return nil
	}
	if e.StrictFrom == domain.LevelSystem {
		return domain.ErrAddressLocked
	}
	now := s.Now().UTC()
	if own := st.at(domain.LevelRunner, r.ID); own != nil {
		used := 0
		for _, id := range st.assigned {
			if id == own.ID {
				used++
			}
		}
		if used > 1 {
			return domain.ErrProfileShared
		}
		own.ExpectedIPv4, own.ExpectedIPv6, own.UpdatedAt = v4, v6, now
		if err := s.Repo.SaveProfile(ctx, *own); err != nil {
			return err
		}
		return s.Audit.Record(ctx, auditapp.Entry{Actor: auditapp.UserActor(a), Kind: KindProfileUpdated,
			Subject: "network_profile:" + own.ID, Details: profileDetails(*own, false)})
	}
	id := s.NewID()
	p, err := domain.NewProfile(id, domain.ProfileInput{Name: runnerProfileName(st, r, id), ExpectedIPv4: v4, ExpectedIPv6: v6})
	if err != nil {
		return err
	}
	p.CreatedAt, p.UpdatedAt = now, now
	if err := s.Repo.CreateProfile(ctx, p); err != nil {
		return err
	}
	if err := s.Repo.SetAssignment(ctx, domain.Assignment{Scope: domain.Scope{Level: domain.LevelRunner, Target: r.ID},
		ProfileID: p.ID, UpdatedAt: now}); err != nil {
		return err
	}
	if err := s.Audit.Record(ctx, auditapp.Entry{Actor: auditapp.UserActor(a), Kind: KindProfileCreated,
		Subject: "network_profile:" + p.ID, Details: profileDetails(p, false)}); err != nil {
		return err
	}
	return s.Audit.Record(ctx, auditapp.Entry{Actor: auditapp.UserActor(a), Kind: KindAssigned,
		Subject: "network_scope:" + string(domain.LevelRunner) + ":" + r.ID,
		Details: map[string]string{"level": string(domain.LevelRunner), "target": r.ID, "profile": p.ID, "profileName": p.Name}})
}

// runnerProfileName is a free profile name for the runner's own address. The host name comes from the runner.
func runnerProfileName(st state, r RunnerRef, id string) string {
	host := strings.Map(func(c rune) rune {
		if c < 0x20 || c == 0x7f {
			return -1
		}
		return c
	}, r.Name)
	if rs := []rune(host); len(rs) > 48 {
		host = string(rs[:48])
	}
	name := strings.TrimSpace("IPv4 " + host)
	for _, p := range st.profiles {
		if p.Name == name {
			return name + " " + id[:min(len(id), 8)]
		}
	}
	return name
}

// RequestCheck asks the runner to measure its address now.
func (s *Service) RequestCheck(ctx context.Context, a auth.Principal, runnerID string) error {
	if err := owner(a); err != nil {
		return err
	}
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		r, err := s.Runners.Runner(ctx, runnerID)
		if err != nil {
			return err
		}
		if !r.Active {
			return &domain.ValidationError{Field: "runnerId", Code: "runner_inactive"}
		}
		if !r.EgressCheck {
			return &protocol.UnsupportedCommandError{RunnerID: r.ID, Kind: protocol.CommandEgressCheck}
		}
		return s.Commands.Send(ctx, r.ID, "egress-check/"+s.NewID(), protocol.CommandEgressCheck, struct{}{})
	})
}

// RecordEgress keeps a validated runner.egress.status of the authenticated runnerID and tells the Alert Center when the
// check began to fail or passes again. A runner that does not apply the Owner's decision gets its configuration again.
func (s *Service) RecordEgress(ctx context.Context, runnerID string, status protocol.EgressStatus) error {
	rep := egressReport{status: status, at: s.Now()}
	was := s.egress().put(runnerID, rep)
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		r, err := s.Runners.Runner(ctx, runnerID)
		if err != nil || !r.Active {
			return err
		}
		st, err := s.load(ctx)
		if err != nil {
			return err
		}
		mode := st.check(r.ID).Mode
		if mode == domain.CheckOn && status.Check != protocol.IPCheckOn {
			rev, err := s.Repo.Revision(ctx)
			if err != nil {
				return err
			}
			return s.pushAs(ctx, st, r, rev, configCommandID(rev)+"/egress")
		}
		if mode != domain.CheckOn {
			return nil
		}
		v := s.checkView(st, r)
		if v.State == CheckUnknown {
			return nil
		}
		if v.State != was {
			if err := s.egressIPAlert(ctx, r.ID, v.State, v.Code); err != nil {
				return err
			}
		}
		rep.state = v.State
		s.egress().put(runnerID, rep)
		return nil
	})
}

// egressIPAlert raises or resolves the runner's egress alert (one per runner, shared with Test Network and held
// steps). It names the code, never an address.
func (s *Service) egressIPAlert(ctx context.Context, runnerID, state, code string) error {
	if s.Outbox == nil {
		return nil
	}
	topic, body := TopicEgressCheckPassed, map[string]string{"runnerId": runnerID}
	if state == CheckFailed {
		topic, body["code"] = TopicEgressCheckFailed, code
	}
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	if err := s.Outbox.Enqueue(ctx, messaging.Message{Adapter: AdapterAlerts, Topic: topic,
		Key: "egress-ip/" + runnerID + "/" + s.NewID(), Payload: b,
		OrderingKey: "runner/" + runnerID + "/egress"}); err != nil { // as egressAlert's (KIN-635)
		return fmt.Errorf("enqueueing %s: %w", topic, err)
	}
	return nil
}

// AIGate is what the check means for giving a runner AI work: Blocked runners get none; Failing ones rank last (the
// runner itself refuses to start a CLI, and the step waits for the network).
type AIGate struct {
	Blocked bool
	Failing bool
}

// AIGates returns the gate of every runner for the scheduler (no principal). A runner without a decision is blocked,
// and so is one whose agent does not implement a check the Owner turned on, or has not reported that it applies it.
func (s *Service) AIGates(ctx context.Context) (func(runnerID string, supported bool) AIGate, error) {
	st, err := s.load(ctx)
	if err != nil {
		return nil, err
	}
	return func(runnerID string, supported bool) AIGate {
		switch mode := st.check(runnerID).Mode; {
		case mode.Skips():
			return AIGate{}
		case mode != domain.CheckOn || !supported:
			return AIGate{Blocked: true}
		}
		// It reports on every connect, so after a restart of the Control Plane this takes seconds.
		if rep, ok := s.egress().get(runnerID); !ok || rep.status.Check != protocol.IPCheckOn {
			return AIGate{Blocked: true}
		}
		return AIGate{Failing: s.checkView(st, RunnerRef{ID: runnerID}).State != CheckPassed}
	}, nil
}

// ipCheck is the decision on the wire.
func ipCheck(m domain.CheckMode) string {
	switch {
	case m.Skips():
		return protocol.IPCheckSkip
	case m == domain.CheckOn:
		return protocol.IPCheckOn
	}
	return protocol.IPCheckUndecided
}
