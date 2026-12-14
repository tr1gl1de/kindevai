//go:build unix

package outputs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

type fakeCP struct {
	mu    sync.Mutex
	got   map[string]string
	fail  map[string][]error // per name: errors returned before success
	calls int
}

func (f *fakeCP) upload(_ context.Context, token, name, sum string, size int64, body io.Reader) (protocol.OutputStored, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if token != "tok" {
		return protocol.OutputStored{}, &Refusal{Status: http.StatusUnauthorized, Code: "invalid_token"}
	}
	if errs := f.fail[name]; len(errs) > 0 {
		f.fail[name] = errs[1:]
		if errs[0] != nil {
			return protocol.OutputStored{}, errs[0]
		}
	}
	b, _ := io.ReadAll(body)
	h := sha256.Sum256(b)
	if int64(len(b)) != size || hex.EncodeToString(h[:]) != sum {
		return protocol.OutputStored{}, &Refusal{Status: http.StatusUnprocessableEntity, Code: "checksum_mismatch"}
	}
	if f.got == nil {
		f.got = map[string]string{}
	}
	f.got[name] = string(b)
	return protocol.OutputStored{ID: "id-" + name, Name: name, Size: size}, nil
}

func collected(t *testing.T, files map[string]string) string {
	t.Helper()
	src := t.TempDir()
	for n, data := range files {
		write(t, filepath.Join(src, n), data)
	}
	dst := filepath.Join(t.TempDir(), domain.CollectedDir)
	if _, err := Collect(t.Context(), src, dst, domain.DefaultOutputLimits()); err != nil {
		t.Fatal(err)
	}
	return dst
}

func returner(cp *fakeCP) *Returner {
	return &Returner{Upload: cp.upload, Limits: domain.DefaultOutputLimits(), Backoff: []time.Duration{time.Millisecond, time.Millisecond}}
}

// AC: every collected file is uploaded with its manifest; transient failures (network, 429, 5xx) are retried with
// backoff, a per-file refusal skips that file with the Control Plane's code; the progress is saved per file.
func TestReturnUploadsRetriesAndSkips(t *testing.T) {
	t.Parallel()
	dst := collected(t, map[string]string{"a.md": "aaa", "b.md": "bbb", "c.md": "ccc"})
	cp := &fakeCP{fail: map[string][]error{
		"a.md": {errors.New("connection reset"), &Refusal{Status: http.StatusTooManyRequests, Code: "upload_busy"}},
		"b.md": {&Refusal{Status: http.StatusRequestEntityTooLarge, Code: "attempt_too_large"}},
	}}
	var saved []int
	res := returner(cp).Return(t.Context(), dst, "tok", domain.OutputsResult{}, func(r domain.OutputsResult) { saved = append(saved, r.Handled) })
	if !res.Done || res.Lost != "" || len(res.Returned) != 2 || res.Returned[0].Name != "a.md" || res.Returned[1].ID != "id-c.md" {
		t.Fatalf("result %+v", res)
	}
	if len(res.Skipped) != 1 || res.Skipped[0].Name != "b.md" || res.Skipped[0].Reason != "attempt_too_large" {
		t.Fatalf("skipped %+v", res.Skipped)
	}
	if cp.got["a.md"] != "aaa" || len(saved) < 3 || saved[len(saved)-1] != 3 {
		t.Fatalf("uploaded %v, saved %v", cp.got, saved)
	}
}

// AC: a stale attempt (409) or a refused token stops the uploads (the artifacts are reported lost); a full quota
// skips the rest.
func TestReturnStopsWhenTheAttemptIsNotCurrent(t *testing.T) {
	t.Parallel()
	dst := collected(t, map[string]string{"a.md": "aaa", "b.md": "bbb"})
	cp := &fakeCP{fail: map[string][]error{"a.md": {&Refusal{Status: http.StatusConflict, Code: "stale_fence"}}}}
	res := returner(cp).Return(t.Context(), dst, "tok", domain.OutputsResult{}, func(domain.OutputsResult) {})
	if !res.Done || res.Lost == "" || len(res.Returned) != 0 || cp.calls != 1 {
		t.Fatalf("stale: %+v (calls %d)", res, cp.calls)
	}
	res = returner(&fakeCP{}).Return(t.Context(), dst, "bad", domain.OutputsResult{}, func(domain.OutputsResult) {})
	if !res.Done || res.Lost == "" {
		t.Fatalf("bad token: %+v", res)
	}
	cp = &fakeCP{fail: map[string][]error{"a.md": {&Refusal{Status: http.StatusInsufficientStorage, Code: "quota_exceeded"}}}}
	res = returner(cp).Return(t.Context(), dst, "tok", domain.OutputsResult{}, func(domain.OutputsResult) {})
	if len(res.Skipped) != 2 || res.Skipped[1].Reason != "quota_exceeded" || cp.calls != 1 {
		t.Fatalf("quota: %+v", res)
	}
}

// AC: a runner restart mid-upload goes on after the files already handled; no manifest (not collected) reports the
// artifacts lost; a collected file replaced by a symlink or changed after the collection is skipped, never read.
func TestReturnResumesAndDistrustsTheCollectedDir(t *testing.T) {
	t.Parallel()
	dst := collected(t, map[string]string{"a.md": "aaa", "b.md": "bbb", "c.md": "ccc"})
	cp := &fakeCP{}
	prev := domain.OutputsResult{Handled: 1, Returned: []domain.ReturnedOutput{{ID: "x", Name: "a.md"}}}
	secret := filepath.Join(t.TempDir(), "secret")
	write(t, secret, "SECRET")
	if err := os.Remove(filepath.Join(dst, "002")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(dst, "002")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dst, "003"), []byte("cc!"), 0o600); err != nil {
		t.Fatal(err)
	}
	res := returner(cp).Return(t.Context(), dst, "tok", prev, func(domain.OutputsResult) {})
	if _, ok := cp.got["a.md"]; ok || len(res.Returned) != 1 || len(res.Skipped) != 2 || !res.Done {
		t.Fatalf("resume: %+v uploaded %v", res, cp.got)
	}
	res = returner(cp).Return(t.Context(), filepath.Join(t.TempDir(), "none"), "tok", domain.OutputsResult{}, func(domain.OutputsResult) {})
	if !res.Done || res.Lost == "" {
		t.Fatalf("not collected: %+v", res)
	}
}
