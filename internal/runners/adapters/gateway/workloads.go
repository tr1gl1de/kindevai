package gateway

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runners/app"
)

// WorkloadsSink takes the CI workloads messages of an agent (the ghrunners context, KIN-214). runnerID is the
// authenticated session's runner: an agent reports and asks only for itself.
type WorkloadsSink interface {
	Status(ctx context.Context, runnerID string, s protocol.WorkloadsStatus) error
	RecordLogs(ctx context.Context, runnerID string, l protocol.WorkloadsLogs) error
	TokenRequest(ctx context.Context, runnerID string, r protocol.WorkloadsTokenRequest) error
	LabelsRequest(ctx context.Context, runnerID string, r protocol.WorkloadsLabelsRequest) error
}

// WorkloadsMessages handles runner.workloads.status, runner.workloads.logs, workloads.token.request and
// workloads.labels.request (KIN-208 contracts): decoded leniently, validated strictly (an invalid payload closes the
// connection with CloseProtocolError). Handling them makes runner.authorized grant protocol.GrantWorkloads. A
// failure to store is logged and keeps the connection.
func WorkloadsMessages(sink WorkloadsSink, logger *slog.Logger) map[string]MessageFunc {
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	// A failure on the Control Plane's side is logged; the connection stays.
	kept := func(s app.Session, typ string, err error) {
		if err != nil {
			logger.Error("handling a workloads message", "runner", s.RunnerID, "type", typ, "err", err)
		}
	}
	return map[string]MessageFunc{
		protocol.TypeWorkloadsStatus: func(ctx context.Context, s app.Session, env protocol.Envelope) error {
			var m protocol.WorkloadsStatus
			if err := decodeValid(env, &m); err != nil {
				return err
			}
			kept(s, env.Type, sink.Status(ctx, s.RunnerID, m))
			return nil
		},
		protocol.TypeWorkloadsLogs: func(ctx context.Context, s app.Session, env protocol.Envelope) error {
			var m protocol.WorkloadsLogs
			if err := decodeValid(env, &m); err != nil {
				return err
			}
			kept(s, env.Type, sink.RecordLogs(ctx, s.RunnerID, m))
			return nil
		},
		protocol.TypeWorkloadsTokenRequest: func(ctx context.Context, s app.Session, env protocol.Envelope) error {
			var m protocol.WorkloadsTokenRequest
			if err := decodeValid(env, &m); err != nil {
				return err
			}
			kept(s, env.Type, sink.TokenRequest(ctx, s.RunnerID, m))
			return nil
		},
		protocol.TypeWorkloadsLabelsRequest: func(ctx context.Context, s app.Session, env protocol.Envelope) error {
			var m protocol.WorkloadsLabelsRequest
			if err := decodeValid(env, &m); err != nil {
				return err
			}
			kept(s, env.Type, sink.LabelsRequest(ctx, s.RunnerID, m))
			return nil
		},
	}
}

// validator is a workloads message with its contract check.
type validator interface{ Validate() error }

// decodeValid decodes env into v and checks it against the contract.
func decodeValid(env protocol.Envelope, v validator) error {
	if err := decode(env.Payload, v); err != nil {
		return err
	}
	if err := v.Validate(); err != nil {
		return fmt.Errorf("%s: %w", env.Type, err)
	}
	return nil
}
