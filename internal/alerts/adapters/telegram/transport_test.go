package telegram_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/alerts/adapters/telegram"
	"github.com/tr1gl1de/kindevai/internal/alerts/app"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
)

// provider stands for the platform's Telegram transport: it gives a client per call and records which settings
// generation and timeout each Bot API method went out with.
type provider struct {
	mu     sync.Mutex
	gen    int
	client map[int]*http.Client // per generation
	calls  []string             // "<generation> <method> <timeout>"
	getErr error                // no client can be given
	doErr  error                // every call fails
}

type providerClient struct {
	p       *provider
	gen     int
	timeout time.Duration
}

func (p *provider) get(_ context.Context, timeout time.Duration) (telegram.Doer, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.getErr != nil {
		return nil, p.getErr
	}
	return providerClient{p: p, gen: p.gen, timeout: timeout}, nil
}

func (c providerClient) Do(req *http.Request) (*http.Response, error) {
	c.p.mu.Lock()
	method := req.URL.Path[strings.LastIndex(req.URL.Path, "/")+1:]
	c.p.calls = append(c.p.calls, fmt.Sprintf("%d %s %s", c.gen, method, c.timeout))
	hc, err := c.p.client[c.gen], c.p.doErr
	c.p.mu.Unlock()
	if err != nil {
		return nil, err
	}
	resp, err := hc.Do(req)
	var ue *url.Error
	if errors.As(err, &ue) { // as the platform's transport: no URL (and so no token) in the error
		return nil, ue.Err
	}
	return resp, err
}

func (p *provider) seen() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return strings.Join(p.calls, "; ")
}

// Messages, edits and uploads take their client from the transport, each with the timeout it had before: 15s for a
// message or an edit, none for an upload (the delivery's context bounds it).
func TestEveryCallGoesThroughTheTransportsClient(t *testing.T) {
	t.Parallel()
	api, uploads := &fakeAPI{result: `{"message_id":77}`}, &fakeUploads{}
	srv, upSrv := httptestServer(t, api), httptestServer(t, uploads)
	p := &provider{client: map[int]*http.Client{0: srv.Client()}}
	s, _ := newSender(t, &fakeAPI{}, bot{token: token})
	// A Client is set too: with a transport it must not be used (its server would not know the bot).
	s.APIBase, s.Transport = srv.URL, p.get
	s.Messages = &memMessages{rows: map[string]app.DecisionMessage{"k": {Key: "k", Chat: 42, MessageID: 77,
		Payload: app.SendPayload{ChatID: 42, Text: "Which?"}}}}

	if err := s.Deliver(t.Context(), delivery(t, app.SendPayload{ChatID: 42, Text: "hi"})); err != nil {
		t.Fatal(err)
	}
	if err := s.EditDecision(t.Context(), editDelivery(t, app.EditPayload{Key: "k", Text: "Answered"})); err != nil {
		t.Fatal(err)
	}
	p.mu.Lock()
	p.client[0] = upSrv.Client()
	p.mu.Unlock()
	s.APIBase = upSrv.URL
	docs := &telegram.DocumentSender{Sender: s, Files: memFiles{"A1": "# Report", "A2": "a,b\n1,2"},
		Recipients: &recipients{allowed: true}}
	if err := docs.Deliver(t.Context(), docDelivery(t, "A1")); err != nil {
		t.Fatal(err)
	}
	if err := docs.Deliver(t.Context(), docDelivery(t, "A1", "A2")); err != nil {
		t.Fatal(err)
	}

	want := "0 sendMessage 15s; 0 editMessageText 15s; 0 sendDocument 0s; 0 sendMediaGroup 0s"
	if got := p.seen(); got != want {
		t.Fatalf("calls through the transport:\n got %s\nwant %s", got, want)
	}
	if len(api.paths) != 2 || len(uploads.got) != 2 {
		t.Fatalf("the Bot API got %d messages and %d uploads", len(api.paths), len(uploads.got))
	}
}

// A saved change of the settings reaches the next message: the sender asks for the client on every call.
func TestTheNextCallUsesTheClientOfTheNewSettings(t *testing.T) {
	t.Parallel()
	direct, proxied := &fakeAPI{}, &fakeAPI{}
	srvA, srvB := httptestServer(t, direct), httptestServer(t, proxied)
	// The second generation's client reaches the API by another route (here: every request lands on srvB).
	rerouted := &http.Client{Transport: rewrite{to: srvB.URL, rt: srvB.Client().Transport}}
	p := &provider{client: map[int]*http.Client{0: srvA.Client(), 1: rerouted}}
	s, _ := newSender(t, &fakeAPI{}, bot{token: token})
	s.APIBase, s.Transport = srvA.URL, p.get

	if err := s.Deliver(t.Context(), delivery(t, app.SendPayload{ChatID: 42, Text: "one"})); err != nil {
		t.Fatal(err)
	}
	p.mu.Lock()
	p.gen = 1
	p.mu.Unlock()
	if err := s.Deliver(t.Context(), delivery(t, app.SendPayload{ChatID: 43, Text: "two"})); err != nil {
		t.Fatal(err)
	}
	if got := p.seen(); got != "0 sendMessage 15s; 1 sendMessage 15s" {
		t.Fatalf("calls = %s", got)
	}
	if len(direct.bodies) != 1 || direct.bodies[0]["text"] != "one" || len(proxied.bodies) != 1 || proxied.bodies[0]["text"] != "two" {
		t.Fatalf("direct got %v, the new route got %v", direct.bodies, proxied.bodies)
	}
}

// rewrite sends every request to another server, as a proxy does.
type rewrite struct {
	to string
	rt http.RoundTripper
}

func (r rewrite) RoundTrip(req *http.Request) (*http.Response, error) {
	u, err := url.Parse(r.to)
	if err != nil {
		return nil, err
	}
	req = req.Clone(req.Context())
	req.URL.Scheme, req.URL.Host = u.Scheme, u.Host
	return r.rt.RoundTrip(req)
}

// A transport failure (the proxy is down, refuses the login, the settings cannot be read) is retried by the outbox
// and keeps the transport's reason reachable; the error and the log never hold the bot token.
func TestTransportFailuresAreRetriedAndHideTheToken(t *testing.T) {
	t.Parallel()
	down := errors.New("telegram: proxy unreachable")
	for name, p := range map[string]*provider{
		"the call fails":       {doErr: down},
		"no client to be had":  {getErr: down},
		"a failure with a URL": {doErr: &url.Error{Op: "Post", URL: "https://api.telegram.org/bot" + token + "/sendMessage", Err: down}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			api, logs := &fakeUploads{}, &bytes.Buffer{}
			docs := newDocSender(t, api, &recipients{allowed: true}, logs)
			docs.Transport = p.get
			for what, err := range map[string]error{
				"message":  docs.Sender.Deliver(t.Context(), delivery(t, app.SendPayload{ChatID: 42, Text: "hi"})),
				"document": docs.Deliver(t.Context(), docDelivery(t, "A1")),
			} {
				if err == nil || messaging.IsPermanent(err) || !errors.Is(err, down) {
					t.Fatalf("%s: err = %v, want a retryable error wrapping the transport's", what, err)
				}
				if strings.Contains(err.Error(), token) || strings.Contains(logs.String(), token) {
					t.Fatalf("%s: the bot token leaked: %v\n%s", what, err, logs)
				}
			}
			if len(api.got) != 0 {
				t.Fatalf("%d requests went out without the transport", len(api.got))
			}
		})
	}
}
