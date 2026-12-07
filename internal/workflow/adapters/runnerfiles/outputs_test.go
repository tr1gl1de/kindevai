package runnerfiles

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/workflow/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// fakeOutputs stores for attempt step-1/2 on r1 only and records what it received.
type fakeOutputs struct {
	mu    sync.Mutex
	got   []app.ArtifactManifest
	refus error
}

func (f *fakeOutputs) StoreArtifact(_ context.Context, at app.ArtifactAttempt, m app.ArtifactManifest, body io.Reader) (domain.Artifact, error) {
	if at.Step != "step-1" || at.Runner != "r1" || at.Fence != 2 {
		return domain.Artifact{}, domain.ErrStaleFence
	}
	if f.refus != nil {
		return domain.Artifact{}, f.refus
	}
	b, _ := io.ReadAll(body)
	f.mu.Lock()
	f.got = append(f.got, m)
	f.mu.Unlock()
	return domain.Artifact{ID: "a1", Name: m.Name, Kind: domain.ArtifactMarkdown, Size: int64(len(b))}, nil
}

func (f *fakeOutputs) ArtifactLimitsInUse() domain.ArtifactLimits {
	return domain.DefaultArtifactLimits()
}

// AC (KIN-131): the upload token binds runner and attempt and never authorizes a download (nor a download token an
// upload); it expires.
func TestOutputsToken(t *testing.T) {
	t.Parallel()
	s, _ := NewSigner()
	tok := s.SignOutputs("r1", "step-1", 2)
	if g, err := s.VerifyOutputs(tok); err != nil || g.Runner != "r1" || g.Step != "step-1" || g.Fence != 2 {
		t.Fatalf("verify %+v %v", g, err)
	}
	if _, err := s.Verify(tok); !errors.Is(err, ErrToken) {
		t.Fatal("upload token accepted as a download token")
	}
	if _, err := s.VerifyOutputs(s.Sign("r1", "step-1", 2, "att1")); !errors.Is(err, ErrToken) {
		t.Fatal("download token accepted as an upload token")
	}
	now := s.Now().Add(OutputsTokenTTL)
	s.Now = func() time.Time { return now }
	if _, err := s.VerifyOutputs(tok); !errors.Is(err, ErrToken) {
		t.Fatal("expired token accepted")
	}
}

// AC: POST /runner/outputs streams the file with its manifest to the workflow; a bad token is 401, a stale attempt
// 409, a refusal its status with the code, a file over the per-file limit 413 before anything is read.
func TestUploadOutputs(t *testing.T) {
	t.Parallel()
	s, _ := NewSigner()
	out := &fakeOutputs{}
	h := &Handler{Signer: s, Outputs: out}
	mux := http.NewServeMux()
	h.Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	body := "# Report\n"
	sum := sha256.Sum256([]byte(body))
	post := func(tok, name, sha, data string, size int64) (int, map[string]any) {
		req, _ := http.NewRequestWithContext(t.Context(), "POST", srv.URL+protocol.OutputsPath, strings.NewReader(data))
		req.ContentLength = size
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		req.Header.Set(protocol.OutputNameHeader, name)
		req.Header.Set(protocol.OutputSHA256Header, sha)
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var m map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&m)
		return resp.StatusCode, m
	}
	hexSum := hex.EncodeToString(sum[:])
	good := s.SignOutputs("r1", "step-1", 2)
	if c, m := post(good, url.QueryEscape("отчёт.md"), hexSum, body, int64(len(body))); c != http.StatusCreated ||
		m["id"] != "a1" || m["name"] != "отчёт.md" || m["kind"] != "markdown" {
		t.Fatalf("upload %d %v", c, m)
	}
	if len(out.got) != 1 || out.got[0].SHA256 != hexSum || out.got[0].Size != int64(len(body)) {
		t.Fatalf("manifest %+v", out.got)
	}
	if c, _ := post("", "a.md", hexSum, body, int64(len(body))); c != http.StatusUnauthorized {
		t.Fatalf("no token %d", c)
	}
	if c, _ := post(s.Sign("r1", "step-1", 2, "att1"), "a.md", hexSum, body, int64(len(body))); c != http.StatusUnauthorized {
		t.Fatalf("download token %d", c)
	}
	if c, m := post(s.SignOutputs("r1", "step-1", 1), "a.md", hexSum, body, int64(len(body))); c != http.StatusConflict ||
		m["error"] != "stale_fence" {
		t.Fatalf("stale fence %d %v", c, m)
	}
	if c, m := post(good, "a.md", "nothex", body, int64(len(body))); c != http.StatusUnprocessableEntity || m["error"] != "invalid_manifest" {
		t.Fatalf("bad sha %d %v", c, m)
	}
	if c, m := post(good, "%zz", hexSum, body, int64(len(body))); c != http.StatusUnprocessableEntity || m["error"] != "invalid_manifest" {
		t.Fatalf("bad name %d %v", c, m)
	}
	if c, m := post(good, "a.md", hexSum, "", 0); c != http.StatusUnprocessableEntity || m["error"] != "empty_file" {
		t.Fatalf("empty %d %v", c, m)
	}
	big := domain.DefaultArtifactLimits().MaxFileBytes + 1
	req := httptest.NewRequestWithContext(t.Context(), "POST", protocol.OutputsPath, strings.NewReader("x"))
	req.ContentLength = big
	req.Header.Set("Authorization", "Bearer "+good)
	req.Header.Set(protocol.OutputSHA256Header, hexSum)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge || !strings.Contains(rec.Body.String(), "file_too_large") || len(out.got) != 1 {
		t.Fatalf("too large %d %s", rec.Code, rec.Body)
	}
	out.refus = &domain.ArtifactError{Code: domain.ArtifactQuotaExceeded, Limit: 7}
	if c, m := post(good, "a.md", hexSum, body, int64(len(body))); c != http.StatusInsufficientStorage ||
		m["error"] != "quota_exceeded" || m["limit"] != float64(7) {
		t.Fatalf("quota %d %v", c, m)
	}
}

// AC (KIN-132, KIN-131 follow-up): a signer made from the installation's stored key accepts the tokens its
// predecessor (before a Control Plane restart) issued; another key does not.
func TestSignerFromKeyAcceptsTokensAcrossRestart(t *testing.T) {
	t.Parallel()
	key := []byte("0123456789abcdef0123456789abcdef")
	before, err := NewSignerKey(key)
	if err != nil {
		t.Fatal(err)
	}
	tok := before.SignOutputs("r1", "step-1", 2)
	after, _ := NewSignerKey(append([]byte{}, key...))
	if g, err := after.VerifyOutputs(tok); err != nil || g.Step != "step-1" {
		t.Fatalf("token from before the restart refused: %v", err)
	}
	other, _ := NewSignerKey([]byte("fedcba9876543210fedcba9876543210"))
	if _, err := other.VerifyOutputs(tok); !errors.Is(err, ErrToken) {
		t.Fatal("token accepted under another key")
	}
	if _, err := NewSignerKey([]byte("short")); err == nil {
		t.Fatal("a short key was accepted")
	}
}
