package domain

import (
	"errors"
	"testing"
	"time"
)

func TestWithAgent(t *testing.T) {
	t.Parallel()
	c, err := NewCapabilities("linux", "amd64", false, false, nil, time.Unix(0, 0))
	if err != nil {
		t.Fatal(err)
	}
	got, err := c.WithAgent(" 1.4.0 ", []string{"execution.cancel", "execution.assign"})
	if err != nil {
		t.Fatal(err)
	}
	if got.AgentVersion != "1.4.0" || len(got.Commands) != 2 || got.Commands[0] != "execution.assign" {
		t.Fatalf("WithAgent = %q %v", got.AgentVersion, got.Commands)
	}
	legacy, err := c.WithAgent("", nil)
	if err != nil || legacy.Commands != nil {
		t.Fatalf("a legacy report keeps Commands nil: %v, %v", legacy.Commands, err)
	}
	var ve *ValidationError
	if _, err := c.WithAgent("1.0\x00", nil); !errors.As(err, &ve) || ve.Field != "agentVersion" {
		t.Fatalf("control character: %v", err)
	}
	if _, err := c.WithAgent("1.0.0", []string{"BAD KIND"}); !errors.As(err, &ve) || ve.Field != "commands" {
		t.Fatalf("bad kind: %v", err)
	}
}

func TestAgentStatus(t *testing.T) {
	t.Parallel()
	caps := func(v string) *Capabilities { return &Capabilities{AgentVersion: v} }
	for _, tc := range []struct {
		name string
		cp   string
		caps *Capabilities
		want AgentStatus
	}{
		{"same release", "1.4.0", caps("1.4.0"), AgentCurrent},
		{"v prefix", "v1.4.0", caps("1.4.0"), AgentCurrent},
		{"older patch", "1.4.1", caps("1.4.0"), AgentOutdated},
		{"older minor", "1.10.0", caps("1.9.9"), AgentOutdated},
		{"newer", "1.4.0", caps("2.0.0"), AgentNewer},
		{"predates version reporting", "1.4.0", caps(""), AgentOutdated},
		{"never connected", "1.4.0", nil, AgentUnknown},
		{"dev control plane", "dev", caps("1.4.0"), AgentUnknown},
		{"dev agent", "1.4.0", caps("dev-abc1234"), AgentUnknown},
		{"pre-release is not a release", "1.4.0-rc1", caps("1.4.0"), AgentUnknown},
	} {
		if got := AgentStatusOf(tc.caps, tc.cp); got != tc.want {
			t.Errorf("%s: AgentStatusOf = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestParseRelease(t *testing.T) {
	t.Parallel()
	if r, ok := ParseRelease("v1.2.3"); !ok || r != (Release{1, 2, 3}) {
		t.Fatalf("ParseRelease = %v %v", r, ok)
	}
	for _, bad := range []string{"", "1.2", "1.2.3.4", "01.2.3", "1.2.x", "dev", "1.2.3-rc1", "99999999999.0.0"} {
		if _, ok := ParseRelease(bad); ok {
			t.Errorf("ParseRelease(%q) accepted", bad)
		}
	}
}
