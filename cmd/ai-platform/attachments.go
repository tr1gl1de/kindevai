package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	runnersapp "github.com/tr1gl1de/kindevai/internal/runners/app"
	runners "github.com/tr1gl1de/kindevai/internal/runners/domain"
	"github.com/tr1gl1de/kindevai/internal/workflow/adapters/attachfs"
	"github.com/tr1gl1de/kindevai/internal/workflow/adapters/runnerfiles"
	workflowdb "github.com/tr1gl1de/kindevai/internal/workflow/adapters/sqlite"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// Plan chat attachments (KIN-123): stored under <data>/artifacts/attachments (so `ai-platform export` archives
// them), bounded by the installation's quota; a sweep removes expired drafts, files without a row and (KIN-229) the
// files of finished tasks and sent files past the maximum age.

// attachmentSweepEvery is how often the sweep runs.
const attachmentSweepEvery = 10 * time.Minute

// maxAttachmentQuotaMB bounds the flag (1 TiB).
const maxAttachmentQuotaMB = 1 << 20

// Retention flag bounds (KIN-229): the grace after a task finished (or failed, KIN-256) up to 30 days, the maximum
// age up to 10 years.
const (
	maxAttachmentTerminalGrace = 30 * 24 * time.Hour
	maxAttachmentMaxAgeDays    = 3650
)

type attachmentFlags struct {
	quotaMB, maxAgeDays *int64
	grace, failedGrace  *time.Duration
	badEnv              string // an environment value that does not parse
}

// addAttachmentFlags declares --attachments-quota-mb (KINDEV_ATTACHMENTS_QUOTA_MB): the total size of stored
// attachments, 0 turns uploads off; and the retention (KIN-229): --attachments-terminal-grace
// (KINDEV_ATTACHMENTS_TERMINAL_GRACE, a duration; 0 = with the next sweep), --attachments-failed-grace
// (KINDEV_ATTACHMENTS_FAILED_GRACE, KIN-256: a FAILED task's files, default 7 days; 0 = the terminal grace) and
// --attachments-max-age-days (KINDEV_ATTACHMENTS_MAX_AGE_DAYS; 0 = off).
func addAttachmentFlags(fset *flag.FlagSet, getenv func(string) string) attachmentFlags {
	d := workflow.DefaultAttachmentLimits()
	var f attachmentFlags
	envInt := func(key string, def int64) int64 {
		s := getenv(key)
		if s == "" {
			return def
		}
		v, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			f.badEnv = key
			return def
		}
		return v
	}
	envDuration := func(key string, def time.Duration) time.Duration {
		s := getenv(key)
		if s == "" {
			return def
		}
		if v, err := time.ParseDuration(s); err == nil {
			return v
		}
		if v, err := strconv.ParseInt(s, 10, 64); err == nil && v == 0 {
			return 0
		}
		f.badEnv = key
		return def
	}
	f.quotaMB = fset.Int64("attachments-quota-mb", envInt("KINDEV_ATTACHMENTS_QUOTA_MB", d.Quota>>20),
		"total size of plan chat attachments stored on this Control Plane, in MiB (0 turns uploads off)")
	f.grace = fset.Duration("attachments-terminal-grace", envDuration("KINDEV_ATTACHMENTS_TERMINAL_GRACE", d.TerminalGrace),
		"remove a COMPLETED or CANCELLED task's plan chat attachment files this long after it finished (0 = with the next sweep)")
	f.failedGrace = fset.Duration("attachments-failed-grace", envDuration("KINDEV_ATTACHMENTS_FAILED_GRACE", d.FailedGrace),
		"remove a FAILED task's plan chat attachment files this long after it failed, unless it is retried (0 = the terminal grace)")
	f.maxAgeDays = fset.Int64("attachments-max-age-days", envInt("KINDEV_ATTACHMENTS_MAX_AGE_DAYS", int64(d.MaxAge/(24*time.Hour))),
		"remove sent plan chat attachment files older than this many days while their task goes on (0 = off)")
	return f
}

func (f attachmentFlags) limits() (workflow.AttachmentLimits, error) {
	l := workflow.DefaultAttachmentLimits()
	switch {
	case f.badEnv != "":
		return l, fmt.Errorf("%s: not a valid value", f.badEnv)
	case *f.quotaMB < 0 || *f.quotaMB > maxAttachmentQuotaMB:
		return l, fmt.Errorf("--attachments-quota-mb: must be 0..%d", maxAttachmentQuotaMB)
	case *f.grace < 0 || *f.grace > maxAttachmentTerminalGrace:
		return l, fmt.Errorf("--attachments-terminal-grace: must be 0..%s", maxAttachmentTerminalGrace)
	case *f.failedGrace < 0 || *f.failedGrace > maxAttachmentTerminalGrace:
		return l, fmt.Errorf("--attachments-failed-grace: must be 0..%s", maxAttachmentTerminalGrace)
	case *f.maxAgeDays < 0 || *f.maxAgeDays > maxAttachmentMaxAgeDays:
		return l, fmt.Errorf("--attachments-max-age-days: must be 0..%d", maxAttachmentMaxAgeDays)
	}
	l.Quota = *f.quotaMB << 20
	l.TerminalGrace = *f.grace
	l.FailedGrace = *f.failedGrace
	l.MaxAge = time.Duration(*f.maxAgeDays) * 24 * time.Hour
	return l, l.Validate()
}

// RunnerTokenKey names the installation's key that signs runner attachment and upload tokens (KIN-132): stored
// sealed with the master key, so an attempt started before a restart can still upload its artifacts.
const RunnerTokenKey = "runner_token_key"

// wireAttachments turns on plan chat attachments (with wirePlanner's discussion) and their delivery to runners
// (KIN-124): the download endpoint and the tokens execution.assign gets right before it is sent.
func wireAttachments(wf *workflowapp.Service, inst *bootstrap.Installation, lim workflow.AttachmentLimits,
	ch *runnersapp.Channel, logger *slog.Logger) (*runnerfiles.Handler, error) {
	wf.Attachments = workflowdb.New(inst.DB)
	wf.AttachmentFiles = attachfs.Store{Root: inst.Dir.Join(attachfs.Dir)}
	wf.AttachmentLimits = lim
	wf.Uploads = workflowapp.NewUploadGate()
	key, err := inst.SealedKey(context.Background(), RunnerTokenKey)
	if err != nil {
		return nil, err
	}
	signer, err := runnerfiles.NewSignerKey(key)
	if err != nil {
		return nil, err
	}
	attachAttachmentTokens(ch, signer)
	return &runnerfiles.Handler{Signer: signer, Attachments: wf, Logger: logger}, nil
}

// attachAttachmentTokens completes execution.assign right before it is sent on the runner's session: a download
// token per attachment, bound to that runner and attempt (never stored in the command log, like the git token).
func attachAttachmentTokens(ch *runnersapp.Channel, signer *runnerfiles.Signer) {
	prev := ch.Prepare
	ch.Prepare = func(ctx context.Context, runnerID string, q runners.QueuedCommand) (json.RawMessage, error) {
		body := q.Body
		if prev != nil {
			b, err := prev(ctx, runnerID, q)
			if err != nil {
				return nil, err
			}
			body = b
		}
		if q.Kind != protocol.CommandAssign {
			return body, nil
		}
		var a protocol.Assign
		if err := json.Unmarshal(body, &a); err != nil {
			return nil, fmt.Errorf("decoding %s: %w", q.Kind, err)
		}
		if len(a.Attachments) == 0 {
			return body, nil
		}
		for i := range a.Attachments {
			a.Attachments[i].Token = signer.Sign(runnerID, a.Step, a.Fence, a.Attachments[i].ID)
		}
		return json.Marshal(a)
	}
}

// logKeptAttachments says at start that files from before the retention rules will go, and when (KIN-297); the panel
// shows it on the Overview.
func logKeptAttachments(ctx context.Context, wf *workflowapp.Service, logger *slog.Logger) {
	k, err := wf.KeptAttachments(ctx)
	if err != nil {
		logger.Error("reading kept attachments", "err", err)
		return
	}
	if k.Files > 0 {
		logger.Warn("plan chat files from before the retention rules are kept until the date below; then the rules apply "+
			"(files of finished tasks are removed): save the ones you need", "files", k.Files, "bytes", k.Bytes,
			"until", k.Until.Format(time.RFC3339))
	}
}

// startAttachmentSweep runs the retention sweeps (the plan chat's files, the cards', KIN-250, then the runners' CLI
// sessions, KIN-239) every `every` until stop.
func startAttachmentSweep(ctx context.Context, every time.Duration, logger *slog.Logger, sweeps ...func(context.Context) (int, error)) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Go(func() {
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			for _, sweep := range sweeps {
				if n, err := sweep(ctx); err != nil && ctx.Err() == nil {
					logger.Error("retention sweep", "err", err)
				} else if n > 0 {
					logger.Info("retention sweep", "removed", n)
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	})
	return func() { cancel(); wg.Wait() }
}
