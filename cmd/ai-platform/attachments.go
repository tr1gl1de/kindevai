package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	"github.com/tr1gl1de/kindevai/internal/workflow/adapters/attachfs"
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

// wireAttachments turns on plan chat attachments (with wirePlanner's discussion).
func wireAttachments(wf *workflowapp.Service, inst *bootstrap.Installation, lim workflow.AttachmentLimits) {
	wf.Attachments = workflowdb.New(inst.DB)
	wf.AttachmentFiles = attachfs.Store{Root: inst.Dir.Join(attachfs.Dir)}
	wf.AttachmentLimits = lim
	wf.Uploads = workflowapp.NewUploadGate()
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
