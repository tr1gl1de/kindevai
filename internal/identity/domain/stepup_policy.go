package domain

import (
	"bytes"
	"maps"
	"slices"
	"time"
)

// Step-up policy (KIN-440): every step-up scope action is registered here with a tier, and this registry is the
// single source for the guards (KIN-441) and the bypass matrix (KIN-445). An action that is not registered is not
// a valid scope (NewStepUpScope refuses it), so a new guarded endpoint cannot silently skip the policy.
//
//   - Dangerous: the grant allows one action of exactly its scope, once (used_at is set), as before KIN-440.
//   - Sensitive: the grant is reusable for StepUpReuseWindow from the moment it was granted, by any sensitive scope
//     of the same session (used_at is never set), so a run of related decisions prompts Touch ID once. It never
//     opens a dangerous scope, and a dangerous grant never opens a sensitive one.
//
// The tier is not stored in its own column: it is derived from the grant's stored scope through this registry
// (grants live 5 minutes, so a registry change between versions affects at most one window).

// StepUpTier is how far one step-up grant reaches.
type StepUpTier string

const (
	TierDangerous StepUpTier = "dangerous"
	TierSensitive StepUpTier = "sensitive"
)

// StepUpReuseWindow is how long a sensitive grant can be reused; it equals the grant TTL and does not slide.
const StepUpReuseWindow = StepUpGrantTTL

// stepUpRegistry maps each scope action ("<action>:<target>") to its tier. Owner defaults (2026-12-16): terminal,
// agent update, runner revoke, tokens/secrets and role changes are dangerous; L2/L3 approvals and autonomy changes
// are sensitive; everything that is not explicitly sensitive is dangerous.
var stepUpRegistry = map[string]StepUpTier{
	"account":               TierDangerous, // KIN-170 first password of a passwordless account
	"agent_update":          TierDangerous, // runner agent update (one runner or "all")
	"cli_install":           TierDangerous, // install an AI CLI on a runner
	"egress_skip":           TierDangerous, // KIN-289 skip the public IPv4 check
	"egress_unskip":         TierDangerous,
	"ghrunner_force_stop":   TierDangerous,
	"ghrunner_public_dind":  TierDangerous,
	"ghrunner_remove":       TierDangerous,
	"ghrunners_bulk":        TierDangerous,
	"ghrunners_host_socket": TierDangerous,
	"ghrunners_public_dind": TierDangerous,
	"github_app":            TierDangerous, // KIN-280 connect a GitHub App (secrets)
	"member_starts":         TierDangerous, // KIN-384 members may start agents
	"member_starts_notice":  TierDangerous,
	"mirrors_prune":         TierDangerous, // KIN-168
	"passkey":               TierDangerous, // KIN-171/177 register, revoke
	"provision":             TierDangerous, // KIN-210 SSH install
	"read_access":           TierDangerous, // KIN-329 repository read access for agents
	"review":                TierDangerous, // KIN-199 revoke everything selected
	"sessions":              TierDangerous, // KIN-176 end other sessions
	"telegram":              TierDangerous, // KIN-173 link Telegram to a passwordless account
	"terminal":              TierDangerous, // KIN-137 runner terminal

	"approval":      TierSensitive, // KIN-441: L2/L3 plan approvals (L0/L1 need no step-up)
	"autonomy":      TierSensitive, // KIN-291 project autonomy
	"autonomy_task": TierSensitive, // KIN-291 task autonomy
}

// StepUpActions lists every registered scope action, sorted.
func StepUpActions() []string { return slices.Sorted(maps.Keys(stepUpRegistry)) }

// StepUpActionTier returns the tier of a scope action; ok is false for an unregistered one.
func StepUpActionTier(action string) (StepUpTier, bool) {
	t, ok := stepUpRegistry[action]
	return t, ok
}

// Tier is the scope's tier; an unregistered scope (only possible without NewStepUpScope) counts as dangerous.
func (s StepUpScope) Tier() StepUpTier {
	if t, ok := stepUpRegistry[s.Action()]; ok {
		return t
	}
	return TierDangerous
}

// Tier is the tier of the grant, that of the scope it was granted for.
func (g StepUpGrant) Tier() StepUpTier { return g.Scope.Tier() }

// SingleUse reports whether using the grant uses it up (dangerous tier).
func (g StepUpGrant) SingleUse() bool { return g.Tier() != TierSensitive }

// Covers reports whether the grant allows an action of scope from the session sessionHash at now: same session,
// not expired, and either the exact scope, unused (dangerous), or any sensitive scope when the grant is sensitive.
func (g StepUpGrant) Covers(sessionHash []byte, scope StepUpScope, now time.Time) bool {
	if len(sessionHash) == 0 || !bytes.Equal(g.SessionHash, sessionHash) || !g.Usable(now) {
		return false
	}
	if scope.Tier() == TierSensitive {
		return g.Tier() == TierSensitive
	}
	return g.Scope == scope
}

// GrantsCovering returns the grants among grants that cover scope for the session at now, the ones expiring first
// first (so a single-use grant closest to expiry is used up before a fresher one).
func GrantsCovering(grants []StepUpGrant, sessionHash []byte, scope StepUpScope, now time.Time) []StepUpGrant {
	out := []StepUpGrant{}
	for _, g := range grants {
		if g.Covers(sessionHash, scope, now) {
			out = append(out, g)
		}
	}
	slices.SortStableFunc(out, func(a, b StepUpGrant) int { return a.ExpiresAt.Compare(b.ExpiresAt) })
	return out
}
