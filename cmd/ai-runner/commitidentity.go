package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	sessiondomain "github.com/tr1gl1de/kindevai/internal/runner/session/domain"
	workspacedomain "github.com/tr1gl1de/kindevai/internal/runner/workspace/domain"
)

// commitIdentityEnv sets --commit-identity.
const commitIdentityEnv = "KINDEV_RUNNER_COMMIT_IDENTITY"

// commitIdentity chooses each attempt's commit identity (KIN-438): the operator's setting ("Name <email>"), else
// their global git identity in the CLI home (the same trusted home the machine's agent settings are read from), else
// the GitHub App's bot the assignment names, else workspacedomain.NeutralIdentity.
func commitIdentity(ctx context.Context, setting, home string) (func(bot sessiondomain.GitIdentity) sessiondomain.GitIdentity, error) {
	var own workspacedomain.Identity
	if strings.TrimSpace(setting) != "" {
		id, err := workspacedomain.ParseIdentity(setting)
		if err != nil {
			return nil, fmt.Errorf("--commit-identity: %w", err)
		}
		own = id
	} else {
		own = operatorGitIdentity(ctx, home)
	}
	return func(bot sessiondomain.GitIdentity) sessiondomain.GitIdentity {
		id := workspacedomain.Effective(own, workspacedomain.Identity{Name: bot.Name, Email: bot.Email})
		return sessiondomain.GitIdentity{Name: id.Name, Email: id.Email}
	}, nil
}

// operatorGitIdentity is user.name and user.email of the global git configuration in home (zero when either is
// missing or invalid, or git is not there).
func operatorGitIdentity(ctx context.Context, home string) workspacedomain.Identity {
	get := func(key string) string {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "git", "config", "--global", "--get", key) //nolint:gosec // G204: key is one of two constants
		env := []string{"HOME=" + home, "GIT_CONFIG_NOSYSTEM=1"}
		for _, kv := range os.Environ() {
			if strings.HasPrefix(kv, "PATH=") {
				env = append(env, kv)
			}
		}
		cmd.Env = env
		out, err := cmd.Output()
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(out))
	}
	id := workspacedomain.Identity{Name: get("user.name"), Email: get("user.email")}
	if !id.Valid() {
		return workspacedomain.Identity{}
	}
	return id
}
