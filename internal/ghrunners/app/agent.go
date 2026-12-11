package app

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/ghrunners/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/protocol"
)

// Agent messages (runner.workloads.status, runner.workloads.logs, workloads.token.request, workloads.labels.request).
// nodeID always comes from the authenticated session: an agent can only report and ask for its own runners.

// suspendDecisions and resumeDecisions are the governor's automatic decisions that are audited.
var (
	suspendDecisions = []string{protocol.DecisionSuspend, protocol.DecisionDrain, protocol.DecisionForceStop}
	resumeDecisions  = []string{protocol.DecisionStart, protocol.DecisionResume}
)

// healthy actual states end a runner's suspended/problem alert.
var healthy = []string{protocol.ActualIdle, protocol.ActualBusy}

// maxDecisions bounds a decisions listing.
const maxDecisions = 200

// DecisionRetention is how long governor decisions are kept (KIN-A-31 §6).
const DecisionRetention = 30 * 24 * time.Hour

// Status records a validated runner.workloads.status of nodeID: the runners' actual states (only from a report of
// the newest generation the agent reported: an older one is stale), the governor's decisions (once each), the
// results of operations (releasing their locks) and the removal of runners the agent no longer has.
func (s *Service) Status(ctx context.Context, nodeID string, st protocol.WorkloadsStatus) error {
	// One status of a node at a time: the decision budget and the last-audited state are read in the transaction
	// and written after it commits.
	unlock := s.lockNode(nodeID)
	defer unlock()
	var lost, removed []string
	var out decisionOutcome
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		lost, removed = nil, nil
		now := s.Now()
		n, err := s.Repo.Node(ctx, nodeID)
		if err != nil {
			return err
		}
		// A report older than one already taken is stale; one newer than the Control Plane ever sent is bogus (a
		// confused or compromised agent, or a restored database): neither may move the runners' state.
		stale := st.Generation < n.ReportedGeneration || st.Generation > n.Generation
		if st.Generation > n.Generation {
			s.logger().Warn("ignoring a workloads status of a generation never sent", "node", nodeID,
				"reported", st.Generation, "sent", n.Generation)
		}
		if !stale {
			if st.Refused != "" && st.Refused != n.Refused {
				if err := s.Audit.Record(ctx, auditapp.Entry{Actor: auditapp.System(), Kind: KindWorkloadsRefused,
					Subject: nodeSubject(nodeID), Details: map[string]string{"reason": st.Refused}}); err != nil {
					return err
				}
			}
			n.ReportedGeneration, n.Refused, n.StatusAt = st.Generation, st.Refused, &now
			n.ReportForeign(st.ForeignContainers, now)
			if err := s.Repo.SaveNode(ctx, n); err != nil {
				return err
			}
		}
		rs, err := s.Repo.Runners(ctx, nodeID)
		if err != nil {
			return err
		}
		byID := map[string]*domain.Runner{}
		for i := range rs {
			byID[rs[i].ID] = &rs[i]
		}
		dirty := map[string]bool{}
		if !stale {
			reported := map[string]bool{}
			for _, x := range st.Runners {
				reported[x.ID] = true
				r := byID[x.ID]
				if r == nil {
					continue
				}
				if lostReport(x) {
					lost = append(lost, x.ID)
				}
				// A registration the sync found lost is cleared by the next generation: a report that predates it
				// must not bring the old id back.
				if r.Registration == domain.RegistrationLost && st.Generation < n.Generation {
					x.GitHubRunnerID = 0
				}
				if err := s.report(ctx, r, x, now); err != nil {
					return err
				}
				dirty[r.ID] = true
			}
			for _, r := range rs {
				if r.Removed() && r.RemovedGeneration > 0 && st.Generation >= r.RemovedGeneration && !reported[r.ID] {
					if err := s.gone(ctx, r); err != nil {
						return err
					}
					delete(byID, r.ID)
					delete(dirty, r.ID)
					removed = append(removed, r.ID)
				}
			}
		}
		for _, a := range st.Actions {
			r := byID[a.RunnerID]
			if r == nil || !r.Finish(a.ActionID) {
				continue
			}
			dirty[r.ID] = true
			if a.Result != protocol.ActionDone {
				if err := s.Audit.Record(ctx, auditapp.Entry{Actor: auditapp.System(), Kind: KindActionFailed,
					Subject: subject(r.ID), Details: map[string]string{"action": a.ActionID, "result": a.Result,
						"code": a.Code, "detail": a.Detail, "name": r.Name}}); err != nil {
					return err
				}
			}
		}
		for id := range dirty {
			if err := s.Repo.SaveRunner(ctx, *byID[id]); err != nil {
				return err
			}
		}
		out, err = s.decisions(ctx, nodeID, byID, st.Decisions, now)
		return err
	})
	if err != nil {
		return err
	}
	s.commitDecisions(nodeID, out, removed)
	s.reregisterAll(ctx, lost)
	return nil
}

func (s *Service) report(ctx context.Context, r *domain.Runner, x protocol.WorkloadRunnerStatus, now time.Time) error {
	prev := r.Status
	var changed *time.Time
	if x.ChangedAt > 0 {
		t := time.UnixMilli(x.ChangedAt).UTC()
		changed = &t
	}
	usage := ""
	if x.Usage != nil {
		b, err := json.Marshal(x.Usage)
		if err != nil {
			return err
		}
		usage = string(b)
	}
	r.Report(x.Actual, x.Reason, x.ReasonDetail, changed, usage, x.GitHubRunnerID, now)
	if prev.Actual == x.Actual && prev.Reason == x.Reason {
		return nil
	}
	// Alerts, deduplicated by key: one per runner and reason, not one per report.
	switch x.Actual {
	case protocol.ActualSuspended:
		if planned(x.Reason) {
			break // a planned stop (KIN-216): the schedule, a host shutdown/boot; no alert
		}
		if err := s.raise(ctx, *r, AlertSuspended, x.Reason); err != nil {
			return err
		}
	case protocol.ActualFailed:
		if err := s.raise(ctx, *r, AlertProblem, x.Reason); err != nil {
			return err
		}
	}
	if prev.Actual == protocol.ActualSuspended && !planned(prev.Reason) &&
		(x.Actual != protocol.ActualSuspended || prev.Reason != x.Reason) {
		if err := s.clear(ctx, *r, AlertSuspended, prev.Reason); err != nil {
			return err
		}
	}
	if slices.Contains(healthy, x.Actual) && (prev.Actual == protocol.ActualFailed || prev.Reason != "") {
		if err := s.clear(ctx, *r, AlertProblem, prev.Reason); err != nil {
			return err
		}
	}
	return nil
}

// gone deletes a runner the agent removed.
func (s *Service) gone(ctx context.Context, r domain.Runner) error {
	if err := s.Repo.DeleteRunner(ctx, r.ID); err != nil {
		return err
	}
	if err := s.deleteRegistration(ctx, r); err != nil {
		return err
	}
	s.mu.Lock()
	delete(s.logs, r.ID)
	delete(s.rereg, r.ID)
	s.mu.Unlock()
	for _, k := range []string{AlertSuspended, AlertProblem} {
		if err := s.clear(ctx, r, k, r.Status.Reason); err != nil {
			return err
		}
	}
	if r.PublicDind() { // the public-repository warning is not the runner's status reason (KIN-223)
		if err := s.clear(ctx, r, AlertProblem, ReasonPublicRepositoryDind); err != nil {
			return err
		}
	}
	return s.Audit.Record(ctx, auditapp.Entry{Actor: auditapp.System(), Kind: KindRemoved, Subject: subject(r.ID),
		Details: map[string]string{"name": r.Name, "node": r.NodeID, "repository": r.Repo.FullName}})
}

// decisionOutcome is what a status's decisions change in memory once its transaction commits.
type decisionOutcome struct {
	window  decisionWindow    // the node's window with the new decisions counted
	dropped int               // decisions over the limit
	audited map[string]string // subject key → its new last-audited class and reason
}

// decisions stores the governor decisions of nodeID once each, within the node's budget (only new decisions use
// it: a resent one costs nothing; once it is spent the rest are dropped), and audits only transitions: a runner's
// (or the node's) automatic suspension or resumption is audited when its class or reason differs from the last one
// audited for it. The outcome is applied by the caller once the transaction commits.
func (s *Service) decisions(ctx context.Context, nodeID string, own map[string]*domain.Runner, ds []protocol.GovernorDecision,
	now time.Time) (decisionOutcome, error) {
	out := decisionOutcome{window: s.decisionWindow(nodeID, now), audited: map[string]string{}}
	for _, d := range ds {
		if out.window.count >= MaxNodeDecisions {
			out.dropped++
			continue
		}
		if own[d.RunnerID] == nil {
			d.RunnerID = "" // not this node's runner: kept as a node decision, never attributed to another node's runner
		}
		fresh, err := s.Repo.RecordDecision(ctx, Decision{NodeID: nodeID, ID: d.ID, RunnerID: d.RunnerID,
			At: time.UnixMilli(d.At).UTC(), Action: d.Action, Reason: d.Reason, Detail: d.Detail, ReceivedAt: now})
		if err != nil {
			return decisionOutcome{}, err
		}
		if !fresh {
			continue
		}
		out.window.count++
		kind := ""
		switch {
		case slices.Contains(suspendDecisions, d.Action):
			kind = KindAutoSuspended
		case slices.Contains(resumeDecisions, d.Action):
			kind = KindAutoResumed
		default:
			continue
		}
		key, state := auditKey(nodeID, d.RunnerID), kind+"/"+d.Reason
		last, ok := out.audited[key]
		if !ok {
			last = s.lastAudited(key)
		}
		if last == state {
			continue
		}
		out.audited[key] = state
		sub := nodeSubject(nodeID)
		if d.RunnerID != "" {
			sub = subject(d.RunnerID)
		}
		if err := s.Audit.Record(ctx, auditapp.Entry{Actor: auditapp.System(), Kind: kind, Subject: sub,
			Details: map[string]string{"node": nodeID, "decision": d.ID, "action": d.Action, "reason": d.Reason,
				"detail": d.Detail}}); err != nil {
			return decisionOutcome{}, err
		}
	}
	return out, nil
}

// Governor decisions are limited per node (KIN-224): at most MaxNodeDecisions per DecisionWindow are stored and
// audited; the rest are dropped, counted, and warned about once per window. An honest governor decides far less
// often (cooldowns, one runner at a time); a compromised agent could otherwise send MaxStatusDecisions in every status.
const (
	MaxNodeDecisions = 30
	DecisionWindow   = time.Minute
)

type decisionWindow struct {
	start  time.Time
	count  int
	warned bool
}

// lockNode serializes the statuses of one node (an old session and a reconnect may overlap).
func (s *Service) lockNode(nodeID string) func() {
	s.mu.Lock()
	if s.statusMu == nil {
		s.statusMu = map[string]*sync.Mutex{}
	}
	m := s.statusMu[nodeID]
	if m == nil {
		m = &sync.Mutex{}
		s.statusMu[nodeID] = m
	}
	s.mu.Unlock()
	m.Lock()
	return m.Unlock
}

// decisionWindow is nodeID's current decision window at now (a new one once it has passed or the clock went back).
func (s *Service) decisionWindow(nodeID string, now time.Time) decisionWindow {
	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.decided[nodeID]
	if now.Sub(w.start) >= DecisionWindow || now.Before(w.start) {
		w = decisionWindow{start: now}
	}
	return w
}

// DroppedDecisions is how many governor decisions of nodeID were dropped over the limit since the process started.
func (s *Service) DroppedDecisions(nodeID string) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.dropped[nodeID]
}

func auditKey(nodeID, runnerID string) string { return nodeID + "/" + runnerID }

func (s *Service) lastAudited(key string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.audited[key]
}

// commitDecisions applies a committed status's decision outcome: the node's window, the dropped counter (one
// warning per window), the subjects audited, and forgets the runners the status removed. The state lives in
// memory: after a restart the budget starts afresh and the first decision of each subject is audited again (at most
// one entry).
func (s *Service) commitDecisions(nodeID string, out decisionOutcome, removed []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.decided == nil {
		s.decided, s.dropped, s.audited = map[string]decisionWindow{}, map[string]int64{}, map[string]string{}
	}
	if out.dropped > 0 {
		s.dropped[nodeID] += int64(out.dropped)
		if !out.window.warned {
			out.window.warned = true
			s.logger().Warn("dropping governor decisions over the per-node limit", "node", nodeID,
				"limit", MaxNodeDecisions, "window", DecisionWindow, "dropped", out.dropped, "droppedTotal", s.dropped[nodeID])
		}
	}
	if !out.window.start.IsZero() {
		s.decided[nodeID] = out.window
	}
	for k, v := range out.audited {
		s.audited[k] = v
	}
	for _, id := range removed {
		delete(s.audited, auditKey(nodeID, id))
	}
}

// Decisions lists a node's latest governor decisions, newest first (Owner only).
func (s *Service) Decisions(ctx context.Context, actor auth.Principal, nodeID string, limit int) ([]Decision, error) {
	if err := ownerOnly(actor); err != nil {
		return nil, err
	}
	if limit < 1 || limit > maxDecisions {
		limit = maxDecisions
	}
	return s.Repo.Decisions(ctx, nodeID, limit)
}

// RecordLogs keeps a logs answer of nodeID for a logs action the Owner asked for (others are dropped).
func (s *Service) RecordLogs(ctx context.Context, nodeID string, l protocol.WorkloadsLogs) error {
	s.mu.Lock()
	runnerID, ok := s.pending[l.ActionID]
	s.mu.Unlock()
	if !ok || runnerID != l.RunnerID {
		return nil
	}
	r, err := s.Repo.Runner(ctx, runnerID)
	if err != nil || r.NodeID != nodeID {
		return nil //nolint:nilerr // a runner gone or on another node: the answer is dropped
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.pending, l.ActionID)
	s.logs[runnerID] = LogsView{RunnerID: runnerID, ActionID: l.ActionID, Data: l.Data, Truncated: l.Truncated, At: s.Now()}
	return nil
}

// Agent requests that cost a GitHub call are limited per node: at most MaxNodeRequests per RequestWindow.
const (
	MaxNodeRequests = 30
	RequestWindow   = time.Minute
)

type requestWindow struct {
	start time.Time
	count int
}

// allowRequest counts one token or labels request of the node against its window.
func (s *Service) allowRequest(nodeID string) bool {
	now := s.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.requests == nil {
		s.requests = map[string]requestWindow{}
	}
	w := s.requests[nodeID]
	if now.Sub(w.start) >= RequestWindow || now.Before(w.start) {
		w = requestWindow{start: now}
	}
	if w.count >= MaxNodeRequests {
		return false
	}
	w.count++
	s.requests[nodeID] = w
	return true
}

// requestPayload is the outbox payload of a token or labels request: ids only, never a token.
type requestPayload struct {
	NodeID    string `json:"nodeId"`
	RunnerID  string `json:"runnerId"`
	RequestID string `json:"requestId"`
	Kind      string `json:"kind,omitempty"` // token: registration | remove
	Op        string `json:"op,omitempty"`   // labels: remove | restore
}

// TokenRequest queues the agent's just-in-time token request for the outbox worker (GitHub is never called on the
// agent's connection). A runner the node does not have is answered at once with unknown_runner.
func (s *Service) TokenRequest(ctx context.Context, nodeID string, req protocol.WorkloadsTokenRequest) error {
	answer := func(code string) error {
		return s.sendLive(ctx, nodeID, protocol.TypeWorkloadsToken, protocol.WorkloadsToken{RequestID: req.RequestID, Code: code})
	}
	r, err := s.Repo.Runner(ctx, req.RunnerID)
	switch {
	case err != nil || r.NodeID != nodeID:
		return answer(protocol.TokenCodeUnknownRunner)
	case !r.TokenAllowed(req.Kind, s.Now()):
		return answer(protocol.TokenCodeNotPermitted)
	case !s.allowRequest(nodeID):
		return answer(protocol.TokenCodeRateLimited)
	}
	return s.enqueueGitHub(ctx, TopicToken, "ghrunner-token/"+nodeID+"/"+req.RequestID,
		requestPayload{NodeID: nodeID, RunnerID: req.RunnerID, RequestID: req.RequestID, Kind: req.Kind})
}

// LabelsRequest queues the agent's labels request (drain removes the labels, restore puts the spec's back).
func (s *Service) LabelsRequest(ctx context.Context, nodeID string, req protocol.WorkloadsLabelsRequest) error {
	r, err := s.Repo.Runner(ctx, req.RunnerID)
	if err != nil || r.NodeID != nodeID {
		return s.sendLive(ctx, nodeID, protocol.TypeWorkloadsLabelsResult,
			protocol.WorkloadsLabelsResult{RequestID: req.RequestID, Code: protocol.LabelsCodeRunnerNotFound})
	}
	if !s.allowRequest(nodeID) {
		return s.sendLive(ctx, nodeID, protocol.TypeWorkloadsLabelsResult,
			protocol.WorkloadsLabelsResult{RequestID: req.RequestID, Code: protocol.LabelsCodeRateLimited})
	}
	return s.enqueueGitHub(ctx, TopicLabels, "ghrunner-labels/"+nodeID+"/"+req.RequestID,
		requestPayload{NodeID: nodeID, RunnerID: req.RunnerID, RequestID: req.RequestID, Op: req.Op})
}

// planned: a suspension the Owner planned (the schedule) or the host's own shutdown and boot sequence (KIN-216).
func planned(reason string) bool {
	return reason == protocol.ReasonSchedule || reason == protocol.ReasonHostShutdown
}
