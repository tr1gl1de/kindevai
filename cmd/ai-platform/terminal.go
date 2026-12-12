package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	runnersgw "github.com/tr1gl1de/kindevai/internal/runners/adapters/gateway"
	runnersdb "github.com/tr1gl1de/kindevai/internal/runners/adapters/sqlite"
	runnersapp "github.com/tr1gl1de/kindevai/internal/runners/app"
	runners "github.com/tr1gl1de/kindevai/internal/runners/domain"
	terminalhttp "github.com/tr1gl1de/kindevai/internal/runners/terminal/adapters/httpapi"
	"github.com/tr1gl1de/kindevai/internal/runners/terminal/adapters/keystore"
	"github.com/tr1gl1de/kindevai/internal/runners/terminal/adapters/recording"
	terminalapp "github.com/tr1gl1de/kindevai/internal/runners/terminal/app"
	terminal "github.com/tr1gl1de/kindevai/internal/runners/terminal/domain"
)

// Runner terminal broker (KIN-139, KB KIN-A-29 §3): Owner-only sessions behind a step-up, relayed over the runner's
// WSS, audited, optionally recorded. This file is the only wiring of the broker (isolation_test.go).

// terminalSweepEvery is how often expired recordings are removed.
const terminalSweepEvery = time.Hour

// maxTerminalRetentionDays bounds --terminal-recording-retention-days.
const maxTerminalRetentionDays = 3650

type terminalFlags struct {
	record        *bool
	retentionDays *int
}

// addTerminalFlags declares --terminal-recording (KINDEV_TERMINAL_RECORDING, default off) and
// --terminal-recording-retention-days (KINDEV_TERMINAL_RECORDING_RETENTION_DAYS, default 30).
func addTerminalFlags(fset *flag.FlagSet, getenv func(string) string) terminalFlags {
	rec, _ := strconv.ParseBool(getenv("KINDEV_TERMINAL_RECORDING"))
	days := int(recording.DefaultRetention / (24 * time.Hour))
	if s := getenv("KINDEV_TERMINAL_RECORDING_RETENTION_DAYS"); s != "" {
		if v, err := strconv.Atoi(s); err == nil {
			days = v
		} else {
			days = -1 // refused by validate()
		}
	}
	return terminalFlags{
		record: fset.Bool("terminal-recording", rec,
			"record runner terminal sessions (output only, asciicast v2) under <data-dir>/artifacts/terminal"),
		retentionDays: fset.Int("terminal-recording-retention-days", days, "days terminal recordings are kept"),
	}
}

func (f terminalFlags) validate() error {
	if *f.retentionDays < 1 || *f.retentionDays > maxTerminalRetentionDays {
		return fmt.Errorf("--terminal-recording-retention-days: must be 1..%d", maxTerminalRetentionDays)
	}
	return nil
}

type terminalModule struct {
	HTTP       *terminalhttp.Handler
	broker     *terminalapp.Broker
	recordings *recording.Store
}

// newTerminal wires the broker into the runner gateway: the terminal key in runner.authorized, the runner's
// terminal.output/terminal.exit, its capabilities.terminal and its link. stepUp guards opening a session;
// publicOrigins (--public-url, normalised) are accepted as the page's origin besides the request's Host (KIN-140).
func newTerminal(ctx context.Context, inst *bootstrap.Installation, msg *messagingModule, audit *auditModule,
	gw *runnersgw.Handler, stepUp terminalhttp.StepUpFunc, flags terminalFlags, publicOrigins []string,
	logger *slog.Logger) (*terminalModule, error) {
	key, err := keystore.LoadOrCreate(ctx, inst.DB, inst.Box, rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("terminal signing key: %w", err)
	}
	m := &terminalModule{}
	if *flags.record {
		m.recordings = &recording.Store{Root: inst.Dir.Join(recording.Dir),
			Retention: time.Duration(*flags.retentionDays) * 24 * time.Hour, Now: time.Now, Logger: logger}
	}
	m.broker = &terminalapp.Broker{
		Key:     key,
		Runners: approvedRunners{runnersdb.New(inst.DB)},
		Events: terminalapp.AuditEvents{Tx: db.Transactor{DB: inst.DB}, Audit: audit.Service,
			Outbox: msg.Outbox},
		Now:    time.Now,
		NewID:  rand.Text,
		Logger: logger,
	}
	if m.recordings != nil {
		m.broker.Recorder = m.recordings
	}
	m.HTTP = &terminalhttp.Handler{Broker: m.broker, StepUp: stepUp, Recordings: m.recordings,
		PublicOrigins: publicOrigins, Logger: logger}
	if err := attachTerminal(gw, m.broker, keystore.PublicKey(key)); err != nil {
		return nil, err
	}
	return m, nil
}

// attachTerminal routes the runner side of the terminal through the gateway.
func attachTerminal(gw *runnersgw.Handler, b *terminalapp.Broker, publicKey string) error {
	gw.TerminalKey = publicKey
	link := func(s runnersapp.Session) terminalapp.Link {
		return terminalapp.Link{RunnerID: s.RunnerID, Connection: s.ID, Send: s.Send}
	}
	if gw.Messages == nil {
		gw.Messages = map[string]runnersgw.MessageFunc{}
	}
	// A well-formed terminal message never closes the runner's link; output for no open session is ignored.
	gw.Messages[protocol.TypeTerminalOutput] = func(_ context.Context, s runnersapp.Session, env protocol.Envelope) error {
		var o protocol.TerminalOutput
		if err := json.Unmarshal(env.Payload, &o); err != nil {
			return fmt.Errorf("decoding terminal.output: %w", err)
		}
		b.HandleOutput(link(s), o)
		return nil
	}
	gw.Messages[protocol.TypeTerminalExit] = func(_ context.Context, s runnersapp.Session, env protocol.Envelope) error {
		var e protocol.TerminalExit
		if err := json.Unmarshal(env.Payload, &e); err != nil {
			return fmt.Errorf("decoding terminal.exit: %w", err)
		}
		b.HandleExit(link(s), e)
		return nil
	}
	prev := gw.Messages[protocol.TypeCapabilities]
	if prev == nil { // wired before telemetry: every runner would look terminal-less
		return errors.New("terminal wiring: the gateway has no capabilities handler yet")
	}
	gw.Messages[protocol.TypeCapabilities] = func(ctx context.Context, s runnersapp.Session, env protocol.Envelope) error {
		if err := prev(ctx, s, env); err != nil {
			return err
		}
		var c protocol.Capabilities
		if json.Unmarshal(env.Payload, &c) == nil {
			b.SetTerminal(s.RunnerID, s.ID, c.Terminal)
		}
		return nil
	}
	gw.Sessions = append(gw.Sessions, func(ctx context.Context, s runnersapp.Session) { b.Attach(ctx, link(s)) })
	return nil
}

// start enforces the session limits and sweeps expired recordings until ctx ends; stop waits for both.
func (m *terminalModule) start(ctx context.Context, logger *slog.Logger) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Go(func() { m.broker.Run(ctx) })
	if m.recordings != nil {
		wg.Go(func() {
			t := time.NewTicker(terminalSweepEvery)
			defer t.Stop()
			for {
				if err := m.recordings.Sweep(); err != nil {
					logger.Warn("terminal recording retention", "err", err)
				}
				select {
				case <-ctx.Done():
					return
				case <-t.C:
				}
			}
		})
	}
	return func() { cancel(); wg.Wait() }
}

// approvedRunners answers the broker from the runners store.
type approvedRunners struct{ repo *runnersdb.Repository }

func (a approvedRunners) Approved(ctx context.Context, id string) (bool, error) {
	r, err := a.repo.Runner(ctx, id)
	if errors.Is(err, runners.ErrNotFound) {
		return false, terminal.ErrNotFound
	}
	if err != nil {
		return false, err
	}
	return r.Status == runners.StatusApproved, nil
}
