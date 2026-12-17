package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

// Agent artifacts (KIN-132, KB KIN-A-29): a writing CLI attempt with an upload token gets an outbox in its state
// directory; agent-exec collects it after the CLI, and before the attempt's end is reported the runner uploads what
// was collected (retrying while the attempt is current) and puts the manifest into the end's agent report. A
// restarted runner goes on from the journal record (the token and the progress are kept there).

// Outputs is the outbox port (the outputs adapter's Returner).
type Outputs interface {
	OutputLimits() domain.OutputLimits
	// Over reports why the outbox is over its on-disk cap ("" when it is not).
	Over(outbox string) string
	// Return uploads the files collected in dir after the res.Handled already handled, calling save after each; it
	// returns early (not Done) only when ctx ends.
	Return(ctx context.Context, dir, token string, res domain.OutputsResult, save func(domain.OutputsResult)) domain.OutputsResult
	// TrackerActions reads the tracker actions file collected into dir (KIN-478): nil and "" when there is none, nil and
	// why when it could not be read safely.
	TrackerActions(dir string) ([]byte, string)
	// DecisionRequest reads the decision request collected into dir (KIN-480), like TrackerActions.
	DecisionRequest(dir string) ([]byte, string)
}

// DefaultReturnTimeout bounds returning an attempt's files (its end is reported after them).
const DefaultReturnTimeout = 20 * time.Minute

// LostStopped: the uploads were cancelled or ran out of time.
const LostStopped = "the uploads were stopped (the attempt was cancelled, or they took too long)"

func (x *Executor) returnTimeout() time.Duration {
	if x.ReturnTimeout > 0 {
		return x.ReturnTimeout
	}
	return DefaultReturnTimeout
}

// guardOutbox stops the attempt once its outbox is over its on-disk cap (fail-closed, with the reason as the
// attempt's notice), measured every QuotaEvery while it runs.
func (x *Executor) guardOutbox(r *run) {
	if x.Outputs == nil || r.outbox == "" {
		return
	}
	every, life := x.quotaEvery(), x.lifetime()
	x.wg.Go(func() {
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-r.done:
				return
			case <-life.Done():
				return
			case <-t.C:
			}
			why := x.Outputs.Over(r.outbox)
			if why == "" {
				continue
			}
			x.mu.Lock()
			if !x.closed.Load() && !ended(r) && r.cancelled == "" {
				k := r.key()
				x.logger().Warn("outbox over its cap; stopping the attempt", "step", k.step, "fence", k.fence, "reason", why)
				x.terminate(r, why)
			}
			x.mu.Unlock()
			return
		}
	})
}

// returnOutputs returns the attempt's collected files (when it has an outbox) and records the result on the run;
// false when the runner stopped meanwhile (nothing is reported then).
func (x *Executor) returnOutputs(r *run) bool {
	if x.Outputs == nil || r.outbox == "" {
		return true
	}
	r.recMu.Lock()
	token, prev := r.rec.OutputsToken, r.rec.Outputs
	r.recMu.Unlock()
	res := domain.OutputsResult{}
	if prev != nil {
		res = *prev
	}
	k := r.key()
	save := func(o domain.OutputsResult) {
		if err := r.save(x.Journal, func(rec *domain.Record) { rec.Outputs = &o }); err != nil {
			x.logger().Warn("recording the outputs' progress", "step", k.step, "fence", k.fence, "err", err)
		}
	}
	dir := filepath.Join(filepath.Dir(r.outbox), domain.CollectedDir)
	// A cancel (or the bound on the whole phase) stops the uploads; the runner stopping leaves them to the next one.
	ctx, cancel := context.WithTimeout(x.lifetime(), x.returnTimeout())
	defer cancel()
	x.mu.Lock()
	stopped := r.cancelled != ""
	r.stopReturn = cancel
	x.mu.Unlock()
	if !stopped {
		res = x.Outputs.Return(ctx, dir, token, res, save)
	}
	x.mu.Lock()
	r.stopReturn = nil
	x.mu.Unlock()
	if x.closed.Load() {
		return false
	}
	if !res.Done {
		res.Lost, res.Done = LostStopped, true
		save(res)
	}
	r.outputs = &res
	if res.Lost == "" { // KIN-478: only from an outbox that was collected and returned
		x.readTrackerActions(r, dir)
		x.readDecisionRequest(r, dir)
	}
	if line := outputsLine(res); line != "" {
		if _, err := io.WriteString(x.guard(r.stream.Output("stderr")), r.mask(line)+"\n"); err != nil {
			x.logger().Warn("sending the outputs summary", "step", k.step, "err", err)
		}
	}
	return true
}

// readTrackerActions reads the agent's tracker actions file (KIN-478) from the collected directory dir and keeps it on
// the run when it passes the Control Plane's report-level bounds, masked like the attempt's output; any other file is
// ignored with a warning in the attempt's output. The file never chooses the attempt's scope: the Control Plane checks
// every action against the step as it knows it.
func (x *Executor) readTrackerActions(r *run, dir string) {
	raw, why := x.Outputs.TrackerActions(dir)
	if raw == nil && why == "" {
		return
	}
	var out json.RawMessage
	if why == "" {
		if out, why = domain.CheckTrackerActions(raw); why == "" {
			out, why = domain.MaskTrackerActions(out, r.mask)
		}
	}
	if why == "" {
		r.trackerActions = out
		return
	}
	k := r.key()
	x.logger().Warn("the agent's tracker actions file is ignored", "step", k.step, "fence", k.fence, "reason", why)
	if _, err := io.WriteString(x.guard(r.stream.Output("stderr")), "[tracker actions] ignored: "+why+"\n"); err != nil {
		x.logger().Warn("sending the tracker actions warning", "step", k.step, "err", err)
	}
}

// readDecisionRequest reads the agent's decision request (KIN-480) from the collected directory dir and keeps it on the
// run when it passes the Control Plane's report-level bounds, masked string by string like the attempt's output; any
// other file is ignored with a warning in the attempt's output. The request never chooses what is paused: the Control
// Plane pauses the step it knows and checks the question and options itself.
func (x *Executor) readDecisionRequest(r *run, dir string) {
	raw, why := x.Outputs.DecisionRequest(dir)
	if raw == nil && why == "" {
		return
	}
	var out json.RawMessage
	if why == "" {
		if out, why = domain.CheckDecisionRequest(raw); why == "" {
			out, why = domain.MaskDecisionRequest(out, r.mask)
		}
	}
	if why == "" {
		r.decision = out
		return
	}
	k := r.key()
	x.logger().Warn("the agent's decision request is ignored", "step", k.step, "fence", k.fence, "reason", why)
	if _, err := io.WriteString(x.guard(r.stream.Output("stderr")), "[decision request] ignored: "+why+"\n"); err != nil {
		x.logger().Warn("sending the decision request warning", "step", k.step, "err", err)
	}
}

// outputsLine summarises the result in the attempt's output.
func outputsLine(res domain.OutputsResult) string {
	var parts []string
	for _, o := range res.Returned {
		parts = append(parts, "returned "+o.Name)
	}
	for _, s := range res.Skipped {
		parts = append(parts, fmt.Sprintf("skipped %s: %s", s.Name, s.Reason))
	}
	if res.MoreSkipped > 0 {
		parts = append(parts, fmt.Sprintf("%d more skipped", res.MoreSkipped))
	}
	if res.Lost != "" {
		parts = append(parts, "not returned: "+res.Lost)
	}
	if len(parts) == 0 {
		return ""
	}
	return "[outputs] " + strings.Join(parts, "; ")
}

// outputsReport is the result as the end's agent report carries it (nil without one).
func outputsReport(res *domain.OutputsResult) *protocol.OutputsReport {
	if res == nil {
		return nil
	}
	rep := &protocol.OutputsReport{MoreSkipped: res.MoreSkipped, Lost: res.Lost}
	for _, o := range res.Returned {
		rep.Returned = append(rep.Returned, protocol.ReturnedOutput{ID: o.ID, Name: o.Name, Size: o.Size, SHA256: o.SHA256})
	}
	for _, s := range res.Skipped {
		if len(rep.Skipped) == protocol.MaxOutputSkips {
			rep.MoreSkipped++
			continue
		}
		rep.Skipped = append(rep.Skipped, protocol.SkippedOutput{Name: s.Name, Reason: s.Reason})
	}
	return rep
}
