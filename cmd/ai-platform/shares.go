package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	identityapp "github.com/tr1gl1de/kindevai/internal/identity/app"
	identity "github.com/tr1gl1de/kindevai/internal/identity/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	"github.com/tr1gl1de/kindevai/internal/platform/ratelimit"
	"github.com/tr1gl1de/kindevai/internal/server"
	workflowhttp "github.com/tr1gl1de/kindevai/internal/workflow/adapters/httpapi"
	workflowdb "github.com/tr1gl1de/kindevai/internal/workflow/adapters/sqlite"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// Artifact share links (KIN-133): external one-time/TTL links to one agent artifact, served at /s/{token} on the
// first --public-url origin. --artifact-shares (KINDEV_ARTIFACT_SHARES, default on) turns them off: no new links,
// every existing link answers 410.

// shareRequestsPerMinute bounds the requests to /s/ per client address.
const shareRequestsPerMinute = 30

// shareLinkBase is the origin links are built on: the first --public-url origin when it is HTTPS (or plain HTTP on
// a loopback host, for local use); "" otherwise, which refuses new links (public_url_required).
func shareLinkBase(publicURL string) string {
	base := taskLinkBase(publicURL)
	if base == "" {
		return ""
	}
	u, err := url.Parse(base)
	if err != nil {
		return ""
	}
	if u.Scheme == "https" {
		return base
	}
	host := u.Hostname()
	if ip := net.ParseIP(host); host == "localhost" || (ip != nil && ip.IsLoopback()) {
		return base
	}
	return ""
}

// shareAccounts tells the workflow whether a link's creator still has an active account (identity context).
type shareAccounts struct{ users identityapp.UserRepository }

func (a shareAccounts) SharePrincipal(ctx context.Context, userID string) (auth.Principal, error) {
	u, err := a.users.ByID(ctx, userID)
	if errors.Is(err, identity.ErrNotFound) {
		return auth.Principal{}, workflow.ErrNotFound
	}
	if err != nil {
		return auth.Principal{}, err
	}
	if u.Disabled {
		return auth.Principal{}, workflow.ErrNotFound
	}
	return auth.Principal{UserID: u.ID, Login: string(u.Login), Owner: u.Role == identity.RoleOwner}, nil
}

// wireShares turns on share links (when enabled) and rate limits /s/ on the task API.
func wireShares(wf *workflowapp.Service, inst *bootstrap.Installation, users identityapp.UserRepository,
	tasks server.Module, enabled bool, publicURL string) error {
	h, ok := tasks.(*workflowhttp.Handler)
	if !ok { // never serve /s/ without its per-address limit
		return fmt.Errorf("share links: the task API is a %T, not the workflow handler", tasks)
	}
	h.ShareLimiter = ratelimit.New(ratelimit.Config{Burst: shareRequestsPerMinute, Every: time.Minute, MaxKeys: 10_000},
		time.Now)
	if !enabled {
		return nil
	}
	wf.Shares = workflowdb.New(inst.DB)
	wf.ShareLinkBase = strings.TrimRight(shareLinkBase(publicURL), "/")
	wf.ShareAccounts = shareAccounts{users}
	return nil
}
