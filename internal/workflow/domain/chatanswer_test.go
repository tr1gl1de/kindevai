package domain

import "testing"

// AC (KIN-498): only a choice of an L0/L1 plan may be answered by a button in a chat; L2/L3 need a step-up
// (KIN-480) and a confirmation is always answered in the app.
func TestOnlyAnL0OrL1ChoiceIsAnswerableInAChat(t *testing.T) {
	t.Parallel()
	choice := openDecision(t).Request
	confirm, err := ParseDecisionRequest([]byte(`{"version":1,"kind":"confirm","question":"Drop it?"}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		req  DecisionRequest
		risk Risk
		want bool
	}{
		{choice, RiskL0, true}, {choice, RiskL1, true}, {choice, RiskL2, false}, {choice, RiskL3, false}, {choice, "", false},
		{confirm, RiskL0, false}, {confirm, RiskL1, false}, {confirm, RiskL3, false},
	} {
		if got := c.req.AnswerableInChat(c.risk); got != c.want {
			t.Errorf("%s at %q: %v, want %v", c.req.Kind, c.risk, got, c.want)
		}
	}
}
