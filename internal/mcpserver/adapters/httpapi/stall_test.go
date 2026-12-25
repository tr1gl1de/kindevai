package httpapi_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/mcpserver/adapters/httpapi"
	"github.com/tr1gl1de/kindevai/internal/operations/app"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
)

// A body that never ends holds its own token's place, not the places everyone shares.
func TestStalledBodiesDoNotBlockOthers(t *testing.T) {
	t.Parallel()
	entered := make(chan struct{}, 32)
	srv := httptest.NewServer(httpapi.New(httpapi.Handler{
		Operations: &app.Service{Panel: fakePanel{}, Audit: nopAudit{}},
		Authenticate: func(_ context.Context, v string) (app.Subject, error) {
			entered <- struct{}{}
			return app.Subject{Principal: auth.Principal{UserID: v}, Origin: app.Origin{Ref: v}}, nil
		}}, time.Now))
	defer srv.Close()

	send := func(token string, body io.Reader) (*http.Response, error) {
		r, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL+"/mcp", body)
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/json")
		return srv.Client().Do(r)
	}
	var open []*io.PipeWriter
	defer func() {
		for _, w := range open {
			_ = w.Close()
		}
	}()
	stall := func(token string) {
		pr, pw := io.Pipe()
		open = append(open, pw)
		go func() {
			if res, err := send(token, pr); err == nil {
				_ = res.Body.Close()
			}
		}()
		_, _ = pw.Write([]byte("{"))
		<-entered
	}
	for range 2 {
		stall("slow")
	}
	for _, token := range []string{"a", "b", "c", "d", "e", "f"} { // eight stalled bodies and more
		stall(token)
	}
	ping := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	for token, want := range map[string]int{"other": http.StatusOK, "slow": http.StatusTooManyRequests} {
		deadline := time.Now().Add(5 * time.Second)
		for {
			res, err := send(token, strings.NewReader(ping))
			if err != nil {
				t.Fatal(err)
			}
			_ = res.Body.Close()
			if res.StatusCode == want {
				break
			}
			// The stalled requests may not have taken their places yet.
			if token != "slow" || time.Now().After(deadline) {
				t.Fatalf("%s = %d, want %d", token, res.StatusCode, want)
			}
		}
	}
}
