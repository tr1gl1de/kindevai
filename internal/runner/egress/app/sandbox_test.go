package app

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
)

func named(n, enf string) protocol.NetworkProfile {
	return protocol.NetworkProfile{Name: n, Enforcement: enf, DNS: "proxy"}
}

func TestProfileFor(t *testing.T) {
	t.Parallel()
	c := protocol.NetworkConfig{Default: named("default", "off"), Scoped: []protocol.ScopedNetworkProfile{
		{Project: "p1", Role: "claude", Profile: named("p1-claude", "strict")},
		{Project: "p1", Profile: named("p1", "monitor")},
		{Role: "codex", Profile: named("codex", "strict")},
	}}
	tests := []struct {
		project, role, want string
	}{
		{"p1", "claude", "p1-claude"},
		{"p1", "codex", "p1"}, // project before role
		{"p1", "", "p1"},
		{"p2", "codex", "codex"},
		{"p2", "claude", "default"},
		{"", "", "default"},
		{"p2", "mock", "default"}, // not a CLI role
	}
	for _, tc := range tests {
		t.Run(tc.project+"/"+tc.role, func(t *testing.T) {
			t.Parallel()
			if got := ProfileFor(c, tc.project, tc.role).Name; got != tc.want {
				t.Fatalf("ProfileFor(%q, %q) = %q, want %q", tc.project, tc.role, got, tc.want)
			}
		})
	}
}

type fakeBox struct{ released bool }

func (b *fakeBox) Release() { b.released = true }

type fakeBoxes struct {
	mu      sync.Mutex
	ok      bool
	why     string
	support int
	opened  []BoxRequest
	err     error
	// reattached: the requests and endpoints Reattach got
	reattached []BoxRequest
	endpoints  []string
}

func (f *fakeBoxes) Reattach(_ context.Context, r BoxRequest, endpoint string) (Box, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	f.reattached, f.endpoints = append(f.reattached, r), append(f.endpoints, endpoint)
	return &fakeBox{}, nil
}

func (f *fakeBoxes) Open(_ context.Context, r BoxRequest) (Box, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	f.opened = append(f.opened, r)
	return &fakeBox{}, nil
}

func (f *fakeBoxes) Support(context.Context) (bool, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.support++
	return f.ok, f.why
}

func config(enf string) func() (protocol.ConfigUpdate, bool, error) {
	return func() (protocol.ConfigUpdate, bool, error) {
		return protocol.ConfigUpdate{Revision: 1, Network: protocol.NetworkConfig{Default: named("d", enf)}}, true, nil
	}
}

func TestConfine(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	t.Run("not strict: no sandbox", func(t *testing.T) {
		t.Parallel()
		for _, enf := range []string{"off", "monitor"} {
			b := &fakeBoxes{ok: true}
			box, err := (&Sandboxes{Config: config(enf), Boxes: b}).Confine(ctx, "p", "", BoxRequest{Dir: "/d", Workdir: "/w"})
			if box != nil || err != nil || len(b.opened) != 0 {
				t.Fatalf("%s: box %v, err %v, opened %v", enf, box, err, b.opened)
			}
		}
	})
	t.Run("no configuration yet fails closed", func(t *testing.T) {
		t.Parallel()
		none := func() (protocol.ConfigUpdate, bool, error) { return protocol.ConfigUpdate{}, false, nil }
		if box, err := (&Sandboxes{Config: none, Boxes: &fakeBoxes{}}).Confine(ctx, "p", "", BoxRequest{Dir: "/d", Workdir: ""}); box != nil || err == nil {
			t.Fatalf("box %v, err %v", box, err)
		}
	})
	t.Run("strict on a verified runner: a sandbox for the profile", func(t *testing.T) {
		t.Parallel()
		b := &fakeBoxes{ok: true}
		box, err := (&Sandboxes{Config: config("strict"), Boxes: b}).Confine(ctx, "p", "claude", BoxRequest{Dir: "/d", Workdir: "/w"})
		if err != nil || box == nil {
			t.Fatalf("box %v, err %v", box, err)
		}
		if len(b.opened) != 1 || b.opened[0].Dir != "/d" || b.opened[0].Workdir != "/w" || b.opened[0].Profile.Enforcement != "strict" {
			t.Fatalf("opened %+v", b.opened)
		}
	})
	t.Run("strict on an unsupported runner fails closed", func(t *testing.T) {
		t.Parallel()
		b := &fakeBoxes{why: "unsupported on darwin"}
		box, err := (&Sandboxes{Config: config("strict"), Boxes: b}).Confine(ctx, "p", "", BoxRequest{Dir: "/d", Workdir: ""})
		if box != nil || !errors.Is(err, ErrUnsupported) || len(b.opened) != 0 {
			t.Fatalf("box %v, err %v, opened %v", box, err, b.opened)
		}
	})
	t.Run("a sandbox that cannot be built fails closed", func(t *testing.T) {
		t.Parallel()
		b := &fakeBoxes{ok: true, err: errors.New("nft failed")}
		if box, err := (&Sandboxes{Config: config("strict"), Boxes: b}).Confine(ctx, "p", "", BoxRequest{Dir: "/d", Workdir: ""}); box != nil || err == nil {
			t.Fatalf("box %v, err %v", box, err)
		}
	})
	t.Run("an unreadable configuration fails closed", func(t *testing.T) {
		t.Parallel()
		bad := func() (protocol.ConfigUpdate, bool, error) {
			return protocol.ConfigUpdate{}, false, errors.New("corrupt")
		}
		if box, err := (&Sandboxes{Config: bad, Boxes: &fakeBoxes{ok: true}}).Confine(ctx, "p", "", BoxRequest{Dir: "/d", Workdir: ""}); box != nil || err == nil {
			t.Fatalf("box %v, err %v", box, err)
		}
	})
}

func TestSupportedIsCached(t *testing.T) {
	t.Parallel()
	now := time.Unix(1000, 0)
	b := &fakeBoxes{ok: true}
	s := &Sandboxes{Boxes: b, MaxAge: time.Minute, Now: func() time.Time { return now }}
	for range 3 {
		if ok, _ := s.Supported(t.Context()); !ok {
			t.Fatal("not supported")
		}
	}
	if b.support != 1 {
		t.Fatalf("self-test ran %d times, want 1", b.support)
	}
	now = now.Add(time.Minute)
	b.ok, b.why = false, "self-test failed"
	if ok, why := s.Supported(t.Context()); ok || why != "self-test failed" || b.support != 2 {
		t.Fatalf("after MaxAge: %v %q (runs %d)", ok, why, b.support)
	}
}

// KIN-81: a restarted runner serves an adopted strict attempt's adapter again, with the attempt's current profile
// from the stored configuration (no self-test: the sandbox already verified); anything else fails closed.
func TestReattach(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	t.Run("strict: the adapter is served again at the endpoint", func(t *testing.T) {
		t.Parallel()
		b := &fakeBoxes{}
		cu, _, _ := config("strict")()
		fp := Fingerprint(ProfileFor(cu.Network, "p", "claude"))
		box, err := (&Sandboxes{Config: config("strict"), Boxes: b}).Reattach(ctx, "p", "claude", "/d", "/run/x/s", fp)
		if err != nil || box == nil {
			t.Fatalf("box %v, err %v", box, err)
		}
		if len(b.endpoints) != 1 || b.endpoints[0] != "/run/x/s" || b.reattached[0].Profile.Enforcement != "strict" ||
			b.reattached[0].Dir != "/d" {
			t.Fatalf("reattached %+v at %v", b.reattached, b.endpoints)
		}
		if b.support != 0 {
			t.Fatal("a self-test sandbox ran before the adapter was back")
		}
	})
	cu, _, _ := config("strict")()
	strictFP := Fingerprint(cu.Network.Default)
	for _, tc := range []struct {
		name string
		cfg  func() (protocol.ConfigUpdate, bool, error)
		err  error
		fp   string
	}{
		{"no longer strict", config("monitor"), nil, strictFP},
		{"the profile changed since the attempt started", config("strict"), nil, "another-profile"},
		{"no configuration", func() (protocol.ConfigUpdate, bool, error) { return protocol.ConfigUpdate{}, false, nil }, nil, strictFP},
		{"the adapter cannot be served", config("strict"), errors.New("socket directory gone"), strictFP},
	} {
		t.Run(tc.name+" fails closed", func(t *testing.T) {
			t.Parallel()
			b := &fakeBoxes{err: tc.err}
			if box, err := (&Sandboxes{Config: tc.cfg, Boxes: b}).Reattach(ctx, "p", "", "/d", "/run/x/s", tc.fp); box != nil || err == nil {
				t.Fatalf("box %v, err %v", box, err)
			}
		})
	}
}

// KIN-635: a scope the Control Plane blocked because the configuration did not fit does not run, and says why.
func TestABlockedScopeSaysTheConfigurationIsTooLarge(t *testing.T) {
	t.Parallel()
	blocked := protocol.NetworkProfile{Name: protocol.BlockedProfileName, Enforcement: "strict", DNS: "proxy",
		FailClosed: true, Restricted: true}
	s := &Sandboxes{Boxes: &fakeBoxes{ok: false, why: "no namespaces"}, Config: func() (protocol.ConfigUpdate, bool, error) {
		return protocol.ConfigUpdate{Network: protocol.NetworkConfig{Default: named("d", "off"),
			Scoped: []protocol.ScopedNetworkProfile{{Project: "p1", Profile: blocked}}}}, true, nil
	}}
	if _, strict, err := s.StrictProfile(t.Context(), "p1", "claude"); !strict || !errors.Is(err, ErrConfigTooLarge) {
		t.Fatalf("StrictProfile: %v %v", strict, err)
	}
	if box, err := s.Confine(t.Context(), "p1", "claude", BoxRequest{Dir: "/d"}); box != nil || !errors.Is(err, ErrConfigTooLarge) {
		t.Fatalf("Confine: %v %v", box, err)
	}
	if _, err := s.Reattach(t.Context(), "p1", "claude", "/d", "/s", "x"); !errors.Is(err, ErrConfigTooLarge) {
		t.Fatalf("Reattach: %v", err)
	}
	if _, strict, err := s.StrictProfile(t.Context(), "p2", "claude"); strict || err != nil {
		t.Fatalf("another scope: %v %v", strict, err)
	}
}
