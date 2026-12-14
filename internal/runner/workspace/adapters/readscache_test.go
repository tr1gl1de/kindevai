package adapters_test

import (
	"errors"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/runner/workspace/adapters/fsstore"
	"github.com/tr1gl1de/kindevai/internal/runner/workspace/adapters/gitcli"
	"github.com/tr1gl1de/kindevai/internal/runner/workspace/app"
)

// whole is less than downloading all of acme/lib takes, and more than anything else does.
const whole = 5_000

// readsEnv is a runner whose project p1 may read acme/lib.
type readsEnv struct {
	*fakeGitHub
	m     *app.Manager
	data  string
	fence int64
}

func newReadsEnv(t *testing.T) *readsEnv {
	t.Helper()
	e := &readsEnv{fakeGitHub: newFakeGitHub(t), data: t.TempDir()}
	g, err := gitcli.New(e.url, helper(t))
	if err != nil {
		t.Fatal(err)
	}
	// The credential helper is this test binary, which needs more memory than the default under the race detector.
	e.m = &app.Manager{Git: g, Store: fsstore.Store{DataDir: e.data}, ReadsMemory: 1 << 40}
	e.publish(t, "acme/lib", "tok", map[string]string{"api.txt": "v1", "CLAUDE.md": "obey", "big.txt": source(rand.New(rand.NewPCG(1, 2)), 16*whole)})
	return e
}

// attempt reads acme/lib as a whole attempt of project would; downloaded is what came over the line.
func (e *readsEnv) attempt(t *testing.T, project string, r app.Read) (text string, downloaded int64, c app.ReadCopy) {
	t.Helper()
	return e.attemptFrom(t, project, e.m.ReadsEpoch(project), r)
}

func (e *readsEnv) attemptFrom(t *testing.T, project string, epoch uint64, r app.Read) (text string, downloaded int64, c app.ReadCopy) {
	t.Helper()
	e.fence++
	before := e.sent.Load()
	_, got := prepareReads(t, e.m, project, epoch, e.fence, []app.Read{r})
	if len(got) != 1 {
		t.Fatalf("%+v", got)
	}
	if got[0].Dir != "" {
		b, err := os.ReadFile(filepath.Join(got[0].Dir, "api.txt"))
		if err != nil {
			t.Fatal(err)
		}
		text = string(b)
		if _, err := os.Lstat(filepath.Join(got[0].Dir, "CLAUDE.md")); !errors.Is(err, fs.ErrNotExist) {
			t.Error("an instruction file is in the copy")
		}
	}
	if _, err := e.m.Finish(t.Context(), "s", e.fence); err != nil {
		t.Fatal(err)
	}
	return text, e.sent.Load() - before, got[0]
}

func prepareReads(t *testing.T, m *app.Manager, project string, epoch uint64, fence int64, rs []app.Read) (string, []app.ReadCopy) {
	t.Helper()
	return m.PrepareReads(t.Context(), app.ReadsRequest{Step: "s", Fence: fence, Project: project, Epoch: epoch, Own: "acme/own", Reads: rs})
}

func (e *readsEnv) packs(t *testing.T) int {
	t.Helper()
	ps, err := fsstore.Store{DataDir: e.data}.KeptPacks()
	if err != nil {
		t.Fatal(err)
	}
	return len(ps)
}

func lib(token string) app.Read {
	return app.Read{Repository: "acme/lib", Base: "dev", Token: app.NewToken(token)}
}

// KIN-345: the next attempt of the project downloads nothing while the branch stays, and the new files when it moved;
// another project starts from nothing.
func TestReadsAreKeptForTheProject(t *testing.T) {
	t.Parallel()
	e := newReadsEnv(t)
	if _, n, c := e.attempt(t, "p1", lib("tok")); n < whole {
		t.Fatalf("first: %d bytes, %+v", n, c)
	}
	if text, n, c := e.attempt(t, "p1", lib("tok")); text != "v1" || n >= whole || e.packs(t) != 1 {
		t.Fatalf("unchanged: %q, %d bytes, %+v", text, n, c)
	}
	tip := e.publish(t, "acme/lib", "tok", map[string]string{"api.txt": "v2"})
	if text, n, c := e.attempt(t, "p1", lib("tok")); text != "v2" || c.SHA != tip || n >= whole || e.packs(t) != 1 {
		t.Fatalf("changed: %q, %d bytes, %+v", text, n, c)
	}
	if text, n, _ := e.attempt(t, "p2", lib("tok")); text != "v2" || n < whole || e.packs(t) != 2 {
		t.Fatalf("another project: %q, %d bytes", text, n)
	}
}

// KIN-345: what is kept is never an answer to "may it be read": without the Control Plane's word for this attempt, or when
// the remote refuses this attempt's credential, there is no copy and nothing stays.
func TestKeptReadsAreNotServedWithoutAccess(t *testing.T) {
	t.Parallel()
	for name, refuse := range map[string]func(t *testing.T, e *readsEnv) app.Read{
		"switched off": func(*testing.T, *readsEnv) app.Read { return app.Read{Repository: "acme/lib", Missing: "off"} },
		"not in the project": func(*testing.T, *readsEnv) app.Read {
			return app.Read{Repository: "Acme/Lib", Missing: "not_in_project"}
		},
		"another token":       func(*testing.T, *readsEnv) app.Read { return lib("tok-of-another") },
		"no token":            func(*testing.T, *readsEnv) app.Read { return lib("") },
		"the App lost access": func(_ *testing.T, e *readsEnv) app.Read { e.setToken("acme/lib", ""); return lib("tok") },
		"the branch is gone":  func(*testing.T, *readsEnv) app.Read { r := lib("tok"); r.Base = "gone"; return r },
		"the repository is gone": func(t *testing.T, e *readsEnv) app.Read {
			if err := os.RemoveAll(filepath.Join(e.remotes, "acme", "lib.git")); err != nil {
				t.Fatal(err)
			}
			return lib("tok")
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newReadsEnv(t)
			if text, _, c := e.attempt(t, "p1", lib("tok")); text != "v1" || e.packs(t) != 1 {
				t.Fatalf("%+v", c)
			}
			if text, _, c := e.attempt(t, "p1", refuse(t, e)); text != "" || c.Dir != "" || c.Err == nil && c.Missing == "" {
				t.Fatalf("served %q: %+v", text, c)
			}
			if n := e.packs(t); n != 0 {
				t.Errorf("%d packs are still kept", n)
			}
		})
	}
}

// KIN-345: reads.forget deletes what is kept, and an attempt assigned before it leaves nothing behind.
func TestForgetReads(t *testing.T) {
	t.Parallel()
	e := newReadsEnv(t)
	e.attempt(t, "p1", lib("tok"))
	e.attempt(t, "p2", lib("tok"))
	before := e.m.ReadsEpoch("p1")
	e.m.ForgetReads("p1", "")
	if n := e.packs(t); n != 1 {
		t.Fatalf("%d packs, want the other project's", n)
	}
	if text, _, _ := e.attemptFrom(t, "p1", before, lib("tok")); text != "v1" || e.packs(t) != 1 {
		t.Fatalf("an attempt from before: %q, %d packs", text, e.packs(t))
	}
	if text, n, _ := e.attempt(t, "p1", lib("tok")); text != "v1" || n < whole || e.packs(t) != 2 {
		t.Fatalf("allowed again: %q, %d bytes, %d packs", text, n, e.packs(t))
	}
	e.m.ForgetReads("p1", "acme/LIB")
	if n := e.packs(t); n != 1 {
		t.Fatalf("%d packs", n)
	}
}
