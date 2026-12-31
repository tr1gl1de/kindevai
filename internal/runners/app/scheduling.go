package app

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runners/domain"
)

// Candidate is a runner the workflow scheduler may assign a project's steps to now (KIN-23).
type Candidate struct {
	ID    string
	Tools []string // names of the tools it reported (capabilities)
	// Installable are the tools it does not have and can install by itself for a step (go, node, npm), and only when
	// its agent acts on an assignment's SDK fields (protocol.CapabilitySDKInstall); CapabilitiesAt is when it last
	// reported its capabilities (zero: never). The workflow decides, with the project's setting, whether they count.
	Installable      []string
	CapabilitiesAt   time.Time
	DiskHeavyAllowed bool         // false while a volume of the runner is critical (KIN-20)
	StrictEgress     bool         // its strict egress sandbox verified (KIN-31)
	ReadsOthers      bool         // its agent can copy a project's other repositories for reading (KIN-329)
	Merges           bool         // its agent merges the integration branch for a conflict resolution (KIN-389)
	Chats            bool         // its agent runs task chat turns read-only with a token cap (KIN-418)
	EgressCheck      bool         // its agent implements the egress address check (KIN-289)
	Disk             domain.Level // the highest level of its volumes (KIN-76: a fuller disk ranks lower)
	MaxParallelSteps int          // its effective parallel-step limit (KIN-116: Owner's value capped by its flag); 0 = none
}

// Candidates lists, by id, the runners that may receive the project's steps now: APPROVED and granted the project
// (a PENDING, disabled or revoked runner never is), with a live session (online) and online by their heartbeats
// (not UNREACHABLE, not never connected).
func (t *Telemetry) Candidates(ctx context.Context, projectID string, online func(runnerID string) bool) ([]Candidate, error) {
	rs, err := t.Runners.Runners(ctx)
	if err != nil {
		return nil, err
	}
	pres, err := t.Presence(ctx)
	if err != nil {
		return nil, err
	}
	vols, err := t.Repo.Volumes(ctx)
	if err != nil {
		return nil, err
	}
	var out []Candidate
	for _, r := range rs {
		p, ok := pres[r.ID]
		if !r.MayRun(projectID) || !ok || p.Availability != domain.AvailabilityOnline || online == nil || !online(r.ID) {
			continue
		}
		c := Candidate{ID: r.ID, Tools: []string{}, DiskHeavyAllowed: !slices.ContainsFunc(vols[r.ID],
			func(v domain.Volume) bool { return !v.DiskHeavyAllowed() }), Disk: domain.LevelOK}
		for _, v := range vols[r.ID] {
			if l := v.Level(); l.Above(c.Disk) {
				c.Disk = l
			}
		}
		flag := 0
		if p.Capabilities != nil {
			c.StrictEgress = p.Capabilities.StrictEgress
			c.EgressCheck = protocol.SupportsCommand(p.Capabilities.Commands, protocol.CommandEgressCheck)
			c.ReadsOthers = protocol.SupportsCommand(p.Capabilities.Commands, protocol.CapabilityReads)
			c.Merges = protocol.SupportsCommand(p.Capabilities.Commands, protocol.CapabilityMerge)
			c.Chats = protocol.SupportsCommand(p.Capabilities.Commands, protocol.CapabilityChat)
			flag = p.Capabilities.MaxParallelSteps
			for _, tool := range p.Capabilities.Tools {
				c.Tools = append(c.Tools, tool.Name)
			}
			c.CapabilitiesAt = p.Capabilities.ReportedAt
			if protocol.SupportsCommand(p.Capabilities.Commands, protocol.CapabilitySDKInstall) {
				c.Installable = slices.Clone(p.Capabilities.Installable)
			}
		}
		c.MaxParallelSteps = domain.EffectiveMaxParallelSteps(r.MaxParallelSteps, flag, t.SlotCeiling)
		out = append(out, c)
	}
	slices.SortFunc(out, func(a, b Candidate) int { return strings.Compare(a.ID, b.ID) })
	return out, nil
}
