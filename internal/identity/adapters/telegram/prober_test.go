package telegram_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/identity/adapters/telegram"
	"github.com/tr1gl1de/kindevai/internal/identity/domain"
)

func TestProberGetMeReturnsTheBotUsername(t *testing.T) {
	t.Parallel()
	_, srv := newLongPollAPI(t)
	gens := &generations{client: srv.Client()}
	p := &telegram.Prober{
		Token:     func(context.Context) (string, error) { return token, nil },
		Transport: gens.transport, APIBase: srv.URL,
		Polls: func() telegram.PollStatus { return telegram.PollStatus{State: telegram.PollOK} },
	}
	name, err := p.GetMe(t.Context())
	if err != nil || name != "kin_bot" {
		t.Fatalf("GetMe = %q, %v", name, err)
	}
	if got := strings.Join(gens.methods(0), ","); got != "getMe" {
		t.Fatalf("calls through the transport = %s", got)
	}
	if telegram.ReasonOf(nil) != "" {
		t.Fatal("ReasonOf(nil) is not empty")
	}
}

type timeoutErr struct{}

func (timeoutErr) Error() string   { return "i/o timeout" }
func (timeoutErr) Timeout() bool   { return true }
func (timeoutErr) Temporary() bool { return true }

var _ net.Error = timeoutErr{}

func TestProberMapsFailuresToReasons(t *testing.T) {
	t.Parallel()
	// classify stands for the platform transport's CodeOf: it names the reason of the transport's own errors.
	classify := func(err error) string {
		if s := err.Error(); strings.HasPrefix(s, "code:") {
			return strings.TrimPrefix(s, "code:")
		}
		return "unknown"
	}
	cases := map[string]struct {
		status   int   // the Bot API's answer to getMe
		doErr    error // or the transport fails
		noToken  bool  // or no bot is configured
		tokenErr error // or the vault fails
		noClient error // or the transport has no client for the settings
		polls    func() telegram.PollStatus
		want     telegram.Reason
		username string
	}{
		"401":                            {status: http.StatusUnauthorized, want: telegram.ReasonBotTokenRejected},
		"404":                            {status: http.StatusNotFound, want: telegram.ReasonBotTokenRejected},
		"409":                            {status: http.StatusConflict, want: telegram.ReasonConflict},
		"407":                            {status: http.StatusProxyAuthRequired, want: telegram.ReasonProxyAuthFailed},
		"500":                            {status: http.StatusInternalServerError, want: telegram.ReasonAPI},
		"proxy unreachable":              {doErr: errors.New("code:proxy_unreachable"), want: telegram.ReasonProxyUnreachable},
		"proxy auth failed":              {doErr: errors.New("code:proxy_auth_failed"), want: telegram.ReasonProxyAuthFailed},
		"transport timeout":              {doErr: errors.New("code:timeout"), want: telegram.ReasonTimeout},
		"transport conflict":             {doErr: errors.New("code:conflict"), want: telegram.ReasonConflict},
		"transport network":              {doErr: errors.New("code:network"), want: telegram.ReasonNetwork},
		"unclassified timeout":           {doErr: fmt.Errorf("read: %w", timeoutErr{}), want: telegram.ReasonTimeout},
		"deadline":                       {doErr: context.DeadlineExceeded, want: telegram.ReasonTimeout},
		"unclassified":                   {doErr: errors.New("connection reset"), want: telegram.ReasonNetwork},
		"a code of no reason":            {doErr: errors.New("code:made_up"), want: telegram.ReasonNetwork},
		"no bot":                         {noToken: true, want: telegram.ReasonNotConfigured},
		"vault failure":                  {tokenErr: errors.New("vault is sealed"), want: telegram.ReasonUnknown},
		"no client":                      {noClient: errors.New("reading the settings failed"), want: telegram.ReasonUnknown},
		"no client, a code of no reason": {noClient: errors.New("code:made_up"), want: telegram.ReasonUnknown},
		"no client, proxy unreachable": {noClient: errors.New("code:proxy_unreachable"),
			want: telegram.ReasonProxyUnreachable},
		"no client, proxy auth failed": {noClient: errors.New("code:proxy_auth_failed"),
			want: telegram.ReasonProxyAuthFailed},
		"another reader of the updates": {
			polls: func() telegram.PollStatus {
				return telegram.PollStatus{State: telegram.PollFailed, Reason: telegram.ReasonConflict, At: time.Now()}
			},
			want: telegram.ReasonConflict, username: "kin_bot",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			api, srv := newLongPollAPI(t)
			api.status = tc.status
			gens := &generations{client: srv.Client(), err: tc.doErr}
			p := &telegram.Prober{
				Token: func(context.Context) (string, error) {
					if tc.noToken {
						return "", domain.ErrNotFound
					}
					return token, tc.tokenErr
				},
				Transport: gens.transport, Classify: classify, APIBase: srv.URL, Polls: tc.polls,
			}
			if tc.noClient != nil {
				p.Transport = func(context.Context, time.Duration) (telegram.Doer, error) {
					return nil, tc.noClient
				}
			}
			name, err := p.GetMe(t.Context())
			if err == nil || name != tc.username {
				t.Fatalf("GetMe = %q, %v", name, err)
			}
			if got := telegram.ReasonOf(err); got != tc.want {
				t.Fatalf("reason = %q (%v), want %q", got, err, tc.want)
			}
			if strings.Contains(err.Error(), token) {
				t.Fatalf("the error holds the bot token: %v", err)
			}
		})
	}
}

func TestProberWithoutATransportCallsDirectly(t *testing.T) {
	t.Parallel()
	_, srv := newLongPollAPI(t)
	p := &telegram.Prober{Token: func(context.Context) (string, error) { return token, nil }, Client: srv.Client(),
		APIBase: srv.URL}
	if name, err := p.GetMe(t.Context()); err != nil || name != "kin_bot" {
		t.Fatalf("GetMe = %q, %v", name, err)
	}
}

// A 409 of the poller counts only while it is fresh: on demand the poller stops polling when nothing is pending, so
// its last outcome may be about a reader that is long gone.
func TestProberTrustsOnlyAFreshConflictOfThePoller(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	cases := map[string]struct {
		maxAge   time.Duration // of the Prober; 0 is the default
		at       time.Time
		conflict bool
	}{
		"just now":                     {at: now.Add(-time.Second), conflict: true},
		"at the default limit":         {at: now.Add(-telegram.DefaultMaxPollAge), conflict: true},
		"older than the default":       {at: now.Add(-telegram.DefaultMaxPollAge - time.Second)},
		"an hour old":                  {at: now.Add(-time.Hour)},
		"no time at all":               {},
		"within the limit that is set": {maxAge: time.Hour, at: now.Add(-30 * time.Minute), conflict: true},
		"older than the limit set":     {maxAge: time.Minute, at: now.Add(-61 * time.Second)},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, srv := newLongPollAPI(t)
			p := &telegram.Prober{
				Token:  func(context.Context) (string, error) { return token, nil },
				Client: srv.Client(), APIBase: srv.URL, MaxPollAge: tc.maxAge,
				Now: func() time.Time { return now },
				Polls: func() telegram.PollStatus {
					return telegram.PollStatus{State: telegram.PollFailed, Reason: telegram.ReasonConflict, At: tc.at}
				},
			}
			name, err := p.GetMe(t.Context())
			if name != "kin_bot" {
				t.Fatalf("GetMe = %q, %v", name, err)
			}
			if got := errors.Is(err, telegram.ErrUpdatesConflict); got != tc.conflict || (!tc.conflict && err != nil) {
				t.Fatalf("GetMe error = %v, want a conflict: %v", err, tc.conflict)
			}
		})
	}
}
