package app

import (
	"context"
	"errors"
	"sync"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

// The step tools of an attempt (KB KIN-A-15, KIN-A-18). A step that needs go, node or npm no longer waits for a
// runner that has it on its service's PATH: before an AI CLI starts the executor asks the SDKs port for what the
// runner found on the machine and, for the capabilities the step names, for the SDKs it installs by itself. The
// CLI gets their directories on its PATH (after its own), execution.started says which SDK of the runner's data
// directory the attempt runs with, and a failed install ends the attempt with protocol.FailureSDKInstall and a
// fixed code: the CLI never starts, the step waits for the Owner instead of using its retry budget.
//
// The assignment only names capabilities and the project's on/off (untrusted names: the provider knows a closed
// list); the checkout only chooses a version inside the provider's range. No URL, command or path comes from either.

// MaxCapabilities bounds the capabilities taken from an assignment.
const MaxCapabilities = 32

// SDKRequest asks for the step tools of one attempt.
type SDKRequest struct {
	Project, Task, Step string
	Fence               int64
	// Agent is the AI CLI the attempt runs (its network profile decides whether it runs in the sandbox).
	Agent string
	// Dir is the attempt's checkout, whose version files choose an SDK's version ("": none).
	Dir string
	// Capabilities are the tools the step needs, as the Control Plane names them.
	Capabilities []string
	// Forbidden: the project's Owner turned installing off.
	Forbidden bool
	// Installing is called (maybe more than once, from the calling goroutine or another) when something is being
	// downloaded or the official index asked: the executor then reports the preparation.
	Installing func()
}

// SDKError is a failed install: the SDK, the version it was to be (when chosen) and a code of
// protocol.SDKInstallCodes. Err is for the runner's log only.
type SDKError struct {
	SDK, Version, Code string
	Err                error
}

func (e *SDKError) Error() string {
	msg := "sdk install failed: " + e.SDK + ": " + e.Code
	if e.Err != nil {
		msg += ": " + e.Err.Error()
	}
	return msg
}

// Unwrap returns the details.
func (e *SDKError) Unwrap() error { return e.Err }

// SDKs gives attempts their step tools (the runner's wiring of sdkfind and sdkinstall).
type SDKs interface {
	// Provide returns what the attempt runs with and release, to call once the attempt ended (until then the SDKs
	// it uses are not removed; nil: nothing to release). It installs a missing SDK of the request's capabilities
	// first; that may take minutes and stops with ctx.
	Provide(ctx context.Context, r SDKRequest) (set domain.SDKSet, release func(), fail *SDKError)
}

// needsSDKs reports an attempt whose step tools may have to be installed before it starts: prepared in the
// background, like a workspace.
func (x *Executor) needsSDKs(a domain.Assignment) bool {
	return x.SDKs != nil && a.CLI() && !a.Publish() && len(a.Capabilities) > 0
}

// provideSDKs asks for the attempt's step tools and puts them into a (Assignment.SDK); workdir is its checkout. A
// failed install returns the attempt's failure. While something is installed the preparation is reported in the
// phase sdk, which renews the claim's lease as a workspace preparation does.
func (x *Executor) provideSDKs(ctx context.Context, r *run, a *domain.Assignment, workdir string) *protocol.Failure {
	if x.SDKs == nil || !a.CLI() || a.Publish() {
		return nil
	}
	var (
		mu       sync.Mutex
		progress *preparing
		over     bool
	)
	set, release, fail := x.SDKs.Provide(ctx, SDKRequest{Project: a.Project, Task: a.Task, Step: a.Step, Fence: a.Fence,
		Agent: a.Adapter, Dir: workdir, Capabilities: a.Capabilities, Forbidden: a.SDKForbidden,
		Installing: func() {
			mu.Lock()
			defer mu.Unlock()
			if progress == nil && !over {
				progress = x.startProgressIn(r, protocol.PreparingSDK)
			}
		}})
	mu.Lock()
	over = true
	if progress != nil {
		progress.end()
	}
	mu.Unlock()
	if fail != nil {
		if release != nil {
			release()
		}
		code := fail.Code
		if errors.Is(context.Cause(ctx), errPrepareTimeout) {
			code = protocol.SDKErrTimeout
		}
		x.logger().Error("installing the step's SDK", "step", a.Step, "fence", a.Fence, "sdk", fail.SDK, "code", code, "err", fail.Err)
		f := protocol.SDKInstallFailure(protocol.SDKFailure{SDK: fail.SDK, Version: fail.Version, Code: code})
		return &f
	}
	r.sdkMu.Lock()
	r.sdkRelease = release
	r.sdkMu.Unlock()
	a.SDK = set
	return nil
}

// releaseSDKs lets go of the SDKs the attempt held: once it ended, or when it never started.
func (r *run) releaseSDKs() {
	r.sdkMu.Lock()
	release := r.sdkRelease
	r.sdkRelease = nil
	r.sdkMu.Unlock()
	if release != nil {
		release()
	}
}

// sdkReport is Started.SDKs of the attempt.
func sdkReport(set domain.SDKSet) []protocol.SDKInstalled {
	var out []protocol.SDKInstalled
	for _, s := range set.Installed {
		if len(out) == protocol.MaxSDKReports {
			break
		}
		out = append(out, protocol.SDKInstalled{SDK: s.SDK, Version: s.Version, Source: s.Source, SHA256: s.SHA256, Reused: s.Reused})
	}
	return out
}
