package domain

import "time"

// MemberStarts is a project's setting "members may start agents" (KIN-384). New projects allow it. The zero value is a
// project from before the setting: nobody decided, members may do what they could before, and the Owner is told once.
type MemberStarts struct {
	Decided bool
	Enabled bool
	ByID    string
	By      string // login at that time
	At      time.Time
	// NoticeDismissed: the Owner closed the notice about an undecided project.
	NoticeDismissed bool
}

// Allowed reports an explicit yes.
func (m MemberStarts) Allowed() bool { return m.Decided && m.Enabled }
