package main

import "testing"

// KIN-537: KINDEV_RUNNER_SLOT_CEILING unset uses the default; set but empty or not a number is a startup error naming it.
func TestSlotCeilingFromEnvRefusesAnUnparsableValue(t *testing.T) {
	const name = "KINDEV_RUNNER_SLOT_CEILING"
	if n, err := slotCeilingFromEnv(); err != nil || n != 6 {
		t.Fatalf("unset: %d %v", n, err)
	}
	for _, bad := range []string{"", "six", "6x"} {
		t.Setenv(name, bad)
		if _, err := slotCeilingFromEnv(); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	t.Setenv(name, " 9 ")
	if n, err := slotCeilingFromEnv(); err != nil || n != 9 {
		t.Fatalf("9: %d %v", n, err)
	}
}
