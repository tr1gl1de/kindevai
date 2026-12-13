package protocol

import "fmt"

// Purging a finished task's CLI sessions (KIN-239, KB KIN-A-15): the runner keeps the AI CLIs' sessions of sandboxed
// attempts per task, so that a later attempt can resume one; a transcript may hold what the agent read from an
// attachment. Once the task is finished and its retention period passed, the Control Plane tells the runners that may
// hold its store to remove it. The command names the task, never a path, and is advertised: a runner without it keeps
// its own expiry (30 days without an attempt).
const CommandSessionsPurge = "sessions.purge" // body: SessionsPurge

// SessionsPurge is the body of sessions.purge.
type SessionsPurge struct {
	Project string `json:"project"`
	Task    string `json:"task"`
}

// Validate checks that both ids are there and bounded.
func (p SessionsPurge) Validate() error {
	if p.Project == "" || p.Task == "" || len(p.Project) > MaxIDLen || len(p.Task) > MaxIDLen {
		return fmt.Errorf("%w: sessions.purge", ErrChannelField)
	}
	return nil
}
