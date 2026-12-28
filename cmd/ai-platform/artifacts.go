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

// Agent artifacts (KIN-131): files an attempt returns, uploaded by the runner to POST /runner/outputs and stored
// under <data>/artifacts/outputs (so `ai-platform export` archives them), bounded by their own quota (separate from
// the attachments'); a sweep removes files without a row and, with a retention, older artifacts.

// ArtifactsDir is the artifacts' directory below the data directory.
const ArtifactsDir = "artifacts/outputs"

// artifactSweepEvery is how often the artifact sweep runs.
const artifactSweepEvery = 10 * time.Minute

// maxArtifactRetentionDays bounds --artifacts-retention-days (10 years).
const maxArtifactRetentionDays = 3650

type artifactFlags struct {
	quotaMB, retentionDays *int64
	shares                 *bool
	sharesEnv              string
}

// artifactConfig is what the artifact flags set.
type artifactConfig struct {
	Limits    workflow.ArtifactLimits
	Retention time.Duration // 0: kept with their task
	Shares    bool          // KIN-133 external share links
}

// addArtifactFlags declares --artifacts-quota-mb (KINDEV_ARTIFACTS_QUOTA_MB; 0 = no quota) and
// --artifacts-retention-days (KINDEV_ARTIFACTS_RETENTION_DAYS; 0 = kept with their task or project).
func addArtifactFlags(fset *flag.FlagSet, getenv func(string) string) artifactFlags {
	envInt := func(key string, def int64) int64 {
		if s := getenv(key); s != "" {
			v, err := strconv.ParseInt(s, 10, 64)
			if err != nil {
				return -1 // refused by config()
			}
			return v
		}
		return def
	}
	return artifactFlags{
		quotaMB: fset.Int64("artifacts-quota-mb", envInt("KINDEV_ARTIFACTS_QUOTA_MB", workflow.DefaultArtifactLimits().Quota>>20),
			"total size of agent artifacts stored on this Control Plane, in MiB (0 = no quota)"),
		retentionDays: fset.Int64("artifacts-retention-days", envInt("KINDEV_ARTIFACTS_RETENTION_DAYS", 0),
			"delete agent artifacts older than this many days (0 = keep them with their task or project)"),
		shares: fset.Bool("artifact-shares", envBool(getenv("KINDEV_ARTIFACT_SHARES"), true),
			"allow external one-time/TTL share links to agent artifacts at <public-url>/s/<token> (KIN-133)"),
		sharesEnv: getenv("KINDEV_ARTIFACT_SHARES"),
	}
}

func (f artifactFlags) config() (artifactConfig, error) {
	c := artifactConfig{Limits: workflow.DefaultArtifactLimits(), Shares: *f.shares}
	if _, err := strconv.ParseBool(f.sharesEnv); f.sharesEnv != "" && err != nil {
		return c, fmt.Errorf("KINDEV_ARTIFACT_SHARES: must be true or false")
	}
	if *f.quotaMB < 0 || *f.quotaMB > maxAttachmentQuotaMB {
		return c, fmt.Errorf("--artifacts-quota-mb: must be 0..%d", maxAttachmentQuotaMB)
	}
	if *f.retentionDays < 0 || *f.retentionDays > maxArtifactRetentionDays {
		return c, fmt.Errorf("--artifacts-retention-days: must be 0..%d", maxArtifactRetentionDays)
	}
	c.Limits.Quota = *f.quotaMB << 20
	c.Retention = time.Duration(*f.retentionDays) * 24 * time.Hour
	return c, c.Limits.Validate()
}

// wireArtifacts turns on agent artifacts: their store, the upload endpoint on the runner files handler, the upload
// token execution.assign of a CLI attempt gets right before it is sent, and the Storage Overview's count.
func wireArtifacts(wf *workflowapp.Service, inst *bootstrap.Installation, cfg artifactConfig, ch *runnersapp.Channel,
	files *runnerfiles.Handler, tel *runnersapp.Telemetry) {
	wf.Artifacts = workflowdb.New(inst.DB)
	wf.ArtifactFiles = attachfs.Store{Root: inst.Dir.Join(ArtifactsDir)}
	wf.ArtifactLimits, wf.ArtifactRetention = cfg.Limits, cfg.Retention
	wf.ArtifactUploads = workflowapp.NewArtifactGate()
	wf.ArtifactDownloads = workflowapp.NewArtifactDownloads() // KIN-198
	files.Outputs = wf
	attachOutputsToken(ch, files.Signer)
	if tel != nil {
		tel.Artifacts = func(ctx context.Context) (runnersapp.ArtifactStorage, error) {
			u, err := wf.ArtifactStorage(ctx)
			return runnersapp.ArtifactStorage{UsedBytes: u.Bytes, Files: u.Files, QuotaBytes: u.QuotaBytes}, err
		}
	}
}

// attachOutputsToken completes a CLI attempt's execution.assign right before it is sent on the runner's session:
// the upload token of its artifacts, bound to that runner and attempt (never stored in the command log).
func attachOutputsToken(ch *runnersapp.Channel, signer *runnerfiles.Signer) {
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
		if !protocol.CLIAdapter(a.Adapter) {
			return body, nil
		}
		a.OutputsToken = signer.SignOutputs(runnerID, a.Step, a.Fence)
		return json.Marshal(a)
	}
}

// startArtifactSweep runs the artifact sweep every `every` until stop.
func startArtifactSweep(ctx context.Context, wf *workflowapp.Service, every time.Duration, logger *slog.Logger) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Go(func() {
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			if n, err := wf.SweepArtifacts(ctx); err != nil && ctx.Err() == nil {
				logger.Error("artifact sweep", "err", err)
			} else if n > 0 {
				logger.Info("artifact sweep", "removed", n)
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

// envBool is an environment switch: def when unset or malformed (config() refuses a malformed one).
func envBool(s string, def bool) bool {
	if b, err := strconv.ParseBool(s); err == nil {
		return b
	}
	return def
}
