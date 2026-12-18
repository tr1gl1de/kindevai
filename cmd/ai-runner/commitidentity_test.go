package main

import (
	"os"
	"path/filepath"
	"testing"

	sessiondomain "github.com/tr1gl1de/kindevai/internal/runner/session/domain"
	workspacedomain "github.com/tr1gl1de/kindevai/internal/runner/workspace/domain"
)

// Review of KIN-438: the commit identity is the operator's setting, else their global git identity in the CLI home,
// else the GitHub App's bot the assignment names, else the neutral one; an invalid setting stops the start.
func TestCommitIdentityPrecedence(t *testing.T) {
	t.Parallel()
	bot := sessiondomain.GitIdentity{Name: "acme-app[bot]", Email: "acme-app[bot]@users.noreply.github.com"}
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte("[user]\n\tname = Ann Operator\n\temail = ann@example.com\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	choose, err := commitIdentity(t.Context(), "Ops Bot <ops@example.com>", home)
	if err != nil || choose(bot) != (sessiondomain.GitIdentity{Name: "Ops Bot", Email: "ops@example.com"}) {
		t.Fatalf("setting: %v %v", choose(bot), err)
	}
	choose, err = commitIdentity(t.Context(), "", home)
	if err != nil || choose(bot) != (sessiondomain.GitIdentity{Name: "Ann Operator", Email: "ann@example.com"}) {
		t.Fatalf("operator's git identity: %v %v", choose(bot), err)
	}
	empty := t.TempDir()
	choose, err = commitIdentity(t.Context(), "", empty)
	if err != nil || choose(bot) != bot {
		t.Fatalf("bot: %v %v", choose(bot), err)
	}
	n := workspacedomain.NeutralIdentity
	if got := choose(sessiondomain.GitIdentity{}); got != (sessiondomain.GitIdentity{Name: n.Name, Email: n.Email}) {
		t.Fatalf("neutral: %v", got)
	}
	if _, err := commitIdentity(t.Context(), "not an identity", home); err == nil {
		t.Fatal("an invalid setting was accepted")
	}
}
