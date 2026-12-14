package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"strings"
	"time"

	auditdb "github.com/tr1gl1de/kindevai/internal/audit/adapters/sqlite"
	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
)

// defaultRecoveryOrigin is where `serve` listens by default; pass --public-url when the dashboard is reached elsewhere.
const defaultRecoveryOrigin = "http://127.0.0.1:8080"

// recoverOwnerCmd prints a one-time Owner recovery link (KIN-149). Access to the data directory on the host is the
// trust anchor, as for setup-token: the command opens the SQLite database directly (WAL, so it works while serve
// runs), revokes the Owner's earlier links and stores only the new token's hash. It never prints existing secrets.
func recoverOwnerCmd(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fset := flag.NewFlagSet("recover-owner", flag.ContinueOnError)
	fset.SetOutput(stderr)
	dataDir := fset.String("data-dir", defaultDataDir(), "data directory of the installation")
	fset.StringVar(dataDir, "data", defaultDataDir(), "alias of --data-dir")
	login := fset.String("login", "", "the Owner's login (required only when there are several Owners)")
	publicURL := fset.String("public-url", os.Getenv("KINDEV_PUBLIC_URL"),
		"public origin of the dashboard (first of a comma-separated list; default "+defaultRecoveryOrigin+")")
	if err := fset.Parse(args); err != nil {
		return err
	}
	origin, err := recoveryOrigin(*publicURL)
	if err != nil {
		return err
	}
	path := bootstrap.DBPath(*dataDir)
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("recover-owner: no installation in %s (check --data-dir)", *dataDir)
	} else if err != nil {
		return fmt.Errorf("recover-owner: %w", err)
	}
	d, err := db.Open(ctx, path)
	if err != nil {
		return fmt.Errorf("recover-owner: %w", err)
	}
	defer d.Close()
	if pending, err := db.Check(ctx, d, db.Migrations()); err != nil {
		return fmt.Errorf("recover-owner: %w", err)
	} else if pending > 0 {
		return errors.New("recover-owner: the database needs migrations from this version: start `ai-platform serve` once first")
	}
	audit := &auditapp.Service{Repo: auditdb.New(d), Now: time.Now}
	// Issuing needs no password hasher or outbox: the link is completed by the running server.
	token, t, u, err := newRecoveryService(d, audit, nil, nil).Issue(ctx, *login)
	if err != nil {
		return fmt.Errorf("recover-owner: %w", err)
	}
	if _, err := fmt.Fprintf(stdout, "%s/recover#token=%s\n", origin, token); err != nil {
		return err
	}
	fmt.Fprintf(stderr, "One-time recovery link for Owner %q, valid for 15 minutes (until %s). Open it to set a new "+
		"password; every session of this Owner ends. Earlier recovery links no longer work.\n",
		string(u.Login), t.ExpiresAt.UTC().Format(time.RFC3339))
	return nil
}

func recoveryOrigin(publicURL string) (string, error) {
	first, _, _ := strings.Cut(publicURL, ",")
	if strings.TrimSpace(first) == "" {
		return defaultRecoveryOrigin, nil
	}
	if _, err := parseAudiences(first); err != nil {
		return "", err
	}
	u, _ := url.Parse(strings.TrimSpace(first)) // validated above
	return u.Scheme + "://" + u.Host, nil
}
