package domain

import (
	"errors"
	"regexp"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

func repo() Repository {
	return Repository{ID: 42, InstallationID: 7, FullName: "acme/app", Private: true}
}

func spec() Spec {
	return Spec{Labels: []string{"linux"}, Resources: Resources{CPUMillis: 2000, MemoryBytes: 4 << 30}, Priority: 50}
}

func newRunner(t *testing.T) Runner {
	t.Helper()
	r, err := NewRunner("abc", "NODE1", repo(), spec(), "u1", t0)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestNewIDAndName(t *testing.T) {
	t.Parallel()
	id := NewID()
	if !regexp.MustCompile(`^[a-z0-9]{1,32}$`).MatchString(id) {
		t.Fatalf("id %q does not match the protocol", id)
	}
	if got := RunnerName("Node_ABCDEFGHIJKLMN", "x1"); got != "kdv-nodeabcdefgh-x1" {
		t.Fatalf("name = %q", got)
	}
	if got := RunnerName("--", "x1"); got != "kdv-node-x1" {
		t.Fatalf("name = %q", got)
	}
}

func TestNewRunnerRefusesUnavailableRepository(t *testing.T) {
	t.Parallel()
	for _, r := range []Repository{{ID: 1, FullName: "a/b", Gone: true}, {ID: 1, FullName: "a/b", Archived: true}} {
		if _, err := NewRunner("a", "n", r, spec(), "u", t0); !errors.Is(err, ErrRepoUnavailable) {
			t.Fatalf("err = %v", err)
		}
	}
	var ve *ValidationError
	if _, err := NewRunner("a", "n", Repository{}, spec(), "u", t0); !errors.As(err, &ve) {
		t.Fatalf("err = %v", err)
	}
}

func TestConflictingOperationsAreRejected(t *testing.T) {
	t.Parallel()
	r := newRunner(t)
	if _, err := r.Begin(OpStop, "a1", t0); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Begin(OpRestart, "a2", t0.Add(time.Second)); !errors.Is(err, ErrOperationInProgress) {
		t.Fatalf("second op: %v", err)
	}
	if err := r.Update(spec(), t0.Add(time.Second)); !errors.Is(err, ErrOperationInProgress) {
		t.Fatalf("update during op: %v", err)
	}
	if _, err := r.Begin(OpLogs, "l1", t0.Add(time.Second)); err != nil {
		t.Fatalf("logs never lock: %v", err)
	}
	if r.Finish("other") {
		t.Fatal("another action's result released the lock")
	}
	if !r.Finish("a1") {
		t.Fatal("the action's result did not release the lock")
	}
	if _, err := r.Begin(OpStart, "a3", t0.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	// An expired lock (the node never answered) does not block forever.
	if _, err := r.Begin(OpDrain, "a4", t0.Add(OpLockTTL+3*time.Second)); err != nil {
		t.Fatalf("expired lock: %v", err)
	}
}

func TestBeginChangesDesiredState(t *testing.T) {
	t.Parallel()
	cases := []struct {
		op        string
		changed   bool
		desired   string
		manualOff bool
	}{
		{OpStop, true, DesiredEnabled, true},
		{OpForceStop, true, DesiredEnabled, true},
		{OpDrain, false, DesiredEnabled, false},
		{OpRestart, false, DesiredEnabled, false},
		{OpRemove, true, DesiredRemoved, false},
		{OpStart, false, DesiredEnabled, false},
	}
	for _, c := range cases {
		r := newRunner(t)
		changed, err := r.Begin(c.op, "a", t0)
		if err != nil || changed != c.changed || r.Desired != c.desired || r.ManualOff != c.manualOff {
			t.Fatalf("%s: changed=%v err=%v desired=%s manualOff=%v", c.op, changed, err, r.Desired, r.ManualOff)
		}
	}
	r := newRunner(t)
	_, _ = r.Begin(OpStop, "a", t0)
	r.Finish("a")
	if changed, _ := r.Begin(OpStart, "b", t0); !changed || r.ManualOff {
		t.Fatal("start after stop must clear manual off")
	}
	r.Finish("b")
	_, _ = r.Begin(OpRemove, "c", t0)
	r.Finish("c")
	if _, err := r.Begin(OpStart, "d", t0); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("op on removed runner: %v", err)
	}
	if _, err := newRunnerPtr(t).Begin("explode", "x", t0); err == nil {
		t.Fatal("unknown op accepted")
	}
}

func newRunnerPtr(t *testing.T) *Runner { r := newRunner(t); return &r }

func TestRegistrationLostAndRepoChanges(t *testing.T) {
	t.Parallel()
	r := newRunner(t)
	if r.LoseRegistration(t0) {
		t.Fatal("a pending registration cannot be lost")
	}
	r.Report("idle", "", "", nil, "", 99, t0)
	if r.Registration != RegistrationRegistered || r.GitHubRunnerID != 99 {
		t.Fatalf("registration %s %d", r.Registration, r.GitHubRunnerID)
	}
	if !r.LoseRegistration(t0) || r.Status.Reason != ReasonRegistrationLost || r.GitHubRunnerID != 0 {
		t.Fatalf("lose: %+v", r)
	}
	if r.LoseRegistration(t0) {
		t.Fatal("lost twice")
	}

	renamed, changed := r.RepoChanged(Repository{ID: 42, InstallationID: 7, FullName: "acme/app2"}, t0)
	if !renamed || changed || r.Repo.FullName != "acme/app2" {
		t.Fatalf("rename: %v %v %+v", renamed, changed, r.Repo)
	}
	if renamed, _ := r.RepoChanged(Repository{ID: 43, FullName: "x/y"}, t0); renamed || r.Repo.ID != 42 {
		t.Fatal("another repository's listing changed the runner")
	}
	_, changed = r.RepoChanged(Repository{ID: 42, FullName: "acme/app2", Gone: true}, t0)
	if !changed || r.Desired != DesiredDisabled || r.Status.Reason != ReasonRepoUnavailable {
		t.Fatalf("gone: %v %+v", changed, r)
	}
	if _, changed = r.RepoChanged(Repository{ID: 42, FullName: "acme/app2", Gone: true}, t0); changed {
		t.Fatal("gone twice")
	}
}

func TestBudget(t *testing.T) {
	t.Parallel()
	if c := NodeCapacity(Node{}, 0, 0); c.Source != CapacityUnknown {
		t.Fatalf("capacity %+v", c)
	}
	hw := NodeCapacity(Node{}, 4, 8<<30)
	if hw.CPUMillis != 4000 || hw.MemoryBytes != 8<<30 || hw.Source != CapacityHardware {
		t.Fatalf("hardware capacity %+v", hw)
	}
	b := NodeCapacity(Node{BudgetCPUMillis: 2000}, 4, 8<<30)
	if b.CPUMillis != 2000 || b.MemoryBytes != 0 || b.Source != CapacityBudget {
		t.Fatalf("budget capacity %+v", b)
	}
	existing := []Runner{newRunner(t)} // 2 CPU, 4 GiB
	removed := newRunner(t)
	removed.Desired = DesiredRemoved
	existing = append(existing, removed)
	alloc := Allocated(existing)
	if alloc.CPUMillis != 2000 || alloc.MemoryBytes != 4<<30 {
		t.Fatalf("allocated %+v", alloc)
	}
	add := []Resources{{CPUMillis: 2000, MemoryBytes: 4 << 30}}
	if err := CheckBudget(hw, alloc, add, false); err != nil {
		t.Fatalf("exactly full: %v", err)
	}
	more := append(add, Resources{CPUMillis: 1, MemoryBytes: 1})
	if err := CheckBudget(hw, alloc, more, false); !errors.Is(err, ErrOversubscribed) {
		t.Fatalf("oversubscribed: %v", err)
	}
	if err := CheckBudget(hw, alloc, more, true); err != nil {
		t.Fatalf("confirmed: %v", err)
	}
	if err := CheckBudget(Capacity{Source: CapacityUnknown}, alloc, more, false); err != nil {
		t.Fatalf("unknown capacity: %v", err)
	}
	if err := CheckBudget(b, alloc, add, false); !errors.Is(err, ErrOversubscribed) {
		t.Fatalf("budget: %v", err)
	}
}

func TestNodeGeneration(t *testing.T) {
	t.Parallel()
	n := Node{ID: "n"}
	if n.Next() != 1 || n.Next() != 2 {
		t.Fatal("generations must grow from 1")
	}
}

func TestTokenAllowed(t *testing.T) {
	t.Parallel()
	r := newRunner(t)
	if !r.TokenAllowed(TokenRegistration, t0) || r.TokenAllowed(TokenRemove, t0) || r.TokenAllowed("admin", t0) {
		t.Fatal("pending runner")
	}
	r.Report("idle", "", "", nil, "", 5, t0)
	if r.TokenAllowed(TokenRegistration, t0) || r.TokenAllowed(TokenRemove, t0) {
		t.Fatal("a registered, healthy runner needs no token")
	}
	_, _ = r.Begin(OpReregister, "a", t0)
	if !r.TokenAllowed(TokenRegistration, t0) || !r.TokenAllowed(TokenRemove, t0) {
		t.Fatal("re-registering needs both")
	}
	if r.TokenAllowed(TokenRemove, t0.Add(OpLockTTL)) {
		t.Fatal("an expired operation still justifies a token")
	}
	r.Finish("a")
	_, _ = r.Begin(OpRemove, "b", t0)
	if !r.TokenAllowed(TokenRemove, t0) || r.TokenAllowed(TokenRegistration, t0) {
		t.Fatal("removal needs a remove token only")
	}
}

func TestRepositoryBackReenables(t *testing.T) {
	t.Parallel()
	r := newRunner(t)
	r.RepoChanged(Repository{ID: 42, FullName: "acme/app", Gone: true}, t0)
	if _, err := r.Begin(OpStart, "a", t0); !errors.Is(err, ErrRepoUnavailable) {
		t.Fatalf("start: %v", err)
	}
	_, changed := r.RepoChanged(Repository{ID: 42, FullName: "acme/app"}, t0)
	if !changed || r.Desired != DesiredEnabled || r.Status.Reason != "" {
		t.Fatalf("back: %v %+v", changed, r)
	}
	// A runner the Owner disabled for another reason stays as it is.
	o := newRunner(t)
	o.Desired = DesiredDisabled
	o.RepoChanged(Repository{ID: 42, FullName: "acme/app", Gone: true}, t0)
	if _, changed := o.RepoChanged(Repository{ID: 42, FullName: "acme/app"}, t0); changed {
		t.Fatal("re-enabled a runner the repository did not disable")
	}
}
