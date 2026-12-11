package systemctl

import (
	"context"
	"errors"
	"slices"
	"testing"
)

func TestArgv(t *testing.T) {
	t.Parallel()
	var got [][]string
	rec := func(_ context.Context, name string, args ...string) ([]byte, error) {
		got = append(got, append([]string{name}, args...))
		return nil, nil
	}
	sys, user := Systemctl{Run: rec}, Systemctl{User: true, Run: rec}
	ctx := context.Background()
	if err := errors.Join(sys.StartNoBlock(ctx, "kindevai-runner-update.service"), user.Restart(ctx, "kindevai-runner"),
		sys.TryRestart(ctx, "kindevai-runner")); err != nil {
		t.Fatal(err)
	}
	want := [][]string{{"systemctl", "start", "--no-block", "kindevai-runner-update.service"},
		{"systemctl", "--user", "restart", "kindevai-runner"}, {"systemctl", "try-restart", "kindevai-runner"}}
	if !slices.EqualFunc(got, want, slices.Equal) {
		t.Fatalf("argv %v", got)
	}
	for _, u := range []string{"", "--force", "a b", "x;reboot", "../x.service"} {
		if err := sys.Restart(ctx, u); !errors.Is(err, ErrUnit) {
			t.Errorf("unit %q: %v", u, err)
		}
	}
	fail := Systemctl{Run: func(context.Context, string, ...string) ([]byte, error) {
		return []byte("Access denied"), errors.New("exit status 4")
	}}
	if err := fail.StartNoBlock(ctx, "kindevai-runner-update.service"); err == nil {
		t.Fatal("expected the failure")
	}
}
