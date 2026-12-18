package domain

import (
	"reflect"
	"testing"
)

func ids(waves [][]WaveTask) [][]int {
	out := [][]int{}
	for _, w := range waves {
		r := []int{}
		for _, t := range w {
			r = append(r, t.Number)
		}
		out = append(out, r)
	}
	return out
}

func TestPlanWaves(t *testing.T) {
	a := func(n, prio int, repos, areas []string, mig bool) WaveTask {
		return WaveTask{Number: n, Priority: prio, Repos: repos, Areas: areas, Migration: mig}
	}
	tests := []struct {
		name     string
		tasks    []WaveTask
		inFlight []WaveTask
		max      int
		want     [][]int
	}{
		{"disjoint areas share a wave", []WaveTask{a(1, 0, []string{"r"}, []string{"x"}, false), a(2, 0, []string{"r"}, []string{"y"}, false)}, nil, 5, [][]int{{1, 2}}},
		{"same repo same area splits", []WaveTask{a(1, 0, []string{"r"}, []string{"x"}, false), a(2, 0, []string{"r"}, []string{"x"}, false)}, nil, 5, [][]int{{1}, {2}}},
		{"different repos never conflict", []WaveTask{a(1, 0, []string{"r1"}, []string{"x"}, false), a(2, 0, []string{"r2"}, []string{"x"}, false)}, nil, 5, [][]int{{1, 2}}},
		{"undeclared conflicts with everything in repo", []WaveTask{a(1, 0, []string{"r"}, nil, false), a(2, 0, []string{"r"}, []string{"y"}, false), a(3, 0, []string{"q"}, []string{"y"}, false)}, nil, 5, [][]int{{1, 3}, {2}}},
		{"one migration per wave", []WaveTask{a(1, 0, []string{"r"}, []string{"x"}, true), a(2, 0, []string{"q"}, []string{"y"}, true), a(3, 0, []string{"s"}, []string{"z"}, false)}, nil, 5, [][]int{{1, 3}, {2}}},
		{"in-flight migration counts", []WaveTask{a(2, 0, []string{"q"}, []string{"y"}, true), a(3, 0, []string{"s"}, []string{"z"}, false)}, []WaveTask{a(9, 0, []string{"r"}, []string{"x"}, true)}, 5, [][]int{{3}, {2}}},
		{"in-flight overlap blocks first wave", []WaveTask{a(2, 0, []string{"r"}, []string{"x"}, false), a(3, 0, []string{"r"}, []string{"y"}, false)}, []WaveTask{a(9, 0, []string{"r"}, []string{"x"}, false)}, 5, [][]int{{3}, {2}}},
		{"width bound", []WaveTask{a(1, 0, []string{"a"}, []string{"x"}, false), a(2, 0, []string{"b"}, []string{"x"}, false), a(3, 0, []string{"c"}, []string{"x"}, false)}, nil, 2, [][]int{{1, 2}, {3}}},
		{"priority then FIFO", []WaveTask{a(5, 1, []string{"r"}, []string{"x"}, false), a(4, 1, []string{"r"}, []string{"x"}, false), a(9, 0, []string{"r"}, []string{"x"}, false)}, nil, 5, [][]int{{9}, {4}, {5}}},
		{"port collision n mod 800", []WaveTask{a(1, 0, []string{"a"}, []string{"x"}, false), a(801, 0, []string{"b"}, []string{"y"}, false)}, nil, 5, [][]int{{1}, {801}}},
		{"port collision with in-flight", []WaveTask{a(801, 0, []string{"b"}, []string{"y"}, false)}, []WaveTask{a(1, 0, []string{"a"}, []string{"x"}, false)}, 5, [][]int{{}, {801}}},
		{"in-flight count caps wave 1", []WaveTask{a(1, 0, []string{"a"}, []string{"x"}, false), a(2, 0, []string{"b"}, []string{"x"}, false), a(3, 0, []string{"c"}, []string{"x"}, false)}, []WaveTask{a(9, 0, []string{"z"}, []string{"x"}, false)}, 2, [][]int{{1}, {2, 3}}},
		{"no free slot gives empty wave 1 then later waves", []WaveTask{a(1, 0, []string{"a"}, []string{"x"}, false)}, []WaveTask{a(9, 0, []string{"z"}, []string{"x"}, false)}, 1, [][]int{{}, {1}}},
		{"empty repos conflicts with a repo task", []WaveTask{a(1, 0, nil, []string{"x"}, false), a(2, 0, []string{"r"}, []string{"x"}, false)}, nil, 5, [][]int{{1}, {2}}},
		{"both empty repos conflict", []WaveTask{a(1, 0, nil, []string{"x"}, false), a(2, 0, nil, []string{"x"}, false)}, nil, 5, [][]int{{1}, {2}}},
		{"negative number port slot", []WaveTask{a(-1, 0, []string{"a"}, []string{"x"}, false), a(799, 0, []string{"b"}, []string{"y"}, false)}, nil, 5, [][]int{{-1}, {799}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ids(PlanWaves(tc.tasks, tc.inFlight, tc.max))
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %v want %v", got, tc.want)
			}
		})
	}
}

func TestPlanWavesDeterministicAndNonPositiveMax(t *testing.T) {
	tasks := []WaveTask{{Number: 2, Repos: []string{"r"}}, {Number: 1, Repos: []string{"r"}}}
	if got := ids(PlanWaves(tasks, nil, 0)); !reflect.DeepEqual(got, [][]int{{1}, {2}}) {
		t.Fatalf("got %v", got)
	}
	if tasks[0].Number != 2 {
		t.Fatal("input mutated")
	}
}
