package main

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/connection/app"
	workspaceapp "github.com/tr1gl1de/kindevai/internal/runner/workspace/app"
)

// mirrorPruner handles mirrors.prune (KIN-168): the runner deletes unused mirrors under its own data dir, never a
// --repo-seed checkout. The seeds are compared in every spelling a symlinked data dir or seed path can take.
func mirrorPruner(ctx context.Context, w sessionWorkspaces, dataDir string, logger *slog.Logger) *workspaceapp.Pruner {
	return &workspaceapp.Pruner{Manager: w.m, Seeds: seedPaths(w, dataDir), Logger: logger, Context: ctx}
}

func seedPaths(w sessionWorkspaces, dataDir string) []string {
	data, rdata := filepath.Clean(dataDir), resolved(dataDir)
	var out []string
	for _, r := range w.git.Seeds.Repositories() {
		p := w.git.Seeds.For(r)
		rp := resolved(p)
		out = append(out, p, rp)
		if rest, ok := strings.CutPrefix(rp, rdata); ok && rdata != data {
			out = append(out, data+rest) // the resolved seed as seen through the data dir's own spelling
		}
	}
	return out
}

// withMirrors lets the pruner take mirrors.prune before the next handler.
func withMirrors(p *workspaceapp.Pruner, next app.CommandFunc) app.CommandFunc {
	return func(ctx context.Context, c protocol.Command) error {
		if err := p.Command(ctx, c); !errors.Is(err, workspaceapp.ErrNotPruneCommand) {
			return err
		}
		return next(ctx, c)
	}
}

// mirrorsLink sends prune results on every authorized link.
type mirrorsLink struct{ p *workspaceapp.Pruner }

var _ app.LinkHandler = mirrorsLink{}

func (m mirrorsLink) Serve(ctx context.Context, c app.Conn) error { return m.p.Serve(ctx, c) }

func (mirrorsLink) Handle(context.Context, app.Conn, protocol.Envelope) (bool, error) {
	return false, nil
}
