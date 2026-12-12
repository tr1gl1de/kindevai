package gateway

import (
	"context"
	"log/slog"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runners/app"
)

// CLIStatusRecorder keeps a runner's validated CLI sign-in status (app.CLIStatuses).
type CLIStatusRecorder interface {
	Record(runnerID string, st protocol.CLIStatus)
}

// CLIInstallObserver records the outcome of a CLI install (app.CLIInstalls, KIN-290).
type CLIInstallObserver interface {
	Observe(ctx context.Context, runnerID string, s protocol.CLIInstallState) error
}

// CLIStatusMessages handles runner.cli.status (KIN-281). It is optional telemetry: a payload this Control Plane does
// not accept is logged (without its content) and dropped, the connection stays. installs nil: installs are not observed.
func CLIStatusMessages(rec CLIStatusRecorder, installs CLIInstallObserver, logger *slog.Logger) map[string]MessageFunc {
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	return map[string]MessageFunc{
		protocol.TypeCLIStatus: func(ctx context.Context, s app.Session, env protocol.Envelope) error {
			var st protocol.CLIStatus
			err := decode(env.Payload, &st)
			if err == nil {
				st = st.Normalized()
				err = st.Validate()
			}
			if err != nil {
				logger.Warn("dropping runner CLI status", "runner", s.RunnerID, "err", err)
				return nil
			}
			if st.Install != nil && installs != nil { // before the status shows, so the outcome is there with it
				if err := installs.Observe(ctx, s.RunnerID, *st.Install); err != nil {
					logger.Error("recording a CLI install's outcome", "runner", s.RunnerID, "err", err)
				}
			}
			rec.Record(s.RunnerID, st)
			return nil
		},
	}
}
