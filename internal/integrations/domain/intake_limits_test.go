package domain

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"testing"
)

var updateGolden = flag.Bool("update", false, "rewrite the golden files in testdata/")

// KIN-409: the poll interval slider of the intake settings is built from these bounds;
// web/src/features/integrations/intakeLimits.contract.test.ts reads testdata/intake_limits.golden.json and fails when
// the web range drifts. Change the constants, the golden (go test -update) and web intakeLimits.ts together.
func TestIntakeLimitsGolden(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		seconds int
		ok      bool
	}{{MinPollSeconds, true}, {MaxPollSeconds, true}, {DefaultPollSeconds, true}, {MinPollSeconds - 1, false}, {MaxPollSeconds + 1, false}} {
		if _, err := NewPollInterval(c.seconds); (err == nil) != c.ok {
			t.Errorf("NewPollInterval(%d) = %v, want ok %v", c.seconds, err, c.ok)
		}
	}
	got, err := json.MarshalIndent(map[string]int{
		"pollSecondsMin": MinPollSeconds, "pollSecondsMax": MaxPollSeconds, "pollSecondsDefault": DefaultPollSeconds,
	}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	path := filepath.Join("testdata", "intake_limits.golden.json")
	if *updateGolden {
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run with -update to create it)", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("intake limits changed:\n%s\nwant:\n%s", got, want)
	}
}
