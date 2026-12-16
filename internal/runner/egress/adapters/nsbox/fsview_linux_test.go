//go:build linux

package nsbox

import (
	"os"
	"path/filepath"
	"testing"

	egress "github.com/tr1gl1de/kindevai/internal/runner/egress/app"
)

// A session store bind (KIN-86) goes below HOME only, never over the CLI's login copies, and only from a plain
// directory inside the runner's data directory.
func TestCheckHomeBind(t *testing.T) {
	t.Parallel()
	data := t.TempDir()
	store := filepath.Join(data, "cli-sessions", "p", "t", "claude")
	if err := os.MkdirAll(store, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(data, "link")
	if err := os.Symlink(store, link); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	for _, tc := range []struct {
		name string
		bind egress.HomeBind
		ok   bool
	}{
		{"claude transcripts", egress.HomeBind{Source: store, Rel: ".claude/projects"}, true},
		{"codex rollouts", egress.HomeBind{Source: store, Rel: ".codex/sessions"}, true},
		{"absolute target", egress.HomeBind{Source: store, Rel: "/etc"}, false},
		{"escapes HOME", egress.HomeBind{Source: store, Rel: "../x"}, false},
		{"HOME itself", egress.HomeBind{Source: store, Rel: "."}, false},
		{"unclean", egress.HomeBind{Source: store, Rel: ".claude//projects"}, false},
		{"over the login directory", egress.HomeBind{Source: store, Rel: ".claude"}, false},
		{"over a login file", egress.HomeBind{Source: store, Rel: ".codex/auth.json"}, false},
		{"store outside the data directory", egress.HomeBind{Source: outside, Rel: ".claude/projects"}, false},
		{"store through a symlink", egress.HomeBind{Source: link, Rel: ".claude/projects"}, false},
		{"missing store", egress.HomeBind{Source: filepath.Join(data, "none"), Rel: ".claude/projects"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if err := checkHomeBind(tc.bind, []string{data}); (err == nil) != tc.ok {
				t.Fatalf("checkHomeBind(%+v) = %v, want ok %v", tc.bind, err, tc.ok)
			}
		})
	}
}

// AC (KIN-437): a sandboxed run follows the machine's rules too: the operator's CLAUDE.md, AGENTS.md, rules and skills
// are copied into the agent's private HOME (regular files inside HOME only, never the runner's data directory).
func TestReadHomeFilesCopiesTheMachineRules(t *testing.T) {
	t.Parallel()
	home, data, elsewhere := t.TempDir(), t.TempDir(), t.TempDir()
	write := func(dir, rel, body string) {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(home, ".claude/CLAUDE.md", "memory")
	write(home, ".claude/rules/go.md", "rule")
	write(home, ".claude/skills/deploy/SKILL.md", "skill")
	write(home, ".claude/skills/deploy/scripts/run.sh", "script")
	write(home, ".codex/AGENTS.md", "agents")
	write(home, ".codex/skills/x/SKILL.md", "codex skill")
	write(home, ".ssh/id_ed25519", "key")
	write(elsewhere, "secret.md", "outside")
	write(data, "skill/SKILL.md", "data dir")
	write(elsewhere, "linked/SKILL.md", "linked skill")
	for target, link := range map[string]string{
		filepath.Join(elsewhere, "secret.md"): ".claude/rules/out.md",
		filepath.Join(data, "skill"):          ".claude/skills/data",
		filepath.Join(home, ".ssh"):           ".claude/skills/ssh",
	} {
		if err := os.Symlink(target, filepath.Join(home, link)); err != nil {
			t.Fatal(err)
		}
	}
	got := map[string]string{}
	for _, f := range readHomeFiles(home, []string{data}) {
		got[f.rel] = string(f.data)
	}
	for rel, want := range map[string]string{".claude/CLAUDE.md": "memory", ".claude/rules/go.md": "rule",
		".claude/skills/deploy/SKILL.md": "skill", ".claude/skills/deploy/scripts/run.sh": "script",
		".codex/AGENTS.md": "agents", ".codex/skills/x/SKILL.md": "codex skill"} {
		if got[rel] != want {
			t.Errorf("%s = %q, want %q", rel, got[rel], want)
		}
	}
	for rel := range got {
		if filepath.Base(rel) == "id_ed25519" || rel == ".claude/rules/out.md" || filepath.Dir(rel) == ".claude/skills/data" {
			t.Errorf("%s copied", rel)
		}
	}
}
