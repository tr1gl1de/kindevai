package telegram_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/identity/adapters/telegram"
	"github.com/tr1gl1de/kindevai/internal/identity/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
)

const token = "123456:AAH-test-token"

// botAPI answers getUpdates with queued batches and records every call.
type botAPI struct {
	mu       sync.Mutex
	batches  []string
	queries  []string
	answered []string
	status   int
}

func (b *botAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	switch {
	case strings.HasSuffix(r.URL.Path, "/getUpdates"):
		b.queries = append(b.queries, r.URL.RawQuery)
		if b.status != 0 {
			w.WriteHeader(b.status)
			_, _ = io.WriteString(w, `{"ok":false,"error_code":409,"description":"Conflict: webhook is active"}`)
			return
		}
		res := "[]"
		if len(b.batches) > 0 {
			res, b.batches = b.batches[0], b.batches[1:]
		}
		_, _ = io.WriteString(w, `{"ok":true,"result":`+res+`}`)
	case strings.HasSuffix(r.URL.Path, "/answerCallbackQuery"):
		var m map[string]any
		_ = json.NewDecoder(r.Body).Decode(&m)
		id, _ := m["callback_query_id"].(string)
		b.answered = append(b.answered, id)
		_, _ = io.WriteString(w, `{"ok":true,"result":true}`)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

type inbox struct {
	mu     sync.Mutex
	events []messaging.InboundEvent
	err    error
}

func (i *inbox) Receive(_ context.Context, e messaging.InboundEvent) (bool, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.err != nil {
		return false, i.err
	}
	i.events = append(i.events, e)
	return true, nil
}

func newPoller(t *testing.T, api *botAPI, in *inbox) *telegram.Poller {
	t.Helper()
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	return telegram.NewPoller(telegram.PollerConfig{
		Token:   func(context.Context) (string, error) { return token, nil },
		Pending: func(context.Context) (bool, error) { return true, nil },
		Inbox:   in, APIBase: srv.URL, Client: srv.Client(),
	})
}

func TestPollOnceForwardsStepUpCallbacks(t *testing.T) {
	t.Parallel()
	data := domain.StepUpCallbackData(strings.Repeat("ab", 16), true)
	api := &botAPI{batches: []string{`[
		{"update_id":10,"callback_query":{"id":"cb1","from":{"id":501},"data":"` + data + `"}},
		{"update_id":11,"message":{"text":"hi"}},
		{"update_id":12,"callback_query":{"id":"cb2","from":{"id":501},"data":"other:1"}}]`}}
	in := &inbox{}
	p := newPoller(t, api, in)
	if err := p.PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(in.events) != 1 {
		t.Fatalf("inbox events = %+v, want 1", in.events)
	}
	e := in.events[0]
	if e.Source != "telegram" || e.DeliveryID != "callback:cb1" || e.Topic != telegram.TopicStepUpCallback {
		t.Fatalf("event = %+v", e)
	}
	var cb telegram.Callback
	if err := json.Unmarshal(e.Payload, &cb); err != nil || cb.TelegramID != 501 || cb.Data != data {
		t.Fatalf("payload = %s (%v)", e.Payload, err)
	}
	if len(api.answered) != 1 || api.answered[0] != "cb1" {
		t.Fatalf("answered = %v", api.answered)
	}
	if !strings.Contains(api.queries[0], "allowed_updates") {
		t.Fatalf("query = %s", api.queries[0])
	}
	// The next poll confirms the processed updates.
	if err := p.PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(api.queries[1], "offset=13") {
		t.Fatalf("second query = %s, want offset=13", api.queries[1])
	}
}

func TestPollOnceKeepsOffsetWhenInboxFails(t *testing.T) {
	t.Parallel()
	data := domain.StepUpCallbackData(strings.Repeat("ab", 16), true)
	api := &botAPI{batches: []string{`[{"update_id":10,"callback_query":{"id":"cb1","from":{"id":501},"data":"` + data + `"}}]`}}
	in := &inbox{err: errors.New("disk full")}
	p := newPoller(t, api, in)
	if err := p.PollOnce(t.Context()); err == nil {
		t.Fatal("want error")
	}
	_ = p.PollOnce(t.Context())
	if strings.Contains(api.queries[1], "offset=11") {
		t.Fatalf("offset advanced past an unstored update: %s", api.queries[1])
	}
	if len(api.answered) != 0 {
		t.Fatal("answered an unstored callback")
	}
}

func TestPollOnceErrorHidesToken(t *testing.T) {
	t.Parallel()
	api := &botAPI{status: http.StatusConflict}
	p := newPoller(t, api, &inbox{})
	err := p.PollOnce(t.Context())
	if err == nil || strings.Contains(err.Error(), token) {
		t.Fatalf("err = %v", err)
	}
}

func TestPollOnceWithoutBot(t *testing.T) {
	t.Parallel()
	p := telegram.NewPoller(telegram.PollerConfig{
		Token:   func(context.Context) (string, error) { return "", domain.ErrNotFound },
		Pending: func(context.Context) (bool, error) { return true, nil },
		Inbox:   &inbox{},
	})
	if err := p.PollOnce(t.Context()); !errors.Is(err, telegram.ErrNoBot) {
		t.Fatalf("err = %v, want ErrNoBot", err)
	}
}

func TestRunStopsWithContext(t *testing.T) {
	t.Parallel()
	api := &botAPI{}
	in := &inbox{}
	pending := make(chan bool, 1)
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	p := telegram.NewPoller(telegram.PollerConfig{
		Token: func(context.Context) (string, error) { return token, nil },
		Pending: func(context.Context) (bool, error) {
			select {
			case pending <- true:
			default:
			}
			return false, nil
		},
		Inbox: in, APIBase: srv.URL, Client: srv.Client(),
	})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { p.Run(ctx); close(done) }()
	<-pending // checked at least once
	p.Wake()
	cancel()
	<-done
	if len(api.queries) != 0 {
		t.Fatalf("polled Telegram without a pending challenge: %v", api.queries)
	}
}

// KIN-347: a full batch of callbacks on the longest messages Telegram allows (escaped, each a reply to another one) is read
// whole; a cut answer would never move the offset.
func TestPollOnceReadsAFullBatchOfLongMessages(t *testing.T) {
	t.Parallel()
	text := strings.Repeat(`ж`, 4096)
	var batch []string
	for i := range 20 {
		batch = append(batch, fmt.Sprintf(`{"update_id":%d,"callback_query":{"id":"cb%d","from":{"id":501},"message":{"text":"%s","reply_to_message":{"text":"%s"}},"data":"%s"}}`,
			i+10, i, text, text, domain.StepUpCallbackData(strings.Repeat("ab", 16), true)))
	}
	answer := "[" + strings.Join(batch, ",") + "]"
	api, in := &botAPI{batches: []string{answer}}, &inbox{}
	if err := newPoller(t, api, in).PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(in.events) != 20 || !strings.Contains(api.queries[0], "limit=20") {
		t.Fatalf("%d events of %d bytes, query %s", len(in.events), len(answer), api.queries[0])
	}
	api.batches = []string{`["` + strings.Repeat("x", 4<<20) + `"]`}
	if err := newPoller(t, api, in).PollOnce(t.Context()); err == nil || !strings.Contains(err.Error(), "Kindevai's limit") {
		t.Fatalf("over the limit: %v", err)
	}
}

// KIN-498: callbacks of another feature's buttons are routed to its inbox topic through the same single reader;
// others are still confirmed and skipped.
func TestPollOnceRoutesOtherCallbacksToTheirTopic(t *testing.T) {
	t.Parallel()
	api := &botAPI{batches: []string{`[
		{"update_id":10,"callback_query":{"id":"cb1","from":{"id":501},"data":"dq:abc:1:xyz"}},
		{"update_id":11,"callback_query":{"id":"cb2","from":{"id":501},"data":"other:1"}}]`}}
	in := &inbox{}
	p := newPoller(t, api, in)
	p.AddRoute(telegram.Route{Topic: "telegram.decision_callback",
		Match:   func(d string) bool { return strings.HasPrefix(d, "dq:") },
		Pending: func(context.Context) (bool, error) { return false, nil }})
	if err := p.PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(in.events) != 1 || in.events[0].Topic != "telegram.decision_callback" || in.events[0].DeliveryID != "callback:cb1" {
		t.Fatalf("events %+v", in.events)
	}
	var cb telegram.Callback
	if err := json.Unmarshal(in.events[0].Payload, &cb); err != nil || cb.TelegramID != 501 || cb.Data != "dq:abc:1:xyz" {
		t.Fatalf("payload %s", in.events[0].Payload)
	}
	if len(api.answered) != 1 || api.answered[0] != "cb1" {
		t.Fatalf("answered %v", api.answered)
	}
}

// KIN-498: the poller also polls while a route has something pending (a decision message with buttons is open).
func TestRunPollsWhileARouteIsPending(t *testing.T) {
	t.Parallel()
	api := &botAPI{}
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	p := telegram.NewPoller(telegram.PollerConfig{
		Token:   func(context.Context) (string, error) { return token, nil },
		Pending: func(context.Context) (bool, error) { return false, nil },
		Inbox:   &inbox{}, APIBase: srv.URL, Client: srv.Client(),
	})
	polled := make(chan struct{})
	var once sync.Once
	p.AddRoute(telegram.Route{Topic: "t", Match: func(string) bool { return false },
		Pending: func(context.Context) (bool, error) {
			api.mu.Lock()
			n := len(api.queries)
			api.mu.Unlock()
			if n > 0 {
				once.Do(func() { close(polled) })
			}
			return true, nil
		}})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { p.Run(ctx); close(done) }()
	<-polled
	cancel()
	<-done
}
