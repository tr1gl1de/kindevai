package protocol

import "testing"

// KIN-418/KIN-419: a chat turn or a token budget never goes to a runner that did not advertise execution.assign.chat
// (an older runner would run it as a writing attempt without a cap); other assignments go as before.
func TestChatAssignmentNeedsTheCapability(t *testing.T) {
	t.Parallel()
	current := []string{CommandAssign, CommandCancel, CapabilityChat}
	older := []string{CommandAssign, CommandCancel, CapabilityMerge}
	cases := []struct {
		name       string
		a          Assign
		advertised []string
		want       bool
	}{
		{"chat turn to a current runner", Assign{Role: RoleChat, MaxTokens: 200_000}, current, true},
		{"chat turn to an older runner", Assign{Role: RoleChat}, older, false},
		{"chat turn to a runner that advertised nothing", Assign{Role: RoleChat}, nil, false},
		{"token budget to an older runner", Assign{Role: "planner", MaxTokens: 10}, older, false},
		{"implementer to an older runner", Assign{Role: "implementer"}, older, true},
		{"implementer to a legacy runner", Assign{Role: "implementer"}, nil, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if got := c.a.Sendable(c.advertised); got != c.want {
				t.Fatalf("Sendable = %v, want %v", got, c.want)
			}
		})
	}
}
