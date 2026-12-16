package gitcli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/tr1gl1de/kindevai/internal/runner/workspace/app"
	"github.com/tr1gl1de/kindevai/internal/runner/workspace/domain"
)

var _ app.Rewriter = (*Git)(nil)

// maxRewrite bounds the commits an attempt's end rewrites.
const maxRewrite = 2000

// Rewrite implements app.Rewriter (KIN-438): every commit of HEAD not reachable from exclude (the attempt's own,
// never a published one) whose author or committer is not who, or whose message carries a foreign attribution
// trailer (domain.CleanMessage), is recreated with the same tree, parents (rewritten ones mapped), dates and the
// cleaned message, by who; the branch is moved to the new head. Commits that need nothing keep their hash.
func (g *Git) Rewrite(ctx context.Context, admin, dir string, exclude []string, who domain.Identity) (string, error) {
	if !who.Valid() {
		return "", errors.New("rewriting commits: invalid identity")
	}
	head, err := g.Head(ctx, admin)
	if err != nil {
		return "", err
	}
	args := []string{"rev-list", "--reverse", "--topo-order", "--parents", "HEAD", "--not"}
	for _, x := range exclude {
		if err := checkSHA(x); err != nil {
			return "", err
		}
		args = append(args, x)
	}
	out, err := g.worktreeRun(ctx, admin, "", args...)
	if err != nil {
		return "", err
	}
	lines := strings.Fields(strings.ReplaceAll(string(out), " ", ","))
	if len(lines) > maxRewrite {
		return "", fmt.Errorf("rewriting commits: %d commits, at most %d", len(lines), maxRewrite)
	}
	mapped := map[string]string{}
	for _, l := range lines {
		ids := strings.Split(l, ",")
		c, err := g.rewriteOne(ctx, admin, ids[0], ids[1:], mapped, who)
		if err != nil {
			return "", fmt.Errorf("rewriting commit %s: %w", ids[0], err)
		}
		mapped[ids[0]] = c
	}
	next, ok := mapped[head]
	if !ok || next == head {
		return head, nil
	}
	if _, err := g.worktreeRun(ctx, admin, "", "update-ref", "-m", "attribution", "HEAD", next, head); err != nil {
		return "", err
	}
	return next, nil
}

// rewriteOne returns the commit c as it must be: itself, or its copy by who with mapped parents and a clean message.
func (g *Git) rewriteOne(ctx context.Context, admin, c string, parents []string, mapped map[string]string, who domain.Identity) (string, error) {
	if err := checkSHA(c); err != nil {
		return "", err
	}
	raw, err := g.worktreeRun(ctx, admin, "", "cat-file", "commit", c)
	if err != nil {
		return "", err
	}
	header, msg, _ := bytes.Cut(raw, []byte("\n\n"))
	var tree, author, committer string
	for _, h := range strings.Split(string(header), "\n") {
		k, v, _ := strings.Cut(h, " ")
		switch k {
		case "tree":
			tree = v
		case "author":
			author = v
		case "committer":
			committer = v
		}
	}
	clean, cleaned := domain.CleanMessage(string(msg), who)
	moved := false
	newParents := make([]string, len(parents))
	for i, p := range parents {
		newParents[i] = p
		if m, ok := mapped[p]; ok && m != p {
			newParents[i], moved = m, true
		}
	}
	aIdent, aDate := splitIdent(author)
	cIdent, cDate := splitIdent(committer)
	if !cleaned && !moved && aIdent == who.String() && cIdent == who.String() {
		return c, nil
	}
	if err := checkSHA(tree); err != nil {
		return "", err
	}
	args := []string{"commit-tree", tree}
	for _, p := range newParents {
		args = append(args, "-p", p)
	}
	env := []string{"GIT_DIR=" + admin, "GIT_AUTHOR_NAME=" + who.Name, "GIT_AUTHOR_EMAIL=" + who.Email,
		"GIT_COMMITTER_NAME=" + who.Name, "GIT_COMMITTER_EMAIL=" + who.Email}
	if aDate != "" {
		env = append(env, "GIT_AUTHOR_DATE="+aDate)
	}
	if cDate != "" {
		env = append(env, "GIT_COMMITTER_DATE="+cDate)
	}
	out, err := g.runStdin(ctx, strings.NewReader(clean), env, nil, args...)
	if err != nil {
		return "", err
	}
	next := strings.TrimSpace(string(out))
	return next, checkSHA(next)
}

// splitIdent splits "Name <email> 1700000000 +0100" into "Name <email>" and "1700000000 +0100" (git's raw date).
func splitIdent(s string) (ident, date string) {
	i := strings.LastIndex(s, ">")
	if i < 0 {
		return s, ""
	}
	return s[:i+1], strings.TrimSpace(s[i+1:])
}
