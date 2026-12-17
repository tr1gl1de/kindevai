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
//   - Sensitive: the grant is reusable for StepUpReuseWindow from the moment it was granted, by any scope of the
//     same family in the same session (used_at is never set), so a run of related decisions (e.g. autonomy of
//     several projects, or several L2/L3 approvals) prompts Touch ID once. It never opens another family or a
//     dangerous scope, and a dangerous grant never opens a sensitive one.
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

// stepUpPolicy is the registry entry of one scope action: its tier and, for sensitive reuse, its family — a
// sensitive grant covers only scopes of the same family (KIN-440 review: autonomy and autonomy_task are one family,
// approval its own). A dangerous action is its own family.
type stepUpPolicy struct {
	tier   StepUpTier
	family string
}

// stepUpRegistry maps each scope action ("<action>:<target>") to its tier. Owner defaults (2026-12-16): terminal,
// agent update, runner revoke, tokens/secrets and role changes are dangerous; L2/L3 approvals and autonomy changes
// are sensitive; everything that is not explicitly sensitive is dangerous.
var stepUpRegistry = map[string]stepUpPolicy{
	"account":               {TierDangerous, "account"},      // KIN-170 first password of a passwordless account
	"agent_update":          {TierDangerous, "agent_update"}, // runner agent update (one runner or "all")
	"cli_install":           {TierDangerous, "cli_install"},  // install an AI CLI on a runner
	"egress_skip":           {TierDangerous, "egress_skip"},  // KIN-289 skip the public IPv4 check
	"egress_unskip":         {TierDangerous, "egress_unskip"},
	"ghrunner_force_stop":   {TierDangerous, "ghrunner_force_stop"},
	"ghrunner_public_dind":  {TierDangerous, "ghrunner_public_dind"},
	"ghrunner_remove":       {TierDangerous, "ghrunner_remove"},
	"ghrunners_bulk":        {TierDangerous, "ghrunners_bulk"},
	"ghrunners_host_socket": {TierDangerous, "ghrunners_host_socket"},
	"ghrunners_public_dind": {TierDangerous, "ghrunners_public_dind"},
	"github_app":            {TierDangerous, "github_app"},    // KIN-280 connect a GitHub App (secrets)
	"member_starts":         {TierDangerous, "member_starts"}, // KIN-384 members may start agents
	"member_starts_notice":  {TierDangerous, "member_starts_notice"},
	"mirrors_prune":         {TierDangerous, "mirrors_prune"}, // KIN-168
	"passkey":               {TierDangerous, "passkey"},       // KIN-171/177 register, revoke
	"provision":             {TierDangerous, "provision"},     // KIN-210 SSH install
	"read_access":           {TierDangerous, "read_access"},   // KIN-329 repository read access for agents
	"review":                {TierDangerous, "review"},        // KIN-199 revoke everything selected
	"sessions":              {TierDangerous, "sessions"},      // KIN-176 end other sessions
	"telegram":              {TierDangerous, "telegram"},      // KIN-173 link Telegram to a passwordless account
	"terminal":              {TierDangerous, "terminal"},      // KIN-137 runner terminal

	// KIN-441: the remaining sensitive endpoints. Tokens, secrets, runner revoke and user/role changes are dangerous.
	"enrollment_token":        {TierDangerous, "enrollment_token"},        // create a runner enrolment token
	"enrollment_token_revoke": {TierDangerous, "enrollment_token_revoke"}, // revoke one
	"runner_revoke":           {TierDangerous, "runner_revoke"},           // revoke a runner
	"repository_remove":       {TierDangerous, "repository_remove"},       // remove a repository from a project
	"integration_remove":      {TierDangerous, "integration_remove"},      // disconnect YouTrack or GitHub
	"integration_secret":      {TierDangerous, "integration_secret"},      // YouTrack token, webhook secret, GitHub App, bot token
	"user_create":             {TierDangerous, "user_create"},
	"user_disable":            {TierDangerous, "user_disable"},
	"user_enable":             {TierDangerous, "user_enable"},
	"user_password_reset":     {TierDangerous, "user_password_reset"},
	"member_role":             {TierDangerous, "member_role"},       // add, change or remove a project member
	"approval_critical":       {TierDangerous, "approval_critical"}, // an L3 approval: single use, this approval and plan hash only
	"decision_critical":       {TierDangerous, "decision_critical"}, // KIN-480: answer an agent's decision request of an L3 task: single use, this request and option
	"runner_approve":          {TierDangerous, "runner_approve"},    // approve an enrolled runner for projects
	"runner_projects":         {TierDangerous, "runner_projects"},   // change a runner's projects
	"repository_add":          {TierDangerous, "repository_add"},    // add repositories to a project (one or a batch)
	"repository_update":       {TierDangerous, "repository_update"}, // change a repository's branches and role
	// KIN-425: approve widening lines of a repository's agent settings file: single use, these lines and hash only.
	"agent_settings_widen": {TierDangerous, "agent_settings_widen"},

	// KIN-452: the remaining security settings. Only the loosening direction asks (enabling, opening, lifting); the
	// emergency stop is a safety brake and never has a scope. Anything granting access, secrets or trust is dangerous.
	"network_profile":         {TierDangerous, "network_profile"},         // create ("new") or change a profile: proxy, credentials, egress rules
	"network_profile_delete":  {TierDangerous, "network_profile_delete"},  // delete a profile and its proxy password
	"network_assignment":      {TierDangerous, "network_assignment"},      // which profile applies to the system, a runner, project or CLI
	"invitation_create":       {TierDangerous, "invitation_create"},       // KIN-451: hands out a new account with a project role
	"invitation_revoke":       {TierDangerous, "invitation_revoke"},       // KIN-451
	"youtrack_bind":           {TierDangerous, "youtrack_bind"},           // link a project to a YouTrack project: its issues start agents
	"youtrack_user_link":      {TierDangerous, "youtrack_user_link"},      // a YouTrack login runs issues with an account's permissions
	"youtrack_user_unlink":    {TierDangerous, "youtrack_user_unlink"},    // remove that link
	"board_access":            {TierDangerous, "board_access"},            // open the YouTrack board copy to the project's members
	"ghrunners_critical_apps": {TierDangerous, "ghrunners_critical_apps"}, // clear a machine's "critical applications" protection
	"maintenance":             {TierDangerous, "maintenance"},             // lift maintenance mode ("off")
	"agent_resume":            {TierDangerous, "agent_resume"},            // turn a CLI on again for every project: lifts an emergency stop

	"agent_switch":      {TierSensitive, "autonomy"}, // KIN-452: turn a CLI on in a project (globally: agent_resume)
	"agent_binding":     {TierSensitive, "autonomy"}, // KIN-452: which CLI and model a role uses (set or reset)
	"youtrack_trigger":  {TierSensitive, "autonomy"}, // KIN-452: the YouTrack tag that starts agents
	"youtrack_autoplan": {TierSensitive, "autonomy"}, // KIN-452: intake tasks go to the AI planner at once
	"youtrack_states":   {TierSensitive, "autonomy"}, // KIN-452: which YouTrack states the platform sets
	"ghrunners_policy":  {TierSensitive, "autonomy"}, // KIN-452: weaken a machine's resource protection

	"risk_policy":      {TierSensitive, "autonomy"}, // KIN-441: a project's risk policy is part of what agents may do alone
	"merge_without_ci": {TierSensitive, "autonomy"}, // KIN-441: merge a task into dev without CI checks

	"approval":      {TierSensitive, "approval"}, // KIN-441: L2 plan approvals (L0/L1 need no step-up)
	"decision":      {TierSensitive, "approval"}, // KIN-480: answer an agent's decision request of an L2 task (as an approval)
	"autonomy":      {TierSensitive, "autonomy"}, // KIN-291 project autonomy
	"autonomy_task": {TierSensitive, "autonomy"}, // KIN-291 task autonomy
}

// StepUpActions lists every registered scope action, sorted.
func StepUpActions() []string { return slices.Sorted(maps.Keys(stepUpRegistry)) }

// StepUpActionTier returns the tier of a scope action; ok is false for an unregistered one.
func StepUpActionTier(action string) (StepUpTier, bool) {
	p, ok := stepUpRegistry[action]
	return p.tier, ok
}

// Tier is the scope's tier; an unregistered scope (only possible without NewStepUpScope) counts as dangerous.
func (s StepUpScope) Tier() StepUpTier {
	if p, ok := stepUpRegistry[s.Action()]; ok {
		return p.tier
	}
	return TierDangerous
}

// Family is the reuse family of the scope's action; an unregistered action is its own family.
func (s StepUpScope) Family() string {
	if p, ok := stepUpRegistry[s.Action()]; ok {
		return p.family
	}
	return s.Action()
}

// Tier is the tier of the grant, that of the scope it was granted for.
func (g StepUpGrant) Tier() StepUpTier { return g.Scope.Tier() }

// SingleUse reports whether using the grant uses it up (dangerous tier).
func (g StepUpGrant) SingleUse() bool { return g.Tier() != TierSensitive }

// Covers reports whether the grant allows an action of scope from the session sessionHash at now: same session,
// not expired, and either the exact scope, unused (dangerous), or a sensitive scope of the grant's own family.
func (g StepUpGrant) Covers(sessionHash []byte, scope StepUpScope, now time.Time) bool {
	if len(sessionHash) == 0 || !bytes.Equal(g.SessionHash, sessionHash) || !g.Usable(now) {
		return false
	}
	if scope.Tier() == TierSensitive {
		return g.Tier() == TierSensitive && g.Scope.Family() == scope.Family()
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
