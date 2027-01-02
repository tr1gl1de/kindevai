package telegram_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/identity/adapters/telegram"
	"github.com/tr1gl1de/kindevai/internal/identity/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
)

// longPollAPI is a Bot API that behaves like Telegram's long poll: getUpdates returns the queued updates at or past
// the offset, and with none of them holds the request until the caller gives up.
type longPollAPI struct {
	mu       sync.Mutex
	updates  []queued
	offsets  []string // the offset of every getUpdates, "" when it had none
	inFlight int
	overlap  bool
	answered []string
	status   int // answers getUpdates with this status when set

	polls   chan string   // every getUpdates that arrived (its offset); never blocks the handler
	release chan struct{} // ends one held getUpdates with an empty answer
}

type queued struct {
	id   int64
	json string
}

func newLongPollAPI(t *testing.T) (*longPollAPI, *httptest.Server) {
	t.Helper()
	a := &longPollAPI{polls: make(chan string, 1000), release: make(chan struct{})}
	srv := httptest.NewServer(a)
	t.Cleanup(srv.Close)
	return a, srv
}

func (a *longPollAPI) add(id int64, callbackID, data string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.updates = append(a.updates, queued{id: id, json: fmt.Sprintf(
		`{"update_id":%d,"callback_query":{"id":%q,"from":{"id":501},"data":%q}}`, id, callbackID, data)})
}

func (a *longPollAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case strings.HasSuffix(r.URL.Path, "/getUpdates"):
		offset := r.URL.Query().Get("offset")
		from, _ := strconv.ParseInt(offset, 10, 64)
		a.mu.Lock()
		a.offsets = append(a.offsets, offset)
		a.inFlight++
		if a.inFlight > 1 {
			a.overlap = true
		}
		status := a.status
		var out []string
		for _, u := range a.updates {
			if u.id >= from {
				out = append(out, u.json)
			}
		}
		a.mu.Unlock()
		a.polls <- offset
		defer func() {
			a.mu.Lock()
			a.inFlight--
			a.mu.Unlock()
		}()
		switch {
		case status != 0:
			w.WriteHeader(status)
			_, _ = io.WriteString(w, `{"ok":false,"error_code":409,"description":"Conflict: terminated by other getUpdates request"}`)
		case len(out) == 0:
			select { // the long poll: nothing to return until its time is over or the caller leaves
			case <-r.Context().Done():
			case <-a.release:
				_, _ = io.WriteString(w, `{"ok":true,"result":[]}`)
			}
		default:
			_, _ = io.WriteString(w, `{"ok":true,"result":[`+strings.Join(out, ",")+`]}`)
		}
	case strings.HasSuffix(r.URL.Path, "/answerCallbackQuery"):
		var m map[string]any
		_ = json.NewDecoder(r.Body).Decode(&m)
		id, _ := m["callback_query_id"].(string)
		a.mu.Lock()
		a.answered = append(a.answered, id)
		a.mu.Unlock()
		_, _ = io.WriteString(w, `{"ok":true,"result":true}`)
	case strings.HasSuffix(r.URL.Path, "/getMe"):
		a.mu.Lock()
		status := a.status
		a.mu.Unlock()
		if status != 0 {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, `{"ok":false,"description":"refused"}`)
			return
		}
		_, _ = io.WriteString(w, `{"ok":true,"result":{"id":1,"is_bot":true,"username":"kin_bot"}}`)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// nextPoll waits for the next getUpdates and returns its offset.
func (a *longPollAPI) nextPoll(t *testing.T) string {
	t.Helper()
	select {
	case o := <-a.polls:
		return o
	case <-t.Context().Done():
		t.Fatal("no getUpdates arrived")
		return ""
	}
}

// dedupInbox keeps one event per delivery id, as the durable inbox does.
type dedupInbox struct {
	mu   sync.Mutex
	seen map[string]int // delivery id -> times received
}

func (i *dedupInbox) Receive(_ context.Context, e messaging.InboundEvent) (bool, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.seen == nil {
		i.seen = map[string]int{}
	}
	i.seen[e.DeliveryID]++
	return i.seen[e.DeliveryID] == 1, nil
}

func (i *dedupInbox) ids() map[string]int {
	i.mu.Lock()
	defer i.mu.Unlock()
	out := map[string]int{}
	for k, v := range i.seen {
		out[k] = v
	}
	return out
}

// generations is a transport provider: every change of the settings gives the next client, and each client records
// the methods that went through it.
type generations struct {
	client *http.Client
	mu     sync.Mutex
	gen    int
	calls  map[int][]string // generation -> Bot API methods
	err    error            // returned by every client's Do when set
}

type genDoer struct {
	g   *generations
	gen int
}

func (g *generations) transport(context.Context, time.Duration) (telegram.Doer, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return genDoer{g: g, gen: g.gen}, nil
}

func (g *generations) change() {
	g.mu.Lock()
	g.gen++
	g.mu.Unlock()
}

func (g *generations) methods(gen int) []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.calls[gen]...)
}

func (d genDoer) Do(req *http.Request) (*http.Response, error) {
	d.g.mu.Lock()
	if d.g.calls == nil {
		d.g.calls = map[int][]string{}
	}
	d.g.calls[d.gen] = append(d.g.calls[d.gen], req.URL.Path[strings.LastIndex(req.URL.Path, "/")+1:])
	err := d.g.err
	d.g.mu.Unlock()
	if err != nil {
		return nil, err
	}
	resp, err := d.g.client.Do(req)
	var ue *url.Error
	if errors.As(err, &ue) { // as the platform's transport: no URL (and so no token) in the error
		return nil, ue.Err
	}
	return resp, err
}

// lockedBuffer is a log sink the poller's goroutine and the test may touch together.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// run starts p.Run and stops it (and waits for it) when the test ends.
func run(t *testing.T, p *telegram.Poller) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		p.Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
}

func stepUpData(confirm bool) string {
	return domain.StepUpCallbackData(strings.Repeat("ab", 16), confirm)
}

func TestReconfigureRestartsTheLongPollOnTheNewTransportWithTheSameOffset(t *testing.T) {
	t.Parallel()
	api, srv := newLongPollAPI(t)
	api.add(10, "cb1", stepUpData(true))
	gens := &generations{client: srv.Client()}
	in := &dedupInbox{}
	logs := &lockedBuffer{}
	p := telegram.NewPoller(telegram.PollerConfig{
		Token:   func(context.Context) (string, error) { return token, nil },
		Pending: func(context.Context) (bool, error) { return true, nil },
		Inbox:   in, APIBase: srv.URL, Transport: gens.transport,
		Logger: slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
	})
	run(t, p)

	if o := api.nextPoll(t); o != "" {
		t.Fatalf("first getUpdates offset = %q, want none", o)
	}
	if o := api.nextPoll(t); o != "11" { // update 10 is stored; this poll is held open by the API
		t.Fatalf("second getUpdates offset = %q, want 11", o)
	}
	// The Owner saves a proxy while the long poll is open. Telegram meanwhile has the next update, which the
	// interrupted poll never returned.
	gens.change()
	api.add(11, "cb2", stepUpData(false))
	p.Reconfigure()
	if o := api.nextPoll(t); o != "11" {
		t.Fatalf("getUpdates after Reconfigure offset = %q, want the same 11", o)
	}
	if o := api.nextPoll(t); o != "12" {
		t.Fatalf("next getUpdates offset = %q, want 12", o)
	}

	if got := in.ids(); len(got) != 2 || got["callback:cb1"] != 1 || got["callback:cb2"] != 1 {
		t.Fatalf("inbox deliveries = %v, want cb1 and cb2 once each", got)
	}
	if got := strings.Join(gens.methods(0), ","); got != "getUpdates,answerCallbackQuery,getUpdates" {
		t.Fatalf("calls on the old transport = %s", got)
	}
	if got := strings.Join(gens.methods(1), ","); got != "getUpdates,answerCallbackQuery,getUpdates" {
		t.Fatalf("calls on the new transport = %s", got)
	}
	if s := logs.String(); s != "" {
		t.Fatalf("the restart of the long poll was logged:\n%s", s)
	}
	if st := p.Status(); st.State != telegram.PollOK || st.Reason != "" {
		t.Fatalf("status = %+v, want ok", st)
	}
}

func TestReconfigureWithoutARunningPollIsHarmless(t *testing.T) {
	t.Parallel()
	api, srv := newLongPollAPI(t)
	api.add(7, "cb1", stepUpData(true))
	in := &dedupInbox{}
	p := telegram.NewPoller(telegram.PollerConfig{
		Token:   func(context.Context) (string, error) { return token, nil },
		Pending: func(context.Context) (bool, error) { return true, nil },
		Inbox:   in, APIBase: srv.URL, Client: srv.Client(),
	})
	p.Reconfigure()
	p.Reconfigure()
	if err := p.PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := in.ids(); got["callback:cb1"] != 1 {
		t.Fatalf("inbox deliveries = %v", got)
	}
}

func TestModeAlwaysPollsWithNothingPending(t *testing.T) {
	t.Parallel()
	api, srv := newLongPollAPI(t)
	p := telegram.NewPoller(telegram.PollerConfig{
		Token: func(context.Context) (string, error) { return token, nil },
		Pending: func(context.Context) (bool, error) {
			t.Error("the mode always must not ask for pending answers")
			return false, nil
		},
		Always: func(context.Context) (bool, error) { return true, nil },
		Inbox:  &dedupInbox{}, APIBase: srv.URL, Client: srv.Client(),
	})
	run(t, p)
	api.nextPoll(t)
}

func TestModeOnDemandPollsOnlyWhilePending(t *testing.T) {
	t.Parallel()
	for name, always := range map[string]func(context.Context) (bool, error){
		"no mode source":  nil,
		"on demand":       func(context.Context) (bool, error) { return false, nil },
		"mode unreadable": func(context.Context) (bool, error) { return false, errors.New("db is locked") },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			api, srv := newLongPollAPI(t)
			var mu sync.Mutex
			pending, checks := false, 0
			checked := make(chan struct{}, 1000)
			p := telegram.NewPoller(telegram.PollerConfig{
				Token: func(context.Context) (string, error) { return token, nil },
				Pending: func(context.Context) (bool, error) {
					mu.Lock()
					defer mu.Unlock()
					checks++
					checked <- struct{}{}
					return pending, nil
				},
				Always: always,
				Inbox:  &dedupInbox{}, APIBase: srv.URL, Client: srv.Client(), Idle: time.Millisecond,
			})
			run(t, p)
			for range 5 { // five idle rounds without a single getUpdates
				select {
				case <-checked:
				case <-t.Context().Done():
					t.Fatal("pending was not checked")
				}
			}
			api.mu.Lock()
			n := len(api.offsets)
			api.mu.Unlock()
			if n != 0 {
				t.Fatalf("getUpdates was called %d times with nothing pending", n)
			}
			mu.Lock()
			pending = true
			mu.Unlock()
			api.nextPoll(t)
		})
	}
}

// The mode is switched from "always" to "on demand" while the poller runs: the long poll in flight ends and, with
// nothing pending, no other one starts.
func TestSwitchingFromAlwaysToOnDemandStopsThePolling(t *testing.T) {
	t.Parallel()
	api, srv := newLongPollAPI(t)
	var always atomic.Bool
	always.Store(true)
	checked := make(chan struct{}, 1000)
	logs := &lockedBuffer{}
	p := telegram.NewPoller(telegram.PollerConfig{
		Token: func(context.Context) (string, error) { return token, nil },
		Pending: func(context.Context) (bool, error) { // asked only in the mode "on demand"
			checked <- struct{}{}
			return false, nil
		},
		Always: func(context.Context) (bool, error) { return always.Load(), nil },
		Inbox:  &dedupInbox{}, APIBase: srv.URL, Client: srv.Client(), Idle: time.Millisecond,
		Logger: slog.New(slog.NewTextHandler(logs, nil)),
	})
	run(t, p)
	api.nextPoll(t) // polls with nothing pending: the mode is "always"
	always.Store(false)
	p.Reconfigure()
	idleRound := func() {
		t.Helper()
		select {
		case <-checked:
		case <-t.Context().Done():
			t.Fatal("the poller did not go back to waiting for pending answers")
		}
	}
	polls := func() int {
		api.mu.Lock()
		defer api.mu.Unlock()
		return len(api.offsets)
	}
	idleRound() // the long poll was ended: the poller is on demand now
	before := polls()
	for range 5 {
		idleRound()
	}
	if after := polls(); after != before {
		t.Fatalf("getUpdates was called %d more times on demand with nothing pending", after-before)
	}
	if s := logs.String(); s != "" {
		t.Fatalf("switching the mode was logged as a failure: %s", s)
	}
}

func TestOnlyOneGetUpdatesAtATime(t *testing.T) {
	t.Parallel()
	api, srv := newLongPollAPI(t)
	p := telegram.NewPoller(telegram.PollerConfig{
		Token:   func(context.Context) (string, error) { return token, nil },
		Pending: func(context.Context) (bool, error) { return true, nil },
		Always:  func(context.Context) (bool, error) { return true, nil },
		Inbox:   &dedupInbox{}, APIBase: srv.URL, Client: srv.Client(),
	})
	const callers = 4
	var wg sync.WaitGroup
	for range callers { // callers that poll at the same moment
		wg.Go(func() {
			if err := p.PollOnce(t.Context()); err != nil {
				t.Error(err)
			}
		})
	}
	for range callers { // each poll is held open by the API until the test lets it go
		api.nextPoll(t)
		select {
		case api.release <- struct{}{}:
		case <-t.Context().Done():
			t.Fatal("the held getUpdates did not end")
		}
	}
	wg.Wait()
	api.mu.Lock()
	defer api.mu.Unlock()
	if api.overlap {
		t.Fatal("two getUpdates requests were open at the same time")
	}
}

func TestConflictIsKeptInTheStatusAndRespectsTheBackoff(t *testing.T) {
	t.Parallel()
	api, srv := newLongPollAPI(t)
	api.status = http.StatusConflict
	logs := &lockedBuffer{}
	const backoff = 300 * time.Millisecond
	p := telegram.NewPoller(telegram.PollerConfig{
		Token:   func(context.Context) (string, error) { return token, nil },
		Pending: func(context.Context) (bool, error) { return true, nil },
		Inbox:   &dedupInbox{}, APIBase: srv.URL, Client: srv.Client(), Backoff: backoff,
		Logger: slog.New(slog.NewTextHandler(logs, nil)),
	})
	run(t, p)
	api.nextPoll(t)
	first := time.Now()
	for p.Status().State == "" { // the 409 has been read: the poller is in its backoff
		select {
		case <-time.After(time.Millisecond):
		case <-t.Context().Done():
			t.Fatal("the poll did not finish")
		}
	}
	// Neither a new challenge nor saved settings may cut the backoff short.
	p.Wake()
	p.Reconfigure()
	api.nextPoll(t)
	if d := time.Since(first); d < backoff-50*time.Millisecond {
		t.Fatalf("the next getUpdates came %v after a 409, want the backoff of %v", d, backoff)
	}
	st := p.Status()
	if st.State != telegram.PollFailed || st.Reason != telegram.ReasonConflict || st.At.IsZero() {
		t.Fatalf("status = %+v, want failed with the reason conflict", st)
	}
	if s := logs.String(); !strings.Contains(s, "reason=conflict") || strings.Contains(s, token) {
		t.Fatalf("log = %s", s)
	}
}

func TestStatusFollowsTheLastPoll(t *testing.T) {
	t.Parallel()
	api, srv := newLongPollAPI(t)
	api.add(3, "cb1", "other:1")
	at := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	p := telegram.NewPoller(telegram.PollerConfig{
		Token:   func(context.Context) (string, error) { return token, nil },
		Pending: func(context.Context) (bool, error) { return true, nil },
		Inbox:   &dedupInbox{}, APIBase: srv.URL, Client: srv.Client(),
		Now: func() time.Time { return at },
	})
	if st := p.Status(); st != (telegram.PollStatus{}) {
		t.Fatalf("status before the first poll = %+v", st)
	}
	if err := p.PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	if st := p.Status(); st != (telegram.PollStatus{State: telegram.PollOK, At: at}) {
		t.Fatalf("status = %+v", st)
	}
	api.mu.Lock()
	api.status = http.StatusUnauthorized
	api.mu.Unlock()
	err := p.PollOnce(t.Context())
	if err == nil || strings.Contains(err.Error(), token) {
		t.Fatalf("err = %v", err)
	}
	if st := p.Status(); st.State != telegram.PollFailed || st.Reason != telegram.ReasonBotTokenRejected {
		t.Fatalf("status = %+v", st)
	}
}

func TestAlwaysWithoutABotWaitsQuietly(t *testing.T) {
	t.Parallel()
	logs := &lockedBuffer{}
	asked := make(chan struct{}, 1000)
	p := telegram.NewPoller(telegram.PollerConfig{
		Token: func(context.Context) (string, error) {
			asked <- struct{}{}
			return "", domain.ErrNotFound
		},
		Pending: func(context.Context) (bool, error) { return false, nil },
		Always:  func(context.Context) (bool, error) { return true, nil },
		Inbox:   &dedupInbox{}, Idle: time.Millisecond, Backoff: time.Hour,
		Logger: slog.New(slog.NewTextHandler(logs, nil)),
	})
	run(t, p)
	for range 3 { // re-checked every Idle, not after the (hour-long) failure backoff
		select {
		case <-asked:
		case <-t.Context().Done():
			t.Fatal("the bot token was not re-read")
		}
	}
	if s := logs.String(); s != "" {
		t.Fatalf("log = %s", s)
	}
	if st := p.Status(); st.State != telegram.PollFailed || st.Reason != telegram.ReasonNotConfigured {
		t.Fatalf("status = %+v", st)
	}
}
