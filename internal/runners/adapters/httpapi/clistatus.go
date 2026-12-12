package httpapi

import (
	"slices"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runners/domain"
)

// AI CLI sign-in status in the API (KIN-281, KB KIN-A-22): RunnerView.clis. Owner only, like every runner endpoint;
// informational.

// CLIStatusView is one AI CLI on the runner's machine. Login is signed_in, signed_out or unknown (also for a runner
// that predates the report or has been silent); Installed is null when the runner never said. SignIn is set unless
// the CLI is signed in or missing.
type CLIStatusView struct {
	Name       string     `json:"name"`
	Installed  *bool      `json:"installed"`
	Version    string     `json:"version"`
	Login      string     `json:"login"`
	ReportedAt *time.Time `json:"reportedAt"`
	// OutsidePath: not installed for tasks, but present on the machine outside the PATH of the runner's service
	// (KIN-285): the service needs that directory on its PATH.
	OutsidePath bool        `json:"outsidePath"`
	SignIn      *SignInView `json:"signIn"`
	// Managed: the runner installed this CLI itself, so the panel may update it (KIN-290).
	Managed bool `json:"managed"`
	// Installable: "install" (or, of a managed one, "update") from the panel works on this runner.
	Installable bool `json:"installable"`
	// Install is the command to run by hand instead; set while the CLI is not there for tasks.
	Install *ManualInstallView `json:"install"`
}

// ManualInstallView is the command that installs a CLI by hand. Exact false: run it as the runner's user, with its own
// --cli-home if it has one.
type ManualInstallView struct {
	Exact   bool   `json:"exact"`
	Command string `json:"command"`
}

// SignInView is how to sign in, the recommended option first; exact false: run the commands as the runner's user,
// with its own --cli-home if it has one.
type SignInView struct {
	Exact   bool               `json:"exact"`
	Options []SignInOptionView `json:"options"`
}

// SignInOptionView is one way to sign in (setup_token, api_key, device_code): its commands in order.
type SignInOptionView struct {
	Method   string   `json:"method"`
	Commands []string `json:"commands"`
}

// withCLIs adds the sign-in status of the CLIs the runner reported, else what its capabilities tell about the known
// ones. v has its capabilities already (withPresence).
func (h *Handler) withCLIs(v RunnerView) RunnerView {
	v.CLIs = []CLIStatusView{}
	can := h.CLIInstalls != nil && v.Capabilities != nil && protocol.SupportsCommand(v.Capabilities.Commands, protocol.CommandCLIInstall)
	if h.CLIs != nil {
		if r, ok := h.CLIs.Latest(v.ID); ok {
			for _, c := range r.Status.CLIs {
				v.CLIs = append(v.CLIs, cliView(CLIStatusView{Name: c.Name, Installed: &c.Installed, Version: c.Version,
					Login: c.Login, ReportedAt: &r.ReceivedAt, OutsidePath: c.OutsidePath, Managed: c.Managed}, r.Status.Layout,
					r.Status.Installer, can))
			}
			return v
		}
	}
	for _, name := range []string{domain.CLIClaude, domain.CLICodex} {
		c := CLIStatusView{Name: name, Login: protocol.LoginUnknown}
		if v.Capabilities != nil {
			found := false
			for _, t := range v.Capabilities.Tools {
				if t.Name == name {
					found, c.Version = true, t.Version
				}
			}
			c.Installed = &found
		}
		v.CLIs = append(v.CLIs, cliView(c, "", false, can))
	}
	return v
}

// cliView adds the install or sign-in commands when they can help.
func cliView(c CLIStatusView, layout string, installer, can bool) CLIStatusView {
	missing := c.Installed != nil && !*c.Installed
	c.Installable = can && (missing || c.Managed) && slices.Contains(protocol.InstallableCLIs(), c.Name)
	if m := domain.CLIInstallCommand(c.Name, layout, installer); m != nil && missing {
		c.Install = &ManualInstallView{Exact: m.Exact, Command: m.Command}
	}
	if c.Login == protocol.LoginSignedIn || missing {
		return c
	}
	if s := domain.CLISignIn(c.Name, layout, c.Managed); s != nil {
		c.SignIn = &SignInView{Exact: s.Exact, Options: make([]SignInOptionView, 0, len(s.Options))}
		for _, o := range s.Options {
			c.SignIn.Options = append(c.SignIn.Options, SignInOptionView(o))
		}
	}
	return c
}
