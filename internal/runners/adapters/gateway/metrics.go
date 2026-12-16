package gateway

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runners/app"
)

// MetricsRecorder stores a runner's validated node metrics (app.NodeMetrics).
type MetricsRecorder interface {
	Record(ctx context.Context, runnerID string, m protocol.Metrics) error
}

// MetricsMessages handles runner.metrics (KIN-209): decoded leniently, validated strictly (protocol.Metrics.Validate;
// an invalid payload closes the connection with CloseProtocolError). A failure to store is logged and keeps the
// connection.
func MetricsMessages(rec MetricsRecorder, logger *slog.Logger) map[string]MessageFunc {
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	return map[string]MessageFunc{
		protocol.TypeMetrics: func(ctx context.Context, s app.Session, env protocol.Envelope) error {
			var m protocol.Metrics
			if err := decode(env.Payload, &m); err != nil {
				return err
			}
			if err := m.Validate(); err != nil {
				return fmt.Errorf("%s: %w", env.Type, err)
			}
			if err := rec.Record(ctx, s.RunnerID, m); err != nil {
				logger.Error("storing runner metrics", "runner", s.RunnerID, "err", err)
			}
			return nil
		},
	}
}

// grantTypes maps each grant of runner.authorized to the messages that need it: the Control Plane grants what it
// handles (all of them), so a runner never sends a type this Control Plane would close the connection for (KB
// KIN-A-18).
var grantTypes = map[string][]string{
	protocol.GrantAnswer:       {protocol.TypeAnswer},       // KIN-420
	protocol.GrantCLIStatus:    {protocol.TypeCLIStatus},    // KIN-281
	protocol.GrantEgressStatus: {protocol.TypeEgressStatus}, // KIN-289
	protocol.GrantMetrics:      {protocol.TypeMetrics},
	protocol.GrantThinking:     {protocol.TypeThinking}, // KIN-371
	protocol.GrantWorkloads: {protocol.TypeWorkloadsStatus, protocol.TypeWorkloadsLogs, protocol.TypeWorkloadsTokenRequest,
		protocol.TypeWorkloadsLabelsRequest}, // KIN-214
}

// grants lists the grants whose message types are all handled, sorted; never nil.
func grants(messages map[string]MessageFunc) []string {
	out := []string{}
	for _, g := range slices.Sorted(maps.Keys(grantTypes)) {
		if !slices.ContainsFunc(grantTypes[g], func(typ string) bool { _, ok := messages[typ]; return !ok }) {
			out = append(out, g)
		}
	}
	return out
}
