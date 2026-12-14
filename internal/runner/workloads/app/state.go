package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/workloads/domain"
)

// StateVersion is the format of State on disk.
const StateVersion = 1

// MaxActionRecords bounds the remembered action ids (idempotency window); the oldest are dropped first.
const MaxActionRecords = 512

// State is everything the manager keeps on disk: the last valid desired state and what it knows of each runner.
// It holds no secret (registration tokens never reach it; the runner's credentials stay in its config volume).
type State struct {
	Version int                      `json:"version"`
	Spec    *protocol.WorkloadsApply `json:"spec,omitempty"`
	Runners map[string]*Runner       `json:"runners"`
	Actions []ActionRecord           `json:"actions,omitempty"`
	// BootID is the host's boot id when the state was last opened: a different one means the host rebooted.
	BootID string `json:"bootId,omitempty"`
	// SettleUntil is the end of that boot's stabilization period (unix ms; 0 none): no boot start before.
	SettleUntil int64 `json:"settleUntil,omitempty"`
}

// Hold reasons: why the agent keeps a runner stopped although its spec wants it running.
const (
	HoldManual = "manual" // a stop / force_stop action; cleared by start, restart or a new spec for the runner
	// HoldSchedule: outside its schedule (KIN-216); the governor lifts it when a window opens and resources allow.
	HoldSchedule = protocol.ReasonSchedule
	// HoldBoot: the host booted; the governor starts the runner after the stabilization period, one by one.
	HoldBoot = "boot"
	// HoldBootOff: the host booted and on_boot is stay_off: only a start (or restart) action brings it back.
	HoldBootOff = "boot_off"
)

// Runner is one managed runner as the agent knows it.
type Runner struct {
	Spec      protocol.WorkloadRunner `json:"spec"`
	Actual    domain.State            `json:"actual"`
	Reason    string                  `json:"reason,omitempty"`
	Detail    string                  `json:"detail,omitempty"`
	ChangedAt int64                   `json:"changedAt"`

	GitHubRunnerID int64    `json:"githubRunnerId,omitempty"`
	RegisteredRepo int64    `json:"registeredRepo,omitempty"` // the repository the registration belongs to
	Labels         []string `json:"labels,omitempty"`         // the labels put on GitHub last
	LabelsRemoved  bool     `json:"labelsRemoved,omitempty"`  // drained: GitHub assigns it no job
	LabelsFailures int      `json:"labelsFailures,omitempty"`
	LabelsRetryAt  int64    `json:"labelsRetryAt,omitempty"` // unix ms; no labels restore before
	Drained        bool     `json:"drained,omitempty"`       // a drain action: stays up without labels
	Hold           string   `json:"hold,omitempty"`          // Hold*, or the governor's reason (KIN-215)
	Deployed       string   `json:"deployed,omitempty"`      // Fingerprint of the spec its containers come from
	Removed        bool     `json:"removed,omitempty"`       // a remove action ran; not recreated before a new spec

	Failures int `json:"failures,omitempty"`
	// UnregisterFailures counts failed attempts to remove the GitHub registration; after MaxUnregisterTries the
	// removal goes on and leaves the registration to the Control Plane.
	UnregisterFailures int   `json:"unregisterFailures,omitempty"`
	RetryAt            int64 `json:"retryAt,omitempty"` // unix ms; no retry before
	ExitedAt           int64 `json:"exitedAt,omitempty"`
}

// ActionRecord remembers a workloads.action by id: a repeat is answered from it, never performed again.
type ActionRecord struct {
	protocol.WorkloadActionResult
	At      int64 `json:"at"`
	Pending bool  `json:"pending,omitempty"` // accepted, not finished (an agent restart fails it: interrupted)
}

// Fingerprint identifies what a runner's containers are built from: a change recreates them (op update).
func Fingerprint(s protocol.WorkloadRunner) string {
	b, _ := json.Marshal(struct {
		Image, Sidecar, Mode string
		Trusted              bool
		Resources            protocol.WorkloadResources
	}{s.Image, s.SidecarImage, s.EffectiveDockerMode(), s.TrustedHostSocket, s.Resources})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

func sameLabels(a, b []string) bool {
	norm := func(v []string) []string {
		out := make([]string, len(v))
		for i, l := range v {
			out[i] = strings.ToLower(l)
		}
		slices.Sort(out)
		return out
	}
	return slices.Equal(norm(a), norm(b))
}

func (s *State) action(id string) (ActionRecord, bool) {
	for _, a := range s.Actions {
		if a.ActionID == id {
			return a, true
		}
	}
	return ActionRecord{}, false
}

func (s *State) dropAction(id string) {
	s.Actions = slices.DeleteFunc(s.Actions, func(a ActionRecord) bool { return a.ActionID == id })
}

func (s *State) putAction(a ActionRecord) {
	for i := range s.Actions {
		if s.Actions[i].ActionID == a.ActionID {
			s.Actions[i] = a
			return
		}
	}
	s.Actions = append(s.Actions, a)
	if n := len(s.Actions) - MaxActionRecords; n > 0 {
		s.Actions = slices.Delete(s.Actions, 0, n)
	}
}

func (s *State) clone() State {
	b, _ := json.Marshal(s)
	var c State
	_ = json.Unmarshal(b, &c)
	return c
}
