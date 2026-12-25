//go:build unix

package cliagent

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"time"
)

// A chat turn's own tools (KIN-654). The turn reads what other people wrote (task texts, the tracker), so what the CLI
// can call is closed to reading the checkout and the panel's tools of the run (tools.go). Checked with Claude Code
// 2.1.358 and Codex 0.180.0 against fake APIs (realpanel_integration_test.go):
//
//   - Claude: --tools is an allow-list of the built-in tools, so SendMessage, RemoteTrigger, CronCreate, Workflow,
//     ScheduleWakeup, Skill and whatever a new version adds are not there. It does not cover MCP: --strict-mcp-config
//     stays and the built-in claude-artifacts server, which that flag does not stop, is denied.
//     Read, Glob and Grep reach the working directory alone, through links too, unless the operator's own settings
//     widen that: such settings are not loaded (chatsettings.go, KIN-655).
//   - Codex has no allow-list: its features that reach other agents, apps, plugins, the web or a browser are switched
//     off, and its shell (KIN-655): --sandbox read-only forbids writes and the network but reads the whole host, the
//     CLI's own login included, so a chat turn of Codex reads no files. An unknown key in -c fails the run, so only the
//     features the installed version lists are named; a version that cannot switch its shell off answers no chat turn.

// chatTools are Claude's built-in tools of a chat turn.
const chatTools = "Read,Glob,Grep"

// codexShellFeature is the feature that gives Codex a shell.
const codexShellFeature = "shell_tool"

// chatDeniedMCP is the built-in MCP server --strict-mcp-config leaves in place.
const chatDeniedMCP = "mcp__claude-artifacts"

// codexChatOff are the Codex features a chat turn switches off.
var codexChatOff = []string{"apps", "browser_use", "browser_use_external", "browser_use_full_cdp_access", "collaboration_modes",
	"computer_use", "goals", "hooks", "image_generation", "in_app_browser", "multi_agent", "multi_agent_v2", "plugins",
	"remote_plugin", "send_message_to_user_async", "shell_tool", "skill_mcp_dependency_install", "sleep_tool",
	"tool_suggest", "unified_exec", "view_image", "workspace_dependencies"}

func codexChatArgs(known []string) []string {
	args := []string{"-c", `web_search="disabled"`}
	for _, f := range codexChatOff {
		if slices.Contains(known, f) {
			args = append(args, "-c", "features."+f+"=false")
		}
	}
	// The versions that have multi_agent_v2 choose the agents' tools by model; only agents.enabled takes them away.
	if slices.Contains(known, "multi_agent_v2") {
		args = append(args, "-c", "agents.enabled=false")
	}
	return args
}

const codexFeaturesTimeout = 20 * time.Second

// codexFeatures lists the features the installed Codex knows ("name stage enabled" per line).
func codexFeatures(bin string, env []string, dir string) ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), codexFeaturesTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "features", "list") //nolint:gosec // G204: the operator's CLI binary, fixed arguments
	cmd.Env, cmd.Dir = env, dir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("listing Codex's features, needed to restrict a chat turn: %w", err)
	}
	var names []string
	for line := range strings.Lines(string(out)) {
		if f := strings.Fields(line); len(f) > 0 {
			names = append(names, f[0])
		}
	}
	if !slices.Contains(names, codexShellFeature) {
		return nil, errors.New("this Codex cannot switch its shell off, which a chat turn requires: update Codex")
	}
	return names, nil
}
