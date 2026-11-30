package runnerfiles

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

type nopCloser struct{ *strings.Reader }

func (nopCloser) Close() error { return nil }

// fakeWorkflow holds attempt step-1/2 on runner r1 and the sent attachment att1.
type fakeWorkflow struct{}

func (fakeWorkflow) CurrentPlanningAttempt(_ context.Context, step, runner string, fence int64) error {
	if step == "step-1" && runner == "r1" && fence == 2 {
		return nil
	}
	return errors.New("stale")
}

func (fakeWorkflow) RunnerAttachment(_ context.Context, id string) (domain.Attachment, io.ReadSeekCloser, error) {
	if id != "att1" {
		return domain.Attachment{}, nil, domain.ErrNotFound
	}
	return domain.Attachment{ID: id, Size: 5}, nopCloser{strings.NewReader("hello")}, nil
}

// AC (KIN-124): a token binds runner, attempt and attachment and expires; a forged or altered one is refused.
func TestSigner(t *testing.T) {
	t.Parallel()
	s, err := NewSigner()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_000_000, 0)
	s.Now = func() time.Time { return now }
	tok := s.Sign("r1", "step-1", 2, "att1")
	if g, err := s.Verify(tok); err != nil || g.Runner != "r1" || g.Step != "step-1" || g.Fence != 2 || g.Attachment != "att1" {
		t.Fatalf("verify %+v %v", g, err)
	}
	other, _ := NewSigner()
	other.Now = s.Now
	for name, bad := range map[string]string{
		"other key": other.Sign("r1", "step-1", 2, "att1"),
		"altered":   strings.Replace(tok, tok[:4], "eyJy", 1) + "x",
		"no sig":    strings.Split(tok, ".")[0],
		"empty":     "",
		"long":      strings.Repeat("a", protocol.MaxAttachmentToken) + "." + "b",
	} {
		if _, err := s.Verify(bad); !errors.Is(err, ErrToken) {
			t.Errorf("%s accepted", name)
		}
	}
	now = now.Add(TokenTTL)
	if _, err := s.Verify(tok); !errors.Is(err, ErrToken) {
		t.Fatal("expired token accepted")
	}
}

// AC: the endpoint serves a sent attachment only with a valid token for that attachment whose attempt is current.
func TestDownload(t *testing.T) {
	t.Parallel()
	s, _ := NewSigner()
	h := &Handler{Signer: s, Attachments: fakeWorkflow{}}
	mux := http.NewServeMux()
	h.Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	get := func(id, tok string) (int, string) {
		req, _ := http.NewRequestWithContext(t.Context(), "GET", srv.URL+protocol.AttachmentPath+id, nil)
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	if c, body := get("att1", s.Sign("r1", "step-1", 2, "att1")); c != http.StatusOK || body != "hello" {
		t.Fatalf("download %d %q", c, body)
	}
	if c, _ := get("att1", ""); c != http.StatusUnauthorized {
		t.Fatalf("no token %d", c)
	}
	if c, _ := get("att2", s.Sign("r1", "step-1", 2, "att1")); c != http.StatusUnauthorized {
		t.Fatalf("token of another attachment %d", c)
	}
	if c, _ := get("att1", s.Sign("r1", "step-1", 1, "att1")); c != http.StatusGone {
		t.Fatalf("ended attempt %d", c)
	}
	if c, _ := get("att1", s.Sign("r2", "step-1", 2, "att1")); c != http.StatusGone {
		t.Fatalf("other runner %d", c)
	}
	if c, _ := get("att9", s.Sign("r1", "step-1", 2, "att9")); c != http.StatusNotFound {
		t.Fatalf("unknown attachment %d", c)
	}
}
