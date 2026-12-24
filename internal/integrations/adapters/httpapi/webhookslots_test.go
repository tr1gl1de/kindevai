package httpapi

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/ratelimit"
)

// stalledBody is a request body that never arrives; reading is closed once the handler holds a slot and reads it.
type stalledBody struct {
	once    sync.Once
	reading chan<- struct{}
	r       *io.PipeReader
}

func (b *stalledBody) Read(p []byte) (int, error) {
	b.once.Do(func() { b.reading <- struct{}{} })
	return b.r.Read(p)
}

// stall sends a delivery from addr whose body never arrives. It reports on reading once the body is read, or on
// refused with the answer; the request ends with the test.
func (e *env) stall(t *testing.T, addr string, reading chan<- struct{}, refused chan<- *httptest.ResponseRecorder) {
	t.Helper()
	pr, pw := io.Pipe()
	ctx, cancel := context.WithCancel(context.WithoutCancel(t.Context()))
	req := httptest.NewRequestWithContext(ctx, "POST", "/api/webhooks/github", &stalledBody{reading: reading, r: pr})
	req.RemoteAddr = addr + ":1234"
	req.Header.Set("X-Hub-Signature-256", hubSign([]byte("x")))
	done := make(chan struct{})
	go func() {
		defer close(done)
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, req)
		refused <- w
	}()
	t.Cleanup(func() {
		cancel()
		_ = pw.CloseWithError(io.ErrUnexpectedEOF)
		<-done
	})
}

func (e *env) signedDelivery(t *testing.T, addr string) *httptest.ResponseRecorder {
	t.Helper()
	body := []byte(`{"action":"opened","repository":{"full_name":"acme/api"}}`)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	req := httptest.NewRequestWithContext(ctx, "POST", "/api/webhooks/github", bytes.NewReader(body))
	req.RemoteAddr = addr + ":443"
	req.Header.Set("X-GitHub-Delivery", "d-"+addr)
	req.Header.Set("X-GitHub-Event", "pull_request")
	req.Header.Set("X-Hub-Signature-256", hubSign(body))
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, req)
	if ctx.Err() != nil {
		t.Fatal("the delivery hung waiting for a slot")
	}
	return w
}

// KIN-635: an unauthenticated client stalling its bodies cannot take every slot, so GitHub's signed deliveries are
// still accepted.
func TestStalledClientDoesNotBlockSignedDeliveries(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.configureGitHub(t)
	e.handler.WebhookSlotWait = 50 * time.Millisecond
	reading, refused := make(chan struct{}, 8), make(chan *httptest.ResponseRecorder, 8)
	for range webhookConcurrency {
		e.stall(t, "198.51.100.1", reading, refused)
	}
	for range webhookPerClient {
		<-reading
	}
	select { // the client's further request is turned away
	case w := <-refused:
		if w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") == "" {
			t.Fatalf("over the client's share: %d %s", w.Code, w.Body)
		}
	case <-reading:
		t.Fatal("one client holds every slot")
	}
	if w := e.signedDelivery(t, "192.0.2.7"); w.Code != http.StatusOK {
		t.Fatalf("delivery: %d %s", w.Code, w.Body)
	}
}

// KIN-635: with every slot taken a delivery is refused quickly (503, Retry-After) instead of hanging.
func TestDeliveryIsRefusedQuicklyWhenEverySlotIsTaken(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.configureGitHub(t)
	e.handler.WebhookSlotWait = 50 * time.Millisecond
	reading, refused := make(chan struct{}, 8), make(chan *httptest.ResponseRecorder, 8)
	for _, addr := range []string{"198.51.100.1", "198.51.100.2", "198.51.100.3", "198.51.100.4"} {
		e.stall(t, addr, reading, refused)
	}
	for range webhookConcurrency {
		<-reading
	}
	if w := e.signedDelivery(t, "192.0.2.7"); w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") == "" {
		t.Fatalf("delivery: %d %s", w.Code, w.Body)
	}
}

// KIN-635: deliveries are limited per client address, as the YouTrack webhook's are.
func TestGitHubWebhookIsLimitedPerClient(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.configureGitHub(t)
	e.handler.WebhookLimiter = ratelimit.New(ratelimit.Config{Burst: 1, Every: time.Hour, MaxKeys: 10}, time.Now)
	if w := e.signedDelivery(t, "192.0.2.7"); w.Code != http.StatusOK {
		t.Fatalf("first: %d %s", w.Code, w.Body)
	}
	if w := e.signedDelivery(t, "192.0.2.7"); w.Code != http.StatusTooManyRequests {
		t.Fatalf("second: %d %s", w.Code, w.Body)
	}
	if w := e.signedDelivery(t, "192.0.2.8"); w.Code != http.StatusOK {
		t.Fatalf("another client: %d %s", w.Code, w.Body)
	}
}

// KIN-635: the addresses of one IPv6 /64 are one client, as for the rate limit, so rotating them inside it does not
// take every slot.
func TestIPv6SubnetIsOneClientOfTheWebhookSlots(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.configureGitHub(t)
	e.handler.WebhookSlotWait = 50 * time.Millisecond
	reading, refused := make(chan struct{}, 8), make(chan *httptest.ResponseRecorder, 8)
	for _, addr := range []string{"[2001:db8::1]", "[2001:db8::2]", "[2001:db8::3]", "[2001:db8::4]"} {
		e.stall(t, addr, reading, refused)
	}
	for range webhookPerClient {
		<-reading
	}
	select {
	case w := <-refused:
		if w.Code != http.StatusServiceUnavailable {
			t.Fatalf("over the subnet's share: %d %s", w.Code, w.Body)
		}
	case <-reading:
		t.Fatal("one /64 holds every slot")
	}
	if w := e.signedDelivery(t, "192.0.2.7"); w.Code != http.StatusOK {
		t.Fatalf("delivery: %d %s", w.Code, w.Body)
	}
}
