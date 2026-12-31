package app

import (
	"context"
	"fmt"
	"slices"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// SDKs a runner installs by itself (protocol/sdk.go, KB KIN-A-15, KIN-A-18). A step that needs go, node or npm is
// placed on a runner that can install it, unless the project's Owner turned that off; the assignment carries the
// step's capabilities and the project's policy, the runner installs what is missing before the AI CLI starts. What
// was installed is audited and told in the task's chat; a failed install holds the step for the Owner with a fixed
// code and what to do, instead of trying again.
//
// The Control Plane sends capability names and on/off only, and takes back names of the protocol's closed lists, a
// strict version and a checksum: a task's text, a repository's files or a CLI's output choose none of it.

// SDKPolicy is the project's setting "runners install a missing SDK" (the projects context), asked in the
// scheduler's transaction.
type SDKPolicy interface {
	SDKInstallAllowed(ctx context.Context, projectID string) (bool, error)
}

// Audit event kinds of an SDK install.
const (
	KindSDKInstalled     = "runner.sdk_installed"
	KindSDKInstallFailed = "runner.sdk_install_failed"
)

// sdkInstallAllowed asks the project's setting; without one configured the install is allowed (the default).
func (s *Service) sdkInstallAllowed(ctx context.Context, projectID string) (bool, error) {
	if s.SDKInstall == nil {
		return true, nil
	}
	ok, err := s.SDKInstall.SDKInstallAllowed(ctx, projectID)
	if err != nil {
		return false, fmt.Errorf("sdk install setting of project %s: %w", projectID, err)
	}
	return ok, nil
}

// installable is the project's candidates as placement counts them: with the install off only the tools a runner
// has count, so a step that needs another waits as it did before runners installed anything.
func installable(cands []Candidate, allowed bool) []Candidate {
	if allowed {
		return cands
	}
	out := make([]Candidate, len(cands))
	for i, c := range cands {
		out[i] = c.WithoutInstall()
	}
	return out
}

// sdkPolicy is Assign.SDKInstall for the project's setting.
func sdkPolicy(allowed bool) string {
	if allowed {
		return protocol.SDKInstallOn
	}
	return protocol.SDKInstallOff
}

// SDKInstalled is one SDK an attempt runs with, as its runner reported it (protocol.SDKInstalled, validated).
type SDKInstalled struct {
	SDK     string
	Version string
	Source  string
	SHA256  string
	Reused  bool // installed for an earlier attempt: nothing was downloaded now
}

// checkedSDKs keeps the reports that name an SDK of the closed list with a strict version, its official source and
// a checksum, one per SDK; anything else a runner sent is dropped, never stored or shown.
func checkedSDKs(in []SDKInstalled) []SDKInstalled {
	var out []SDKInstalled
	for _, x := range in {
		r := protocol.SDKInstalled{SDK: x.SDK, Version: x.Version, Source: x.Source, SHA256: x.SHA256, Reused: x.Reused}
		if r.Validate() != nil || slices.ContainsFunc(out, func(o SDKInstalled) bool { return o.SDK == x.SDK }) ||
			len(out) == protocol.MaxSDKReports {
			continue
		}
		out = append(out, x)
	}
	return out
}

// RecordSDKInstalls takes what the runner installed for the attempt it holds (execution.started): every SDK it
// downloaded now is audited (what, which version, from where, its checksum, for which task and step, on which runner)
// and told in the task's chat. One reused from an earlier attempt was audited then. An attempt the runner does not
// hold is domain.ErrStaleFence.
func (s *Service) RecordSDKInstalls(ctx context.Context, stepID, runnerID string, fence int64, sdks []SDKInstalled) error {
	sdks = slices.DeleteFunc(checkedSDKs(sdks), func(x SDKInstalled) bool { return x.Reused })
	if len(sdks) == 0 {
		return nil
	}
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		e, err := s.Repo.ExecutionByStep(ctx, stepID)
		if err != nil {
			return err
		}
		st := e.Step(stepID)
		if st == nil || !st.Holds(runnerID, fence) {
			return fmt.Errorf("sdk report of step %s by runner %s: %w", stepID, runnerID, domain.ErrStaleFence)
		}
		t, err := s.Repo.Task(ctx, e.TaskID)
		if err != nil {
			return err
		}
		for _, x := range sdks {
			details := map[string]string{"sdk": x.SDK, "version": x.Version, "source": x.Source, "sha256": x.SHA256,
				"runner": runnerID, "step": st.Key}
			if err := s.record(ctx, auditapp.Entry{Actor: auditapp.Runner(runnerID, runnerID), Kind: KindSDKInstalled,
				ProjectID: t.ProjectID, Subject: "task:" + t.ID, Details: withTask(details, t.ID)}); err != nil {
				return err
			}
			text := fmt.Sprintf("Runner %s installed %s %s from %s (sha256 %s) for step %s.", runnerID, x.SDK, x.Version, x.Source,
				x.SHA256, st.Key)
			if err := s.sdkNotice(ctx, t, domain.NoticeSDKInstalled, details, text); err != nil {
				return err
			}
		}
		return nil
	})
}

// withTask is the audit entry's details: the chat notice's, and the task they are about.
func withTask(details map[string]string, taskID string) map[string]string {
	out := map[string]string{"task": taskID}
	for k, v := range details {
		out[k] = v
	}
	return out
}

// sdkNotice tells the task's chat about an SDK install (the UI words it from the code and the details; text is the
// plain rendering).
func (s *Service) sdkNotice(ctx context.Context, t domain.Task, notice string, details map[string]string, text string) error {
	if s.Discussion == nil {
		return nil
	}
	m := domain.NewTaskNotice(s.NewID(), t.ID, t.PlanRevision, notice, details, s.now())
	m.Text = text
	return s.Discussion.CreateMessage(ctx, &m)
}

// SDKInstallFailure is a failed install as the runner reported it (protocol.SDKFailure).
type SDKInstallFailure struct {
	SDK     string
	Version string
	Code    string
}

// checked maps what the runner sent onto the closed lists: an unknown code reads as internal, a version that is not
// strict is dropped, and an SDK outside the list is reported as none ("") with the code internal.
func (f SDKInstallFailure) checked() SDKInstallFailure {
	n := protocol.SDKFailure{SDK: f.SDK, Version: f.Version, Code: f.Code}.Normalized()
	if n.Validate() != nil {
		return SDKInstallFailure{Code: protocol.SDKErrInternal}
	}
	return SDKInstallFailure{SDK: n.SDK, Version: n.Version, Code: n.Code}
}

// unknownSDK stands for the SDK of a failure that named none of the list.
const unknownSDK = "sdk"

// HoldStepForSDKInstall parks a step whose runner could not install an SDK it needs: the CLI never started, so the
// attempt uses no retry budget; the step WAITs for a runner and the scheduler does not count that runner's
// installable tools for it again until the runner reports its tools anew (domain.SDKFailure.Holds), so there is no
// retry loop. Another runner that has the tool, or can install it, takes the step; otherwise the task is
// BLOCKED(runner) with the code and what the Owner does (domain.SDKFailure.Detail). The failure is audited and told in
// the task's chat. at ends the attempt's agent time.
func (s *Service) HoldStepForSDKInstall(ctx context.Context, stepID, runnerID string, fence int64, f SDKInstallFailure, at time.Time) error {
	f = f.checked()
	if f.SDK == "" {
		f.SDK = unknownSDK
	}
	err := s.updateExecution(ctx, stepID, func(ctx context.Context, e *domain.Execution, now time.Time) error {
		fail := domain.SDKFailure{RunnerID: runnerID, SDK: f.SDK, Version: f.Version, Code: f.Code, At: now}
		if err := e.HoldForSDKInstall(stepID, runnerID, fence, fail, now); err != nil {
			return refusedReport{err}
		}
		e.MarkWorkEnd(stepID, runnerID, fence, at, now)
		t, err := s.Repo.Task(ctx, e.TaskID)
		if err != nil {
			return err
		}
		st := e.Step(stepID)
		details := map[string]string{"sdk": f.SDK, "version": f.Version, "code": f.Code, "runner": runnerID, "step": st.Key}
		if err := s.record(ctx, auditapp.Entry{Actor: auditapp.Runner(runnerID, runnerID), Kind: KindSDKInstallFailed,
			ProjectID: t.ProjectID, Subject: "task:" + t.ID, Details: withTask(details, t.ID)}); err != nil {
			return err
		}
		return s.sdkNotice(ctx, t, domain.NoticeSDKInstallFailed, details, fail.Detail())
	})
	return s.lateWorkEnd(ctx, err, stepID, runnerID, fence, at)
}

// sdkBlocked is the wait reason of a step nothing can take because a runner's install failed for it: the failure
// instead of "no runner has the tool", which would send the Owner to install by hand what the platform tried to.
// cands are the project's runners as they are without the failure's hold: a tool the step lacks on them too (docker,
// python3) stays named beside the failure, and a reason the hold did not cause is kept as it is.
func sdkBlocked(reason domain.Reason, held *domain.SDKFailure, cands []Candidate) domain.Reason {
	if held == nil || reason.Code != domain.WaitRunner {
		return reason
	}
	tools, pinned := domain.ToolsMissingFrom(reason)
	if len(tools) == 0 {
		if reason.Detail == DetailNoRunner {
			return domain.Reason{Code: domain.WaitRunner, Detail: held.Detail()} // the held runner had every tool
		}
		return reason // it waits for something else (a busy or offline runner, the egress check)
	}
	if pinned != "" {
		cands = slices.DeleteFunc(slices.Clone(cands), func(c Candidate) bool { return c.ID != pinned })
	}
	other := domain.MissingTools(cands, tools)
	if len(other) == len(tools) {
		return reason // the step lacked every one of them before the failure too
	}
	return domain.Reason{Code: domain.WaitRunner, Detail: held.DetailWith(other)}
}
