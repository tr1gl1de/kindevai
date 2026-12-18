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

// KIN-408: the Owner's parallel-step limit as the web slider offers it is pinned by
// testdata/parallel_steps.golden.json, read by web/src/features/runners/parallel.contract.test.ts. The lowest value is
// 1: 0 clears the limit, which the API takes as null. Change SetMaxParallelSteps, the golden (go test -update) and
// web/src/features/runners/parallel.ts together.
func TestParallelStepsContract(t *testing.T) {
	t.Parallel()
	accepts := func(n int) bool { r := Runner{Status: StatusApproved}; return r.SetMaxParallelSteps(n, 0) == nil }
	top := 0
	for n := 1; n <= 1000; n++ {
		if accepts(n) {
			top = n
		}
	}
	if !accepts(1) || accepts(-1) {
		t.Fatal("the lowest Owner value is not 1")
	}
	got, err := json.MarshalIndent(map[string]int{"min": 1, "max": top, "step": 1}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	path := filepath.Join("testdata", "parallel_steps.golden.json")
	if *updateGolden {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("parallel_steps.golden.json changed (go test -update), and the web range with it:\n%s", got)
	}
}
