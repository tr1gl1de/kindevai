package httpapi

import (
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
	if h.CLIs != nil {
		if r, ok := h.CLIs.Latest(v.ID); ok {
			for _, c := range r.Status.CLIs {
				v.CLIs = append(v.CLIs, cliView(CLIStatusView{Name: c.Name, Installed: &c.Installed, Version: c.Version,
					Login: c.Login, ReportedAt: &r.ReceivedAt, OutsidePath: c.OutsidePath}, r.Status.Layout))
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
		v.CLIs = append(v.CLIs, cliView(c, ""))
	}
	return v
}

// cliView adds the sign-in commands when they can help.
func cliView(c CLIStatusView, layout string) CLIStatusView {
	if c.Login == protocol.LoginSignedIn || c.Installed != nil && !*c.Installed {
		return c
	}
	if s := domain.CLISignIn(c.Name, layout); s != nil {
		c.SignIn = &SignInView{Exact: s.Exact, Options: make([]SignInOptionView, 0, len(s.Options))}
		for _, o := range s.Options {
			c.SignIn.Options = append(c.SignIn.Options, SignInOptionView(o))
		}
	}
	return c
}
