package main

import (
	"testing"
)

// KIN-218: the demo's Linux runners report node metrics so the Servers pages show a live machine on stage; the macOS
// one has no collector (unknown, not zeros), like a real one.
func TestDemoNodeMetricsAreValidAndLinuxOnly(t *testing.T) {
	t.Parallel()
	linux := 0
	for _, r := range demoOnlineHosts() {
		m := demoNodeMetrics(r, true)
		if r.OS != "linux" {
			if m != nil {
				t.Errorf("%s (%s) reports metrics; only Linux runners collect them", r.Host, r.OS)
			}
			continue
		}
		linux++
		if m == nil {
			t.Fatalf("%s reports no metrics", r.Host)
		}
		if err := m.Validate(); err != nil {
			t.Errorf("%s metrics invalid: %v", r.Host, err)
		}
		if m.Hardware == nil || m.AI == nil || m.CPU == nil || m.Memory == nil || len(m.Filesystems) == 0 {
			t.Errorf("%s metrics miss a source the Servers page shows: %+v", r.Host, m)
		}
		if again := demoNodeMetrics(r, false); again == nil || again.Hardware != nil {
			t.Errorf("%s resends its hardware on every sample", r.Host)
		}
	}
	if linux == 0 {
		t.Fatal("no Linux demo runner reports metrics")
	}
}
