package domain_test

import (
	"errors"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/identity/domain"
)

// Every registered scope action has a known tier and makes a valid scope; an unregistered action does not.
func TestStepUpRegistryEveryScopeHasTier(t *testing.T) {
	t.Parallel()
	actions := domain.StepUpActions()
	if len(actions) == 0 {
		t.Fatal("empty registry")
	}
	for _, a := range actions {
		tier, ok := domain.StepUpActionTier(a)
		if !ok || (tier != domain.TierDangerous && tier != domain.TierSensitive) {
			t.Errorf("action %q: tier %q, ok %v", a, tier, ok)
		}
		sc, err := domain.NewStepUpScope(a + ":x")
		if err != nil {
			t.Errorf("action %q does not make a valid scope: %v", a, err)
			continue
		}
		if sc.Tier() != tier {
			t.Errorf("scope %q tier = %q, want %q", sc, sc.Tier(), tier)
		}
	}
	if _, ok := domain.StepUpActionTier("nope"); ok {
		t.Error("unregistered action has a tier")
	}
	if _, err := domain.NewStepUpScope("nope:x"); !errors.Is(err, domain.ErrStepUpScope) {
		t.Errorf("unregistered action: %v, want ErrStepUpScope", err)
	}
}

// Owner defaults (2026-12-16): the named dangerous actions stay single use, autonomy and approvals are sensitive.
func TestStepUpRegistryOwnerDefaults(t *testing.T) {
	t.Parallel()
	for action, want := range map[string]domain.StepUpTier{
		"terminal": domain.TierDangerous, "mirrors_prune": domain.TierDangerous, "agent_update": domain.TierDangerous,
		"review": domain.TierDangerous, "ghrunners_host_socket": domain.TierDangerous,
		"ghrunners_public_dind": domain.TierDangerous, "ghrunner_public_dind": domain.TierDangerous,
		"passkey": domain.TierDangerous, "github_app": domain.TierDangerous,
		"autonomy": domain.TierSensitive, "autonomy_task": domain.TierSensitive, "approval": domain.TierSensitive,
		// KIN-441: tokens, secrets, runner revoke and user/role changes stay single use.
		"enrollment_token": domain.TierDangerous, "enrollment_token_revoke": domain.TierDangerous,
		"runner_revoke": domain.TierDangerous, "repository_remove": domain.TierDangerous,
		"integration_remove": domain.TierDangerous, "integration_secret": domain.TierDangerous,
		"user_create": domain.TierDangerous, "user_disable": domain.TierDangerous, "user_enable": domain.TierDangerous,
		"user_password_reset": domain.TierDangerous, "member_role": domain.TierDangerous,
		"approval_critical": domain.TierDangerous, "runner_approve": domain.TierDangerous,
		"runner_projects": domain.TierDangerous, "repository_add": domain.TierDangerous,
		"repository_update": domain.TierDangerous, "risk_policy": domain.TierSensitive,
		"merge_without_ci": domain.TierSensitive,
	} {
		if got, _ := domain.StepUpActionTier(action); got != want {
			t.Errorf("%s tier = %q, want %q", action, got, want)
		}
	}
}

func TestStepUpGrantCovers(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	sess, other := []byte("session-a"), []byte("session-b")
	used := now.Add(time.Minute)
	sensitive := domain.NewStepUpGrant("g1", sess, "u1", "autonomy:p1", domain.StepUpPasskey, now)
	approval := domain.NewStepUpGrant("g3", sess, "u1", "approval:a1", domain.StepUpPasskey, now)
	dangerous := domain.NewStepUpGrant("g2", sess, "u1", "terminal:r1", domain.StepUpPasskey, now)
	usedDangerous := dangerous
	usedDangerous.UsedAt = &used
	tests := []struct {
		name  string
		g     domain.StepUpGrant
		sess  []byte
		scope domain.StepUpScope
		at    time.Duration
		want  bool
	}{
		{"sensitive reused for same scope inside window", sensitive, sess, "autonomy:p1", 4 * time.Minute, true},
		{"autonomy:A opens autonomy:B", sensitive, sess, "autonomy:p2", time.Minute, true},
		{"autonomy opens task autonomy (same family)", sensitive, sess, "autonomy_task:t9", time.Minute, true},
		{"autonomy grant does not open an approval (other family)", sensitive, sess, "approval:a1", time.Minute, false},
		{"approval grant opens another approval", approval, sess, "approval:a2", 4 * time.Minute, true},
		{"approval grant does not open autonomy", approval, sess, "autonomy:p1", time.Minute, false},
		{"approval grant expires at 5 min", approval, sess, "approval:a2", domain.StepUpReuseWindow, false},
		{"sensitive just before the window ends", sensitive, sess, "autonomy:p1", domain.StepUpReuseWindow - time.Nanosecond, true},
		{"sensitive expires at 5 min", sensitive, sess, "autonomy:p1", domain.StepUpReuseWindow, false},
		{"sensitive from another session", sensitive, other, "autonomy:p1", time.Minute, false},
		{"sensitive without a session", sensitive, nil, "autonomy:p1", time.Minute, false},
		{"sensitive never opens a dangerous scope", sensitive, sess, "terminal:r1", time.Minute, false},
		{"dangerous never opens a sensitive scope", dangerous, sess, "autonomy:p1", time.Minute, false},
		{"dangerous exact scope", dangerous, sess, "terminal:r1", time.Minute, true},
		{"dangerous other target", dangerous, sess, "terminal:r2", time.Minute, false},
		{"dangerous other action", dangerous, sess, "mirrors_prune:r1", time.Minute, false},
		{"dangerous used", usedDangerous, sess, "terminal:r1", 2 * time.Minute, false},
		{"dangerous from another session", dangerous, other, "terminal:r1", time.Minute, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := tc.g.Covers(tc.sess, tc.scope, now.Add(tc.at)); got != tc.want {
				t.Fatalf("Covers = %v, want %v", got, tc.want)
			}
		})
	}
	if sensitive.SingleUse() || !dangerous.SingleUse() {
		t.Fatal("sensitive grants are reusable, dangerous ones single use")
	}
}

func TestGrantsCoveringOrdersByExpiry(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	sess := []byte("s")
	late := domain.NewStepUpGrant("late", sess, "u1", "terminal:r1", domain.StepUpPassword, now.Add(time.Minute))
	early := domain.NewStepUpGrant("early", sess, "u1", "terminal:r1", domain.StepUpPassword, now)
	other := domain.NewStepUpGrant("other", sess, "u1", "terminal:r2", domain.StepUpPassword, now)
	got := domain.GrantsCovering([]domain.StepUpGrant{late, other, early}, sess, "terminal:r1", now.Add(2*time.Minute))
	if len(got) != 2 || got[0].ID != "early" || got[1].ID != "late" {
		t.Fatalf("GrantsCovering = %v", got)
	}
}

// Sensitive reuse is bound to the action family: autonomy and autonomy_task share one, approval is its own.
func TestStepUpRegistryFamilies(t *testing.T) {
	t.Parallel()
	for scope, want := range map[domain.StepUpScope]string{
		"autonomy:p1": "autonomy", "autonomy_task:t1": "autonomy", "approval:a1": "approval", "terminal:r1": "terminal",
		"risk_policy:p1": "autonomy", "merge_without_ci:t1": "autonomy", "approval_critical:a1.h": "approval_critical",
	} {
		if got := scope.Family(); got != want {
			t.Errorf("%s family = %q, want %q", scope, got, want)
		}
	}
	for _, a := range domain.StepUpActions() {
		sc := domain.StepUpScope(a + ":x")
		if sc.Family() == "" {
			t.Errorf("action %q has no family", a)
		}
	}
}

// KIN-441 review: an L2 approval grant is reused for the next L2 approval of the session; an L3 approval grant is
// single use and covers exactly its approval and plan hash, so a replanned or another L3 plan prompts again, and an
// L2 grant never opens an L3 approval.
func TestApprovalGrantReuseByRisk(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	sess := []byte("s")
	grant := func(scope domain.StepUpScope) domain.StepUpGrant {
		return domain.StepUpGrant{ID: "g", SessionHash: sess, Scope: scope, ExpiresAt: now.Add(5 * time.Minute)}
	}
	l2 := grant("approval:A1.h1")
	if !l2.Covers(sess, "approval:A2.h9", now) || l2.SingleUse() {
		t.Fatal("an L2 approval grant must cover the next L2 approval")
	}
	if l2.Covers(sess, "approval_critical:A1.h1", now) {
		t.Fatal("an L2 grant opened an L3 approval")
	}
	l3 := grant("approval_critical:A1.h1")
	if !l3.SingleUse() || !l3.Covers(sess, "approval_critical:A1.h1", now) {
		t.Fatal("an L3 grant must be single use for its own approval")
	}
	for _, other := range []domain.StepUpScope{"approval_critical:A1.h2", "approval_critical:A2.h1", "approval:A1.h1"} {
		if l3.Covers(sess, other, now) {
			t.Errorf("an L3 grant covered %s", other)
		}
	}
}

// KIN-452: the remaining security settings. Policy-like settings (which CLI runs, when YouTrack starts agents) are
// sensitive in the autonomy family; anything that grants access, secrets or trust is dangerous and single use.
func TestStepUpRegistryRemainingSettings(t *testing.T) {
	t.Parallel()
	for action, want := range map[string]struct {
		tier   domain.StepUpTier
		family string
	}{
		"network_profile":         {domain.TierDangerous, "network_profile"},
		"network_profile_delete":  {domain.TierDangerous, "network_profile_delete"},
		"network_assignment":      {domain.TierDangerous, "network_assignment"},
		"invitation_create":       {domain.TierDangerous, "invitation_create"},
		"invitation_revoke":       {domain.TierDangerous, "invitation_revoke"},
		"youtrack_bind":           {domain.TierDangerous, "youtrack_bind"},
		"youtrack_user_link":      {domain.TierDangerous, "youtrack_user_link"},
		"youtrack_user_unlink":    {domain.TierDangerous, "youtrack_user_unlink"},
		"board_access":            {domain.TierDangerous, "board_access"},
		"ghrunners_critical_apps": {domain.TierDangerous, "ghrunners_critical_apps"},
		"maintenance":             {domain.TierDangerous, "maintenance"},
		"telegram":                {domain.TierDangerous, "telegram"},
		"agent_switch":            {domain.TierSensitive, "autonomy"},
		"agent_resume":            {domain.TierDangerous, "agent_resume"},
		"ghrunners_policy":        {domain.TierSensitive, "autonomy"},
		"agent_binding":           {domain.TierSensitive, "autonomy"},
		"youtrack_trigger":        {domain.TierSensitive, "autonomy"},
		"youtrack_autoplan":       {domain.TierSensitive, "autonomy"},
		"youtrack_states":         {domain.TierSensitive, "autonomy"},
	} {
		tier, ok := domain.StepUpActionTier(action)
		if !ok || tier != want.tier {
			t.Errorf("%s tier = %q (registered %v), want %q", action, tier, ok, want.tier)
		}
		if got := domain.StepUpScope(action + ":x").Family(); got != want.family {
			t.Errorf("%s family = %q, want %q", action, got, want.family)
		}
	}
	if _, ok := domain.StepUpActionTier("emergency_stop"); ok {
		t.Error("the emergency stop is a safety brake: it must never have a step-up scope")
	}
}
