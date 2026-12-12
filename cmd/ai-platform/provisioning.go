package main

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	provhttp "github.com/tr1gl1de/kindevai/internal/provisioning/adapters/httpapi"
	"github.com/tr1gl1de/kindevai/internal/provisioning/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/provisioning/adapters/sshhost"
	provapp "github.com/tr1gl1de/kindevai/internal/provisioning/app"
	runnershttp "github.com/tr1gl1de/kindevai/internal/runners/adapters/httpapi"
	runnersapp "github.com/tr1gl1de/kindevai/internal/runners/app"
	"github.com/tr1gl1de/kindevai/internal/server"
)

// newProvisioning wires SSH provisioning (KIN-210): the Owner adds a server by address and SSH credentials, the
// Control Plane checks it and installs Docker and the runner there with a one-time enrollment token. Jobs left
// unfinished by a previous process fail at start-up: their credentials were only in its memory.
func newProvisioning(ctx context.Context, inst *bootstrap.Installation, audit *auditModule, stepUp provhttp.StepUpFunc,
	modules []server.Module, publicURL string, logger *slog.Logger) (*provhttp.Handler, error) {
	repo := sqlite.New(inst.DB)
	svc := &provapp.Service{KnownHosts: repo, Jobs: repo, Net: sshhost.Connector{}, Audit: audit.Service,
		Server: taskLinkBase(publicURL), Version: version, Installer: kindevai.InstallScript,
		Now: time.Now, NewID: func() string { return strings.ToLower(rand.Text()) }, Logger: logger}
	for _, m := range modules {
		if h, ok := m.(*runnershttp.Handler); ok {
			svc.Tokens = enrollmentTokens{h.Service}
		}
	}
	if svc.Tokens == nil {
		return nil, errors.New("provisioning: the runners module is not wired")
	}
	if err := svc.Recover(ctx); err != nil {
		return nil, err
	}
	return &provhttp.Handler{Service: svc, StepUp: stepUp, Logger: logger}, nil
}

// enrollmentTokens issues the provisioned runner's one-time token through the runners context.
type enrollmentTokens struct{ svc *runnersapp.Service }

func (e enrollmentTokens) IssueEnrollmentToken(ctx context.Context, actor auth.Principal) (string, []byte, error) {
	tok, plain, err := e.svc.CreateToken(ctx, actor)
	if err != nil {
		return "", nil, err
	}
	return tok.ID, []byte(plain), nil
}

func (e enrollmentTokens) RevokeEnrollmentToken(ctx context.Context, actor auth.Principal, id string) error {
	return e.svc.RevokeToken(ctx, actor, id)
}
