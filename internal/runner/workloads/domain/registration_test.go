package domain

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestRegisterCmdKeepsTheTokenOutOfArgv(t *testing.T) {
	t.Parallel()
	r := Registration{URL: "https://github.com/acme/app", Name: "kdv-n1-ab12", Labels: []string{"linux", "big"}, WorkDir: WorkDir}
	cmd, err := RegisterCmd(r)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(cmd, " ")
	for _, want := range []string{"--unattended", "--replace", "--disableupdate", "--no-default-labels", "./config.sh"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("register command lacks %s: %q", want, joined)
		}
	}
	// URL, name, labels and work dir are positional arguments of the script, never spliced into it.
	if got := cmd[len(cmd)-4:]; !slices.Equal(got, []string{r.URL, r.Name, "linux,big", WorkDir}) {
		t.Fatalf("args = %q", got)
	}
	if strings.Contains(cmd[2], "acme") {
		t.Fatal("untrusted values spliced into the script")
	}
	env := TokenEnv("tok-123")
	if !slices.Equal(env, []string{"ACTIONS_RUNNER_INPUT_TOKEN=tok-123"}) {
		t.Fatalf("env = %q", env)
	}
}

func TestRegisterCmdRefusesBadInput(t *testing.T) {
	t.Parallel()
	ok := Registration{URL: "https://github.com/acme/app", Name: "kdv-n1", Labels: []string{"a"}, WorkDir: WorkDir}
	for name, mut := range map[string]func(*Registration){
		"url":       func(r *Registration) { r.URL = "http://evil/acme/app" },
		"name":      func(r *Registration) { r.Name = "-x" },
		"no labels": func(r *Registration) { r.Labels = nil },
		"comma":     func(r *Registration) { r.Labels = []string{"a,b"} },
		"work dir":  func(r *Registration) { r.WorkDir = "rel" },
	} {
		r := ok
		mut(&r)
		if _, err := RegisterCmd(r); !errors.Is(err, ErrInvalidSpec) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestRunnerCmdWaitsForRegistrationThenExecs(t *testing.T) {
	t.Parallel()
	cmd := RunnerCmd(nil)
	if cmd[0] != "bash" || !strings.Contains(cmd[2], HoldFile) || !strings.Contains(cmd[2], "exec \"$@\"") {
		t.Fatalf("cmd = %q", cmd)
	}
	if !slices.Equal(cmd[len(cmd)-1:], []string{"./run.sh"}) {
		t.Fatalf("default program = %q", cmd[3:])
	}
	if got := RunnerCmd([]string{"sleep", "infinity"}); !slices.Equal(got[len(got)-2:], []string{"sleep", "infinity"}) {
		t.Fatalf("custom program = %q", got)
	}
}

func TestParseRunnerFile(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		in   string
		id   int64
		fail bool
	}{
		{`{"agentId": 42, "agentName": "kdv"}`, 42, false},
		{"\ufeff{\"agentId\":7}", 7, false},
		{`{"agentName": "x"}`, 0, true},
		{`{"agentId": -1}`, 0, true},
		{`nope`, 0, true},
	} {
		id, err := ParseRunnerFile([]byte(tc.in))
		if tc.fail != (err != nil) || id != tc.id {
			t.Errorf("ParseRunnerFile(%q) = %d, %v", tc.in, id, err)
		}
	}
}

func TestBusyFromProcesses(t *testing.T) {
	t.Parallel()
	if !JobRunning([]string{"/home/runner/bin/Runner.Listener run", "/home/runner/bin/Runner.Worker spawnclient 1 2"}) {
		t.Fatal("worker not seen")
	}
	if JobRunning([]string{"/home/runner/bin/Runner.Listener run", "bash ./run.sh"}) {
		t.Fatal("idle seen as busy")
	}
}

func TestPlanHasTheConfigVolumeInEveryMode(t *testing.T) {
	t.Parallel()
	img, _ := ParseImageRef(runnerImage)
	side, _ := ParseImageRef(sidecarImage)
	h := Host{Node: "n1", CgroupParent: "p", DindSupported: true, HostSocketPath: "/var/run/docker.sock", HostSocketGID: 999,
		AllowHostSocket: true}
	for _, mode := range []string{ModeDind, ModeIsolated, ModeHostSocket} {
		s := Spec{ID: "r1", Image: img, SidecarImage: side, Mode: mode, TrustedHostSocket: mode == ModeHostSocket,
			HostWorkDir: "/srv/ghr/r1", Resources: Resources{CPUMillis: 1000, MemoryBytes: 1 << 30}}
		p, err := NewPlan(h, s)
		if err != nil {
			t.Fatalf("%s: %v", mode, err)
		}
		if !slices.ContainsFunc(p.Containers[0].Mounts, func(m Mount) bool {
			return m.Target == ConfigDir && m.Source == VolumeName("r1", VolumeConfig)
		}) {
			t.Fatalf("%s: runner lacks the config volume: %+v", mode, p.Containers[0].Mounts)
		}
		if p.ConfigDir != ConfigDir {
			t.Fatalf("%s: ConfigDir = %q", mode, p.ConfigDir)
		}
		for _, c := range p.Containers[1:] {
			if slices.ContainsFunc(c.Mounts, func(m Mount) bool { return m.Target == ConfigDir }) {
				t.Fatalf("%s: the credentials reach the %s container", mode, c.Role)
			}
		}
	}
	if _, _, ok := (Owner{Node: "n1", Known: func(string) bool { return true }}).Owns(Labels("n1", "r1", VolumeRole(VolumeConfig))); !ok {
		t.Fatal("the config volume is not recognised as ours")
	}
}
