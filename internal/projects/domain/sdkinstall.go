package domain

import "time"

// SDKInstall is a project's setting "runners install a missing SDK by themselves": a step that needs Go or Node is
// placed on a runner that can install it, and the runner installs it before the AI CLI starts. It is on unless the
// Owner turned it off (Decided false: nobody chose, which reads as on). What is installed and from where is never the
// project's choice: the runner's closed list decides.
type SDKInstall struct {
	Decided bool
	Enabled bool
	ByID    string
	By      string // login at that time
	At      time.Time
}

// Allowed reports whether the project's runners may install: the default, or the Owner's explicit yes.
func (s SDKInstall) Allowed() bool { return !s.Decided || s.Enabled }
