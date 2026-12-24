package httpapi

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/runners/terminal/adapters/recording"
)

// KIN-635: a recording is up to 32 MiB; on a slow link it must not be cut at the server's WriteTimeout.
func TestRecordingDownloadOutlivesTheServerWriteTimeout(t *testing.T) {
	t.Parallel()
	e := newEnv(t, true)
	st := &recording.Store{Root: e.recRoot}
	rec, err := st.Start("r1", "s9", 80, 24, time.Unix(1_800_000_000, 0))
	if err != nil {
		t.Fatal(err)
	}
	chunk := bytes.Repeat([]byte("x"), 64<<10)
	for range 256 { // 16 MiB: far more than the socket buffers hold
		rec.Write(time.Unix(1_800_000_001, 0), chunk)
	}
	if err := rec.Close(); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(e.srv.Config.Handler)
	srv.Config.WriteTimeout = 100 * time.Millisecond
	srv.Start()
	t.Cleanup(srv.Close)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+"/api/runners/r1/terminal/recordings/s9", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	time.Sleep(300 * time.Millisecond) // the slow link: nothing is read until the server's timeout has passed
	n, err := io.Copy(io.Discard, resp.Body)
	if err != nil || n != resp.ContentLength || n < 16<<20 {
		t.Fatalf("downloaded %d of %d bytes: %v", n, resp.ContentLength, err)
	}
}
