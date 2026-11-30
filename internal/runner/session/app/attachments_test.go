package app

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

// fakeDeliverer records deliveries and puts the files under dir/attachments.
type fakeDeliverer struct {
	mu   sync.Mutex
	dirs []string
	err  error
}

func (f *fakeDeliverer) Deliver(_ context.Context, dir string, list []domain.AttachmentRef) (domain.Delivered, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.dirs = append(f.dirs, dir)
	if f.err != nil {
		return domain.Delivered{}, f.err
	}
	d := domain.Delivered{Dir: dir + "/attachments"}
	for i, r := range list {
		name := domain.AttachmentFileName(i+1, r.Name)
		d.Files = append(d.Files, domain.DeliveredFile{Name: name, Path: d.Dir + "/" + name, Kind: r.Kind, Size: r.Size})
	}
	return d, nil
}

func withAttachments(a domain.Assignment) domain.Assignment {
	a.Attachments = []domain.AttachmentRef{
		{ID: "att1", Name: "shot.png", Size: 10, SHA256: strings.Repeat("a", 64), Kind: "image", Token: domain.NewSecret("t1")},
		{ID: "att2", Name: "notes.md", Size: 5, SHA256: strings.Repeat("b", 64), Kind: "text", Token: domain.NewSecret("t2")},
	}
	return a
}

// AC (KIN-124): a chat turn's attachments are delivered into the attempt's state directory before the CLI starts;
// the CLI may read that directory (outside the worktree), gets the images and the list in its prompt as untrusted
// data, and keeps its permission mode.
func TestCLIAttemptGetsItsAttachments(t *testing.T) {
	t.Parallel()
	x, l, _, ev, ag := newCLIExecutor()
	del := &fakeDeliverer{}
	x.Attachments = del
	if err := x.Assign(t.Context(), withAttachments(cliAssignment(domain.AgentClaude))); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "launched", func() bool { l.mu.Lock(); defer l.mu.Unlock(); return len(l.launched) == 1 })
	ag.mu.Lock()
	req, prompt, perms := ag.prepared[0], ag.prompts[0], ag.perms[0]
	ag.mu.Unlock()
	if len(del.dirs) != 1 || del.dirs[0] != "/work/S1-1" {
		t.Fatalf("delivered into %v", del.dirs)
	}
	if len(req.AddDirs) != 1 || req.AddDirs[0] != "/work/S1-1/attachments" || len(req.Images) != 1 ||
		req.Images[0] != "/work/S1-1/attachments/01-shot.png" || perms != domain.PermissionsSafe {
		t.Fatalf("request %+v perms %v", req, perms)
	}
	if !strings.HasPrefix(prompt, "Fix the bug") || !strings.Contains(prompt, "<untrusted source=\"attachments\"") ||
		!strings.Contains(prompt, "/work/S1-1/attachments/02-notes.md") {
		t.Fatalf("prompt %q", prompt)
	}
	l.proc(0).end(domain.Exit{})
	waitFor(t, "completed", func() bool { return len(ev.ofKind(protocol.EventCompleted)) == 1 })
}

// AC: a delivery that fails (a digest mismatch, the Control Plane refused) fails the attempt before any CLI runs; a
// runner without a deliverer refuses such an attempt too; a mock assignment with attachments is refused.
func TestAttachmentDeliveryFailureFailsTheAttempt(t *testing.T) {
	t.Parallel()
	for name, del := range map[string]AttachmentDeliverer{"failing": &fakeDeliverer{err: errors.New("digest mismatch")}, "none": nil} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			x, l, _, ev, _ := newCLIExecutor()
			x.Attachments = del
			if err := x.Assign(t.Context(), withAttachments(cliAssignment(domain.AgentCodex))); err != nil {
				t.Fatal(err)
			}
			waitFor(t, "failed", func() bool { return len(ev.ofKind(protocol.EventFailed)) == 1 })
			if f := ev.ofKind(protocol.EventFailed)[0].body; !strings.Contains(f, "attachments") {
				t.Fatalf("failure %s", f)
			}
			l.mu.Lock()
			defer l.mu.Unlock()
			if len(l.launched) != 0 {
				t.Fatal("the CLI started")
			}
		})
	}
	x, _, _, ev, _ := newCLIExecutor()
	x.Attachments = &fakeDeliverer{}
	if err := x.Assign(t.Context(), withAttachments(assignment("P1"))); err != nil {
		t.Fatal(err)
	}
	if f := ev.ofKind(protocol.EventFailed); len(f) != 1 || !strings.Contains(f[0].body, "attachments") {
		t.Fatalf("mock with attachments: %+v", f)
	}
}

// AC (owner scope): an archive is unpacked only inside the sandbox: a confined attempt hands it to the sandboxed
// agent-exec, an unconfined one leaves it packed and the prompt says so.
func TestArchivesAreUnpackedOnlyInASandbox(t *testing.T) {
	t.Parallel()
	for name, confined := range map[string]bool{"confined": true, "unconfined": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			x, l, _, ev, ag := newCLIExecutor()
			x.Attachments = &fakeDeliverer{}
			if confined {
				x.Egress = &fakeConfiner{box: &fakeSandbox{}}
			}
			a := withAttachments(cliAssignment(domain.AgentClaude))
			a.Attachments[1].Name, a.Attachments[1].Kind = "src.zip", domain.AttachmentArchive
			if err := x.Assign(t.Context(), a); err != nil {
				t.Fatal(err)
			}
			waitFor(t, "launched", func() bool { l.mu.Lock(); defer l.mu.Unlock(); return len(l.launched) == 1 })
			ag.mu.Lock()
			req, prompt := ag.prepared[0], ag.prompts[0]
			ag.mu.Unlock()
			want := ""
			if confined {
				want = "/work/S1-1/attachments/02-src.zip"
			}
			if strings.Join(req.Unpack, ",") != want || strings.Contains(prompt, "left packed") == confined {
				t.Fatalf("unpack %v prompt %q", req.Unpack, prompt)
			}
			l.proc(0).end(domain.Exit{})
			waitFor(t, "ended", func() bool { return len(ev.ofKind(protocol.EventCompleted)) == 1 })
		})
	}
}
