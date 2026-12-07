package controlplane

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/connection/domain"
)

// AC (KIN-132): an agent artifact is POSTed with its token, size and manifest headers; a refusal is typed with its
// status and code; an early refusal of a large body (the KIN-131 follow-up) is read, never taken for a network
// failure, and the body is not sent.
func TestUploadOutput(t *testing.T) {
	t.Parallel()
	var bodyRead atomic.Int64
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name, _ := url.QueryUnescape(r.Header.Get(protocol.OutputNameHeader))
		switch {
		case r.URL.Path != protocol.OutputsPath || r.Method != http.MethodPost:
			http.NotFound(w, r)
		case r.Header.Get("Authorization") != "Bearer tok":
			w.WriteHeader(http.StatusUnauthorized)
		case name == "big.zip": // refused before the body is read
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			_ = json.NewEncoder(w).Encode(protocol.OutputRefused{Error: "file_too_large", Limit: 10})
		default:
			b, _ := io.ReadAll(r.Body)
			bodyRead.Add(int64(len(b)))
			if string(b) != "hello" || r.ContentLength != 5 || r.Header.Get(protocol.OutputSHA256Header) != "abc" || name != "rapport é.md" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(protocol.OutputStored{ID: "a1", Name: name, Kind: "markdown", Size: 5})
		}
	}))
	t.Cleanup(ts.Close)
	srv, err := domain.ParseServerURL(ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	c := New()
	c.rootCAs = ts.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
	got, err := c.UploadOutput(t.Context(), srv, "tok", "rapport é.md", "abc", 5, strings.NewReader("hello"))
	if err != nil || got.ID != "a1" {
		t.Fatalf("upload %+v %v", got, err)
	}
	var ref *OutputRefusedError
	if _, err := c.UploadOutput(t.Context(), srv, "bad", "a.md", "abc", 5, strings.NewReader("hello")); !errors.As(err, &ref) || ref.Status != http.StatusUnauthorized {
		t.Fatalf("bad token: %v", err)
	}
	before := bodyRead.Load()
	const big = 64 << 20
	_, err = c.UploadOutput(t.Context(), srv, "tok", "big.zip", "abc", big, io.LimitReader(zeros{}, big))
	if !errors.As(err, &ref) || ref.Status != http.StatusRequestEntityTooLarge || ref.Code != "file_too_large" {
		t.Fatalf("early refusal: %v", err)
	}
	if bodyRead.Load() != before {
		t.Fatal("the refused body was read")
	}
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}
