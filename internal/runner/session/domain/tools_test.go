package domain

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func goodTools() *PanelTools {
	return &PanelTools{URL: "https://panel.example/mcp", Token: NewSecret("kmcp_0123456789abcdef"), Names: []string{"list_tasks"}}
}

// KIN-648: the runner checks what the Control Plane names before anything reaches a command line.
func TestPanelToolsCheck(t *testing.T) {
	t.Parallel()
	if err := goodTools().Check(); err != nil {
		t.Fatal(err)
	}
	local := goodTools()
	local.URL = "http://127.0.0.1:8080/mcp"
	if err := local.Check(); err != nil {
		t.Fatal(err)
	}
	for name, edit := range map[string]func(*PanelTools){
		"no url":            func(p *PanelTools) { p.URL = "" },
		"file url":          func(p *PanelTools) { p.URL = "file:///etc/passwd" },
		"no host":           func(p *PanelTools) { p.URL = "https:///mcp" },
		"credentials":       func(p *PanelTools) { p.URL = "https://u:p@panel.example/mcp" },
		"query":             func(p *PanelTools) { p.URL = "https://panel.example/mcp?token=x" },
		"expansion in url":  func(p *PanelTools) { p.URL = "https://panel.example/${HOME}" },
		"long url":          func(p *PanelTools) { p.URL = "https://panel.example/" + strings.Repeat("a", 2048) },
		"no token":          func(p *PanelTools) { p.Token = Secret{} },
		"token with a line": func(p *PanelTools) { p.Token = NewSecret("kmcp_0123456789\nX-Admin: 1") },
		"no names":          func(p *PanelTools) { p.Names = nil },
		"name with a comma": func(p *PanelTools) { p.Names = []string{"list_tasks,Bash"} },
		"wildcard name":     func(p *PanelTools) { p.Names = []string{"*"} },
		"too many":          func(p *PanelTools) { p.Names = strings.Fields(strings.Repeat("x ", MaxPanelTools+1)) },
	} {
		p := goodTools()
		edit(p)
		if p.Check() == nil {
			t.Errorf("%s accepted", name)
		}
	}
	bad := goodTools()
	bad.Names = []string{"Bash("}
	r := AgentRequest{Agent: AgentClaude, Workdir: "/ws", PromptFile: "/state/prompt.md", Timeout: time.Minute, Tools: bad}
	if r.Check() == nil {
		t.Fatal("an agent request with bad tools was accepted")
	}
}

// KIN-648 AC: the run's token never formats in clear.
func TestPanelToolsTokenIsNotFormatted(t *testing.T) {
	t.Parallel()
	p := goodTools()
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{string(b), fmt.Sprintf("%v %+v %#v", p, *p, *p)} {
		if strings.Contains(s, "kmcp_0123") {
			t.Fatalf("token in %s", s)
		}
	}
}
