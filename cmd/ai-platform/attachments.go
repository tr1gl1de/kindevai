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
// them), bounded by the installation's quota; a sweep removes expired drafts and files without a row.

// attachmentSweepEvery is how often the sweep runs.
const attachmentSweepEvery = 10 * time.Minute

// maxAttachmentQuotaMB bounds the flag (1 TiB).
const maxAttachmentQuotaMB = 1 << 20

type attachmentFlags struct{ quotaMB *int64 }

// addAttachmentFlags declares --attachments-quota-mb (KINDEV_ATTACHMENTS_QUOTA_MB): the total size of stored
// attachments; 0 turns uploads off.
func addAttachmentFlags(fset *flag.FlagSet, getenv func(string) string) attachmentFlags {
	def := workflow.DefaultAttachmentLimits().Quota >> 20
	if s := getenv("KINDEV_ATTACHMENTS_QUOTA_MB"); s != "" {
		if v, err := strconv.ParseInt(s, 10, 64); err == nil {
			def = v
		} else {
			def = -1 // refused by limits()
		}
	}
	return attachmentFlags{quotaMB: fset.Int64("attachments-quota-mb", def,
		"total size of plan chat attachments stored on this Control Plane, in MiB (0 turns uploads off)")}
}

func (f attachmentFlags) limits() (workflow.AttachmentLimits, error) {
	l := workflow.DefaultAttachmentLimits()
	if *f.quotaMB < 0 || *f.quotaMB > maxAttachmentQuotaMB {
		return l, fmt.Errorf("--attachments-quota-mb: must be 0..%d", maxAttachmentQuotaMB)
	}
	l.Quota = *f.quotaMB << 20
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

// startAttachmentSweep runs the attachment sweep every `every` until stop.
func startAttachmentSweep(ctx context.Context, wf *workflowapp.Service, every time.Duration, logger *slog.Logger) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Go(func() {
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			if n, err := wf.SweepAttachments(ctx); err != nil && ctx.Err() == nil {
				logger.Error("attachment sweep", "err", err)
			} else if n > 0 {
				logger.Info("attachment sweep", "removed", n)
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
