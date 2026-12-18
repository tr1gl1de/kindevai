package domain

import (
	"strings"
	"testing"
	"time"
)

// AC (KIN-482): the agent's recommended option is taken only for a choice that has one, at L0/L1, while the request
// is open and not past its expiry; never for a confirmation or on L2/L3 (where the owner's answer needs a step-up).
func TestTheRecommendedOptionIsTakenOnlyWhereTheOwnerNeedsNoStepUp(t *testing.T) {
	t.Parallel()
	for _, risk := range []Risk{RiskL0, RiskL1} {
		d := openDecision(t)
		if !d.TakeRecommended(risk, t0.Add(time.Minute)) {
			t.Fatalf("%s: not taken", risk)
		}
		if d.State != DecisionAnswered || d.Choice != "sqlite" || !d.Auto || d.AnsweredBy != "" || d.ClosedAt == nil {
			t.Fatalf("%s: %+v", risk, d)
		}
		if d.TakeRecommended(risk, t0.Add(time.Minute)) {
			t.Fatalf("%s: taken twice", risk)
		}
	}
	for _, risk := range []Risk{RiskL2, RiskL3, ""} {
		if d := openDecision(t); d.TakeRecommended(risk, t0) || d.State != DecisionOpen || d.Auto {
			t.Fatalf("%s: %+v", risk, d)
		}
	}
	confirm, err := ParseDecisionRequest([]byte(`{"version":1,"kind":"confirm","question":"Drop it?"}`))
	if err != nil {
		t.Fatal(err)
	}
	confirm.Recommended = DecisionConfirmID // even if a request ever carried one
	if d := NewDecision("d2", DecisionRef{StepID: "s1", Fence: 1}, confirm, t0, time.Hour); d.TakeRecommended(RiskL0, t0) {
		t.Fatal("a confirmation was taken")
	}
	none := openDecision(t)
	none.Request.Recommended = ""
	if none.TakeRecommended(RiskL0, t0) {
		t.Fatal("taken without a recommendation")
	}
	if late := openDecision(t); late.TakeRecommended(RiskL0, t0.Add(time.Hour)) {
		t.Fatal("taken past the expiry")
	}
	if c := openDecision(t); !c.Cancel("x", t0) || c.TakeRecommended(RiskL0, t0) {
		t.Fatal("a cancelled request was taken")
	}
}

// AC (KIN-482): the resumed attempt's prompt says the recommended option was taken by the owner's setting, not that
// the owner chose it.
func TestTheTakenRecommendationIsNotTheOwnersAnswerInThePrompt(t *testing.T) {
	t.Parallel()
	d := openDecision(t)
	if !d.TakeRecommended(RiskL1, t0) {
		t.Fatal("not taken")
	}
	got := DecisionAnswersBlock([]Decision{d}, 4<<10)
	if strings.Contains(got, "The owner chose") || !strings.Contains(got, `your recommended option "sqlite" ("SQLite") was taken`) {
		t.Fatalf("prompt %s", got)
	}
}
