package cliagent

import (
	"bufio"
	"bytes"
	"encoding/json"
	"maps"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
	limits "github.com/tr1gl1de/kindevai/internal/runner/usage/domain"
)

// CLI usage limits (KIN-141, KB KIN-A-29 §4). What each CLI exposes, as verified:
//
//   - Claude Code stream-json (recorded with 2.1.331): `{"type":"rate_limit_event","rate_limit_info":{"status",
//     "resetsAt","rateLimitType","utilization"?,"overageStatus",…,"unifiedWindows":{"five_hour":{"utilization":0.68,
//     "resetsAt":…,"status":…},"seven_day":{…}}}}` — utilization is a fraction, resetsAt unix seconds.
//   - Claude Code `claude -p /usage` (2.1.337): a local command (no model call: num_turns 0, total_cost_usd 0, zero
//     tokens) whose assistant line carries `usage_report.rate_limits.limits[{kind: session|weekly_all|weekly_scoped,
//     percent, resets_at (RFC 3339), scope.model.display_name}]`.
//   - Codex (not installed on the development runner: the fixtures follow its RateLimitSnapshot): a token_count
//     event with `rate_limits{primary,secondary:{used_percent, window_minutes, resets_at | resets_in_seconds},
//     plan_type}` — in `exec --json` wrapped in "msg", in the session rollout in "payload" with a "timestamp".
//
// Only the numbers, times and validated labels are taken; every other field (headers, emails, tokens, overage
// details) is ignored, and unknown fields never fail a line.

// UsageExtract turns one output line into a usage observation (ok false for any other line); now stamps it when
// the line carries no time of its own.
type UsageExtract func(line []byte, now time.Time, source string) (limits.Snapshot, bool)

// UsageExtractor is the extractor of an agent's output (nil for an agent without one).
func UsageExtractor(agent string) UsageExtract {
	switch agent {
	case domain.AgentClaude:
		return claudeUsage
	case domain.AgentCodex:
		return codexUsage
	}
	return nil
}

// percent rounds to hundredths, so 0.68 reads 68, not 68.00000000000001.
func percent(v float64) float64 { return math.Round(v*100) / 100 }

func unixTime(sec int64) time.Time {
	if sec <= 0 {
		return time.Time{}
	}
	return time.Unix(sec, 0).UTC()
}

type claudeWindow struct {
	Utilization *float64 `json:"utilization"`
	ResetsAt    int64    `json:"resetsAt"`
	Status      string   `json:"status"`
}

type claudeUsageLine struct {
	Type      string `json:"type"`
	RateLimit *struct {
		claudeWindow
		Type    string                  `json:"rateLimitType"`
		Unified map[string]claudeWindow `json:"unifiedWindows"`
	} `json:"rate_limit_info"`
	Report *struct {
		RateLimits *struct {
			Limits []struct {
				Kind     string   `json:"kind"`
				Percent  *float64 `json:"percent"`
				ResetsAt string   `json:"resets_at"`
				Scope    *struct {
					Model *struct {
						Name string `json:"display_name"`
					} `json:"model"`
				} `json:"scope"`
			} `json:"limits"`
		} `json:"rate_limits"`
	} `json:"usage_report"`
}

func claudeUsage(line []byte, now time.Time, source string) (limits.Snapshot, bool) {
	if !bytes.Contains(line, []byte(`rate_limit`)) {
		return limits.Snapshot{}, false
	}
	var l claudeUsageLine
	if json.Unmarshal(line, &l) != nil {
		return limits.Snapshot{}, false
	}
	s := limits.Snapshot{CLI: domain.AgentClaude, ObservedAt: now, Source: source}
	switch {
	case l.Type == "rate_limit_event" && l.RateLimit != nil:
		r := l.RateLimit
		s.Status = r.Status
		if len(r.Unified) > 0 {
			for _, kind := range slices.Sorted(maps.Keys(r.Unified)) {
				w := r.Unified[kind]
				if w.Utilization != nil {
					s.Windows = append(s.Windows, limits.Window{Kind: kind, UsedPercent: percent(*w.Utilization * 100),
						ResetsAt: unixTime(w.ResetsAt)})
				}
			}
		} else if r.Type != "" {
			w := limits.Window{Kind: r.Type, ResetsAt: unixTime(r.ResetsAt)}
			switch {
			case r.Utilization != nil:
				w.UsedPercent = percent(*r.Utilization * 100)
			case r.Status == limits.StatusRejected:
				w.UsedPercent = 100
			default:
				return limits.Snapshot{}, false // allowed, with no figure: nothing to report
			}
			s.Windows = append(s.Windows, w)
		}
	case l.Type == "assistant" && l.Report != nil && l.Report.RateLimits != nil:
		for _, lim := range l.Report.RateLimits.Limits {
			kind := claudeReportKind(lim.Kind, lim.Scope)
			if kind == "" || lim.Percent == nil {
				continue
			}
			w := limits.Window{Kind: kind, UsedPercent: percent(*lim.Percent)}
			if t, err := time.Parse(time.RFC3339Nano, lim.ResetsAt); err == nil {
				w.ResetsAt = t.UTC()
			}
			s.Windows = append(s.Windows, w)
		}
	default:
		return limits.Snapshot{}, false
	}
	return s, len(s.Windows) > 0
}

var modelWord = regexp.MustCompile(`^[A-Za-z0-9]{1,24}$`)

// claudeReportKind maps a /usage limit to the stream's window kinds: session → five_hour, weekly_all → seven_day,
// weekly_scoped to a model → seven_day_<model> (seven_day_opus, …); other kinds keep their name.
func claudeReportKind(kind string, scope *struct {
	Model *struct {
		Name string `json:"display_name"`
	} `json:"model"`
}) string {
	switch kind {
	case "session":
		return "five_hour"
	case "weekly_all":
		return "seven_day"
	case "weekly_scoped":
		if scope == nil || scope.Model == nil || !modelWord.MatchString(scope.Model.Name) {
			return ""
		}
		return "seven_day_" + strings.ToLower(scope.Model.Name)
	}
	return kind
}

type codexWindow struct {
	UsedPercent     *float64 `json:"used_percent"`
	WindowMinutes   int      `json:"window_minutes"`
	ResetsAt        int64    `json:"resets_at"`
	ResetsInSeconds int64    `json:"resets_in_seconds"`
}

type codexRateLimits struct {
	Primary   *codexWindow `json:"primary"`
	Secondary *codexWindow `json:"secondary"`
	PlanType  string       `json:"plan_type"`
}

type codexTokenCount struct {
	Type       string           `json:"type"`
	RateLimits *codexRateLimits `json:"rate_limits"`
}

type codexUsageLine struct {
	Timestamp string `json:"timestamp"`
	codexTokenCount
	Msg     *codexTokenCount `json:"msg"`
	Payload *codexTokenCount `json:"payload"`
}

func codexUsage(line []byte, now time.Time, source string) (limits.Snapshot, bool) {
	if !bytes.Contains(line, []byte(`rate_limits`)) {
		return limits.Snapshot{}, false
	}
	var l codexUsageLine
	if json.Unmarshal(line, &l) != nil {
		return limits.Snapshot{}, false
	}
	var rl *codexRateLimits
	for _, tc := range []*codexTokenCount{&l.codexTokenCount, l.Msg, l.Payload} {
		if tc != nil && tc.Type == "token_count" && tc.RateLimits != nil {
			rl = tc.RateLimits
			break
		}
	}
	if rl == nil {
		return limits.Snapshot{}, false
	}
	at := now
	if t, err := time.Parse(time.RFC3339Nano, l.Timestamp); err == nil && !t.After(now) {
		at = t.UTC()
	}
	s := limits.Snapshot{CLI: domain.AgentCodex, Account: strings.ToLower(rl.PlanType), ObservedAt: at, Source: source}
	for i, w := range []*codexWindow{rl.Primary, rl.Secondary} {
		if w == nil || w.UsedPercent == nil {
			continue
		}
		cw := limits.Window{Kind: codexKind(i, w.WindowMinutes), UsedPercent: percent(*w.UsedPercent), Minutes: w.WindowMinutes,
			ResetsAt: unixTime(w.ResetsAt)}
		if cw.ResetsAt.IsZero() && w.ResetsInSeconds > 0 {
			cw.ResetsAt = at.Add(time.Duration(w.ResetsInSeconds) * time.Second)
		}
		s.Windows = append(s.Windows, cw)
	}
	return s, len(s.Windows) > 0
}

// codexKind names a Codex window by its length (the 5-hour and the weekly windows of a ChatGPT plan), else by its
// place.
func codexKind(i, minutes int) string {
	switch minutes {
	case 300:
		return "five_hour"
	case 7 * 24 * 60:
		return "seven_day"
	}
	return []string{"primary", "secondary"}[i]
}

// UsageReport is what a `claude -p /usage` run printed: the snapshot (ok when it had limits) and whether the run
// provably spent nothing (a local command: no turns, zero cost, zero tokens).
type UsageReport struct {
	Snapshot limits.Snapshot
	OK       bool
	ZeroCost bool
	// Spent: the result shows turns, cost or tokens: the run reached the model.
	Spent bool
}

// ClaudeUsageReport reads the stream-json output of `claude -p /usage`.
func ClaudeUsageReport(out []byte) UsageReport {
	var r UsageReport
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(nil, DefaultMaxLine)
	for sc.Scan() {
		if s, ok := claudeUsage(sc.Bytes(), time.Now(), limits.SourceProbe); ok {
			r.Snapshot, r.OK = s, true
			continue
		}
		var res struct {
			Type  string   `json:"type"`
			Local string   `json:"local_command"`
			Turns *int     `json:"num_turns"`
			Cost  *float64 `json:"total_cost_usd"`
			Usage *struct {
				Input      int64 `json:"input_tokens"`
				Output     int64 `json:"output_tokens"`
				CacheRead  int64 `json:"cache_read_input_tokens"`
				CacheWrite int64 `json:"cache_creation_input_tokens"`
			} `json:"usage"`
		}
		if json.Unmarshal(sc.Bytes(), &res) != nil || res.Type != "result" {
			continue
		}
		tokens := res.Usage != nil && (res.Usage.Input != 0 || res.Usage.Output != 0 || res.Usage.CacheRead != 0 ||
			res.Usage.CacheWrite != 0)
		r.Spent = tokens || (res.Turns != nil && *res.Turns > 0) || (res.Cost != nil && *res.Cost > 0)
		r.ZeroCost = !r.Spent && res.Local == "usage" && res.Turns != nil && res.Cost != nil && res.Usage != nil
	}
	return r
}
