//go:build unix

package cliagent

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

// A chat turn reads its checkout and nothing else (KIN-655). Claude refuses a read outside the working directory in
// print mode, unless the operator's own user settings allow it ("allow": "Read", "additionalDirectories"): their login
// would be one Read away from a text that asks for it. Such settings are not loaded into a chat turn; what the login
// and the model need from them is passed on alone, the variables in the environment (never on the command line).

// chatKeptSettings are the settings a chat turn still takes from an operator whose settings are not loaded.
var chatKeptSettings = []string{"apiKeyHelper", "awsAuthRefresh", "awsCredentialExport", "forceLoginMethod",
	"forceLoginOrgUUID", "model", "otelHeadersHelper"}

// readChatSettings reads the user settings Claude would load with env (CLAUDE_CONFIG_DIR, else home/.claude): nil when
// they widen nothing and are loaded as always.
func readChatSettings(home string, env []string) *domain.ChatSettings {
	dir := envValue(env, "CLAUDE_CONFIG_DIR")
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(home, ".claude")
	}
	b, err := os.ReadFile(filepath.Join(dir, "settings.json")) //nolint:gosec // G304: the operator's own settings
	if err != nil {
		return nil // none, or one the CLI, the same user, cannot read either
	}
	var s map[string]json.RawMessage
	if json.Unmarshal(b, &s) != nil {
		return &domain.ChatSettings{} // what cannot be checked is not loaded
	}
	if raw, ok := s["permissions"]; ok {
		var p struct {
			Allow []string `json:"allow"`
			Dirs  []string `json:"additionalDirectories"`
		}
		if json.Unmarshal(raw, &p) == nil && len(p.Allow) == 0 && len(p.Dirs) == 0 {
			return nil
		}
	} else {
		return nil
	}
	out := &domain.ChatSettings{Keep: map[string]json.RawMessage{}}
	for _, k := range chatKeptSettings {
		if v, ok := s[k]; ok {
			out.Keep[k] = v
		}
	}
	var vars map[string]string
	if json.Unmarshal(s["env"], &vars) == nil {
		for _, k := range slices.Sorted(maps.Keys(vars)) {
			if k != "" && !strings.ContainsAny(k, "=\x00") && !strings.ContainsRune(vars[k], 0) {
				out.Env = append(out.Env, k+"="+vars[k])
			}
		}
	}
	return out
}

// withKept adds the kept settings to the run's --settings JSON; the run's own keys win.
func withKept(own string, c *domain.ChatSettings) string {
	if c == nil || len(c.Keep) == 0 {
		return own
	}
	var s map[string]json.RawMessage
	if json.Unmarshal([]byte(own), &s) != nil {
		return own
	}
	for k, v := range c.Keep {
		if _, ok := s[k]; !ok {
			s[k] = v
		}
	}
	b, err := json.Marshal(s)
	if err != nil {
		return own
	}
	return string(b)
}
