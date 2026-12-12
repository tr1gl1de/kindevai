//go:build unix

package cliagent

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestHostProxyIsTheOneTheCLIGets(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name     string
		dialect  Dialect
		env      []string
		settings string
		want     string // the exit's URL, "" direct
		bad      bool
	}{
		{"no proxy", Claude{}, nil, "", "", false},
		{"service variable", Codex{}, []string{"https_proxy=http://p.example:3128"}, "", "http://p.example:3128", false},
		{"HTTP_PROXY counts too", Claude{}, []string{"HTTP_PROXY=http://p.example:3128"}, "", "http://p.example:3128", false},
		{"Claude's settings win", Claude{}, []string{"HTTPS_PROXY=http://p.example:3128"}, `{"env":{"HTTPS_PROXY":"http://own.example:1"}}`, "http://own.example:1", false},
		{"Codex ignores them", Codex{}, nil, `{"env":{"HTTPS_PROXY":"http://own.example:1"}}`, "", false},
		{"NO_PROXY for the provider", Claude{}, []string{"HTTPS_PROXY=http://p.example:3128", "NO_PROXY=.anthropic.com"}, "", "", false},
		{"NO_PROXY for half of them", Codex{}, []string{"HTTPS_PROXY=http://p.example:3128", "NO_PROXY=chatgpt.com"}, "", "", true},
		{"SOCKS", Claude{}, []string{"ALL_PROXY=socks5://p.example:1080"}, "", "", true},
		{"broken settings", Claude{}, nil, `{`, "", true},
	} {
		home := t.TempDir()
		if c.settings != "" {
			if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(home, ".claude", "settings.json"), []byte(c.settings), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		a := &Adapter{Dialect: c.dialect, Config: Config{Binary: "/bin/cli", Home: home, ProxyEnv: c.env}}
		u, err := a.Exit()
		got := ""
		if u != nil {
			got = u.String()
		}
		if got != c.want || errors.Is(err, ErrProxyConfig) != c.bad {
			t.Errorf("%s: %q, %v", c.name, got, err)
		}
		if c.bad {
			continue
		}
		env, err := a.env(false)
		if err != nil {
			t.Fatal(err)
		}
		if c.want != "" && (!slices.Contains(env, "HTTPS_PROXY="+c.want) || !slices.Contains(env, "https_proxy="+c.want)) {
			t.Errorf("%s: the CLI gets another proxy: %v", c.name, env)
		}
		if env, _ := a.env(true); slices.ContainsFunc(env, func(kv string) bool { return len(ProxyVars([]string{kv})) > 0 }) {
			t.Errorf("%s: a host proxy in the sandbox: %v", c.name, env)
		}
	}
}

func TestHostProxyPasswordIsMasked(t *testing.T) {
	t.Parallel()
	a := &Adapter{Dialect: Codex{}, Config: Config{Home: t.TempDir(), ProxyEnv: []string{"HTTPS_PROXY=http://u:p%40ss@p.example:1"}}}
	if got := (&Agents{Adapters: map[string]*Adapter{"codex": a}}).Secrets(); !slices.Contains(got, "p@ss") || !slices.Contains(got, "p%40ss") {
		t.Fatalf("secrets = %v", got)
	}
}
