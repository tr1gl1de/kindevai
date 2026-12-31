package domain

import (
	"regexp"
	"time"
)

// A failed SDK install. A step that needs go, node or npm is placed on a runner that can install it; the runner
// installs it before the AI CLI starts. When that fails the attempt ends without having run anything, with a fixed
// code. Trying again on the same runner would fail the same way, so the step waits for the Owner: WAITING(runner)
// with a detail that names the runner, the SDK and the code and says what to do. The step's cancelled attempt
// remembers the failure, so the scheduler does not count that runner's installable tools for the step until the
// runner reports its tools again (SDKRetryDelay after the failure at the earliest).
//
// Every text here is built from fields the application layer checked against the platform's closed lists: nothing a
// runner, a task or a repository wrote reaches it.

// SDKFailure is one failed install: on which runner, which SDK ("go", "node"), the version it was to be ("" when
// none was chosen yet), the fixed failure code and when the attempt ended.
type SDKFailure struct {
	RunnerID string
	SDK      string
	Version  string
	Code     string
	At       time.Time
}

// SDKRetryDelay is the least time between a failed install on a runner and the next attempt of the step that counts
// the runner's installable tools again; it also needs a capability report of the runner newer than the failure.
const SDKRetryDelay = 10 * time.Minute

const (
	sdkAttemptPrefix = "sdk install failed: "
	sdkWaitPrefix    = ownerActionMark + "runner "
)

var (
	sdkNameRe    = `[a-z][a-z0-9]{0,15}`
	sdkVersionRe = `(?: ([0-9]{1,5}\.[0-9]{1,5}\.[0-9]{1,5}))?`
	sdkCodeRe    = `[a-z][a-z_]{0,31}`
	sdkAttemptRe = regexp.MustCompile(`^` + sdkAttemptPrefix + `(` + sdkNameRe + `)` + sdkVersionRe + `: (` + sdkCodeRe + `)$`)
	sdkWaitRe    = regexp.MustCompile(`^` + sdkWaitPrefix + `([A-Za-z0-9][A-Za-z0-9._-]{0,127}) could not install (` +
		sdkNameRe + `)` + sdkVersionRe + ` \((` + sdkCodeRe + `)\): `)
)

func (f SDKFailure) what() string {
	if f.Version != "" {
		return f.SDK + " " + f.Version
	}
	return f.SDK
}

// AttemptError is the error of the attempt the failed install ended: "sdk install failed: go 1.24.0: verification".
func (f SDKFailure) AttemptError() string { return sdkAttemptPrefix + f.what() + ": " + f.Code }

// Detail is the WAITING(runner) detail of the step, and the reason of its BLOCKED task: who could not install what,
// the code, and what the Owner does about it.
func (f SDKFailure) Detail() string {
	return sdkWaitPrefix + f.RunnerID + " could not install " + f.what() + " (" + f.Code + "): " + SDKInstallAction(f.Code) +
		" The step goes on by itself once the runner reports its tools again."
}

// SDKFailureFrom reads the failure back from a reason written with Detail (At is not part of it).
func SDKFailureFrom(r Reason) (SDKFailure, bool) {
	if r.Code != WaitRunner {
		return SDKFailure{}, false
	}
	m := sdkWaitRe.FindStringSubmatch(r.Detail)
	if m == nil {
		return SDKFailure{}, false
	}
	return SDKFailure{RunnerID: m[1], SDK: m[2], Version: m[3], Code: m[4]}, true
}

// SDKInstallAction is what the Owner does about a failure code (the protocol's fixed codes; any other reads as
// internal).
func SDKInstallAction(code string) string {
	switch code {
	case "disabled":
		return "the automatic install is turned off on this runner (its --sdk-install flag, or it runs as root); install the SDK on the runner's machine or turn the install on, then restart the runner."
	case "platform":
		return "there is no official build of it for the runner's system; install the SDK on the runner's machine by hand, then restart the runner."
	case "version":
		return "the version the repository asks for is outside what the platform installs or is not published; install that version on the runner's machine by hand or change the version in the repository, then restart the runner."
	case "source":
		return "the download left the official hosts (a redirect or a proxy that rewrites addresses); check the runner's proxy and network profile, then restart the runner."
	case "network_profile":
		return "the runner's network profile cannot be applied to the download (a strict profile needs its proxy); fix the profile on the runner's page, then restart the runner."
	case "proxy":
		return "the proxy of the runner's network profile refused or failed; fix the proxy, then restart the runner."
	case "download":
		return "the official source could not be reached; check the runner's network (and that its network profile allows the SDK's official host), then restart the runner."
	case "verification":
		return "the downloaded archive did not match its official checksum or signature and was discarded; check the runner's network and proxy for tampering, then restart the runner."
	case "package":
		return "the downloaded archive is not what the SDK looks like and was discarded; check the runner's network and proxy, then restart the runner."
	case "no_space":
		return "the runner's disk is full; free space on the runner's machine, then restart the runner."
	case "directory":
		return "the runner cannot write its SDK directory or the directory is not private to it; fix the owner and permissions of the runner's data directory, then restart the runner."
	case "does_not_run":
		return "the installed SDK does not start on the runner's machine; install the SDK on the runner's machine by hand, then restart the runner."
	case "interrupted":
		return "the install was interrupted (the runner stopped); restart the runner."
	case "timeout":
		return "the download took too long; check the runner's network, then restart the runner."
	}
	return "the runner's log has the details; fix what it names or install the SDK on the runner's machine by hand, then restart the runner."
}

// SDKFailures are the step's attempts that ended in a failed SDK install, oldest first.
func (s *Step) SDKFailures() []SDKFailure {
	var out []SDKFailure
	for _, a := range s.Attempts {
		m := sdkAttemptRe.FindStringSubmatch(a.Error)
		if a.State != AttemptCancelled || m == nil || a.FinishedAt == nil {
			continue
		}
		out = append(out, SDKFailure{RunnerID: a.RunnerID, SDK: m[1], Version: m[2], Code: m[3], At: *a.FinishedAt})
	}
	return out
}

// Holds reports whether the failure still keeps its runner from installing for the step: until the runner reported
// its tools after the failure and SDKRetryDelay passed since.
func (f SDKFailure) Holds(c RunnerCandidate, now time.Time) bool {
	return c.ID == f.RunnerID && (!c.CapabilitiesAt.After(f.At) || now.Before(f.At.Add(SDKRetryDelay)))
}

// WithoutFailedInstalls is the candidates as placement sees them for the step: a runner whose install failed for the
// step counts only with the tools it has while the failure Holds. held is the newest failure that changed a
// candidate (nil: none): what the step waits for when nothing else can take it.
func (s *Step) WithoutFailedInstalls(cands []RunnerCandidate, now time.Time) (out []RunnerCandidate, held *SDKFailure) {
	fs := s.SDKFailures()
	if len(fs) == 0 {
		return cands, nil
	}
	out = make([]RunnerCandidate, len(cands))
	for i, c := range cands {
		out[i] = c
		for j := range fs {
			if f := fs[j]; len(c.Installable) > 0 && f.Holds(c, now) {
				out[i] = c.WithoutInstall()
				if held == nil || f.At.After(held.At) {
					held = &fs[j]
				}
			}
		}
	}
	return out, held
}

// HoldForSDKInstall parks a CLAIMED or RUNNING step whose runner could not install an SDK it needs: the attempt is
// cancelled (it ran nothing and uses no retry budget) with the failure as its error, the claim is released and the
// step WAITs for a runner; SDKFailures keeps the scheduler from sending it straight back.
func (e *Execution) HoldForSDKInstall(stepID, runnerID string, fence int64, f SDKFailure, now time.Time) error {
	return e.hold(stepID, runnerID, fence, f.AttemptError(), WaitRunner, now)
}
