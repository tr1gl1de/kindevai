package domain

import (
	"net/url"
	"regexp"
	"strings"
)

// PanelTools is the panel's MCP server a CLI run is connected to (KIN-648, protocol.PanelTools). It comes from the
// Control Plane, and every part reaches a command line or the CLI's configuration, so it is checked here again.
type PanelTools struct {
	URL   string
	Token Secret
	Names []string // the only tools of the server the run may call
}

// MaxPanelTools bounds PanelTools.Names, maxPanelURL the address.
const (
	MaxPanelTools = 64
	maxPanelURL   = 2048
)

var (
	panelToolRe  = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	panelTokenRe = regexp.MustCompile(`^[A-Za-z0-9._~+/=-]{16,512}$`) // an HTTP bearer token
)

// Check validates the tools.
func (t PanelTools) Check() error {
	u, err := url.Parse(t.URL)
	// "$" would be expanded by Claude Code in its MCP configuration: the address is taken literally.
	if err != nil || len(t.URL) > maxPanelURL || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" || u.User != nil ||
		u.RawQuery != "" || u.Fragment != "" || strings.ContainsAny(t.URL, "$\"\\ ") {
		return badRequest("panel tools address")
	}
	if !panelTokenRe.MatchString(t.Token.Reveal()) {
		return badRequest("panel tools token")
	}
	if len(t.Names) == 0 || len(t.Names) > MaxPanelTools {
		return badRequest("panel tools names")
	}
	for _, n := range t.Names {
		if !panelToolRe.MatchString(n) {
			return badRequest("panel tools names")
		}
	}
	return nil
}
