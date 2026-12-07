package protocol

// CLI usage limits (KIN-141, KB KIN-A-29 §4). The runner reports what it last saw of each AI CLI's subscription
// limit windows on runner.heartbeat (Heartbeat.Usage: sent when it changed, and on the first heartbeat of a link);
// a Control Plane that predates it ignores the field. Nothing in it is a credential: numbers, times and short
// validated labels only.

// CommandUsageRefresh asks the runner to refresh a CLI's usage without spending model tokens (body: UsageRefresh).
// The runner rate-limits it (at least UsageRefreshMinSeconds per CLI) and answers on a later heartbeat; an older
// runner acknowledges and ignores it.
const CommandUsageRefresh = "cli.usage_refresh"

// UsageRefreshMinSeconds is the least time between two refreshes of one CLI.
const UsageRefreshMinSeconds = 300

// Bounds of Heartbeat.Usage.
const (
	MaxUsageSnapshots = 4
	MaxUsageWindows   = 8
)

// UsageRefresh is the body of cli.usage_refresh; an empty CLI refreshes every CLI of the runner.
type UsageRefresh struct {
	CLI string `json:"cli,omitempty"`
}

// UsageWindow is one limit window of a CLI.
type UsageWindow struct {
	Kind          string  `json:"kind"`                    // five_hour, seven_day, seven_day_opus, …
	UsedPercent   float64 `json:"usedPercent"`             // 0..100
	ResetsAt      string  `json:"resetsAt,omitempty"`      // RFC 3339, as the CLI's vendor said; empty: unknown
	WindowMinutes int     `json:"windowMinutes,omitempty"` // the window's length when the CLI says so
}

// UsageSnapshot is a CLI's limit windows as last observed. ObservedAt is the runner's clock and informational;
// AgeSeconds (how long before the heartbeat it was observed) is what the Control Plane trusts.
type UsageSnapshot struct {
	CLI        string        `json:"cli"`               // claude, codex
	Account    string        `json:"account,omitempty"` // a plan label when the CLI exposes one; never an email
	Windows    []UsageWindow `json:"windows"`
	Status     string        `json:"status"` // allowed, allowed_warning, rejected
	ObservedAt string        `json:"observedAt"`
	AgeSeconds int64         `json:"ageSeconds"`
	Source     string        `json:"source"` // stream, rollout, probe
}
