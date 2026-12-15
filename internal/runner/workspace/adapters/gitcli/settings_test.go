package gitcli

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/runner/workspace/app"
	"github.com/tr1gl1de/kindevai/internal/runner/workspace/domain"
)

// AC (KIN-423): the repository's settings come from a commit of the cache (the base's head), not from a worktree:
// regular files are read with their hash, a symlink is not followed, an oversized file is not read, a missing one is
// reported absent.
func TestReadSettingsFromACommit(t *testing.T) {
	t.Parallel()
	remotes, data := t.TempDir(), t.TempDir()
	src := t.TempDir()
	sh(t, src, "init", "-q", "-b", "dev")
	claude := `{"permissions":{"deny":["Bash"]}}`
	write(t, filepath.Join(src, ".claude", "settings.json"), claude)
	write(t, filepath.Join(src, ".claude", "settings.local.json"), `{"permissions":{"allow":["Bash"]}}`)
	if err := os.Symlink("/etc/passwd", filepath.Join(src, ".codex")); err != nil { // .codex/config.toml: no such blob
		t.Fatal(err)
	}
	sh(t, src, "add", "-A")
	sh(t, src, "commit", "-q", "-m", "init")
	if err := os.MkdirAll(filepath.Join(remotes, "acme"), 0o755); err != nil {
		t.Fatal(err)
	}
	sh(t, remotes, "clone", "-q", "--bare", src, filepath.Join(remotes, "acme", "api.git"))
	g, err := New("file://"+remotes, helper(t))
	if err != nil {
		t.Fatal(err)
	}
	mirror := filepath.Join(data, "api.git")
	sha, err := g.FetchBase(t.Context(), mirror, "acme/api", "dev", app.Token{})
	if err != nil {
		t.Fatal(err)
	}
	got, err := g.ReadSettings(t.Context(), mirror, sha, domain.SettingsPaths, domain.MaxSettingsFile)
	if err != nil || len(got) != 2 {
		t.Fatalf("read: %+v %v", got, err)
	}
	sum := sha256.Sum256([]byte(claude))
	if c := got[0]; c.Path != ".claude/settings.json" || !c.Present || string(c.Data) != claude || c.SHA256 != hex.EncodeToString(sum[:]) || c.Problem != "" {
		t.Fatalf("claude settings: %+v", c)
	}
	if c := got[1]; c.Path != ".codex/config.toml" || c.Present {
		t.Fatalf("codex config behind a symlinked directory: %+v", c)
	}

	// The next base commit: a symlinked settings file and an oversized config.
	sh(t, src, "rm", "-q", ".codex", ".claude/settings.json")
	if err := os.Symlink("settings.local.json", filepath.Join(src, ".claude", "settings.json")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(src, ".codex", "config.toml"), "x = \""+strings.Repeat("a", domain.MaxSettingsFile)+"\"\n")
	sh(t, src, "add", "-A")
	sh(t, src, "commit", "-q", "-m", "next")
	sh(t, filepath.Join(remotes, "acme", "api.git"), "fetch", "-q", src, "+dev:dev")
	if sha, err = g.FetchBase(t.Context(), mirror, "acme/api", "dev", app.Token{}); err != nil {
		t.Fatal(err)
	}
	got, err = g.ReadSettings(t.Context(), mirror, sha, domain.SettingsPaths, domain.MaxSettingsFile)
	if err != nil || len(got) != 2 {
		t.Fatalf("read: %+v %v", got, err)
	}
	if c := got[0]; !c.Present || c.Problem != domain.SettingsNotRegular || c.Data != nil {
		t.Fatalf("symlinked settings: %+v", c)
	}
	if c := got[1]; !c.Present || c.Problem != domain.SettingsTooLarge || c.Data != nil {
		t.Fatalf("oversized config: %+v", c)
	}
	if _, err := g.ReadSettings(t.Context(), mirror, "dev", domain.SettingsPaths, domain.MaxSettingsFile); err == nil {
		t.Fatal("a ref instead of a commit id was not refused")
	}
}
