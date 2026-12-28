package httpapi_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/mcpserver/adapters/httpapi"
	"github.com/tr1gl1de/kindevai/internal/operations/app"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
)

type fakePanel struct{ app.Panel }

func (fakePanel) Projects(context.Context, auth.Principal) ([]app.Project, error) {
	return []app.Project{{ID: "p1", Name: "Shop " + leaked}, {ID: "p2", Name: strings.Repeat("я", 9000)}}, nil
}

type nopAudit struct{}

func (nopAudit) RecordCall(context.Context, app.Call) error { return nil }

const (
	good   = "good-token"
	leaked = "ghp_abcdefghij1234567890ABCDEFGHIJ123456"
)

func newHandler(origins ...string) http.Handler {
	return httpapi.New(httpapi.Handler{
		Operations: &app.Service{Panel: fakePanel{}, Audit: nopAudit{}},
		Authenticate: func(_ context.Context, v string) (app.Subject, error) {
			if v != good {
				return app.Subject{}, httpapi.ErrUnauthorized
			}
			return app.Subject{AllProjects: true, Origin: app.Origin{Ref: "t"}}, nil
		},
		Origins: origins, Version: "test"}, func() time.Time { return time.Unix(1000, 0) })
}

type req struct {
	method, body, auth, host, remote string
	headers                          map[string]string
}

func do(t *testing.T, h http.Handler, c req) *httptest.ResponseRecorder {
	t.Helper()
	if c.method == "" {
		c.method = http.MethodPost
	}
	r := httptest.NewRequestWithContext(t.Context(), c.method, "/mcp", strings.NewReader(c.body))
	r.Header.Set("Content-Type", "application/json")
	if c.auth == "" {
		c.auth = "Bearer " + good
	}
	r.Header.Set("Authorization", c.auth)
	if c.host != "" {
		r.Host = c.host
	}
	if c.remote != "" {
		r.RemoteAddr = c.remote
	}
	for k, v := range c.headers {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func modern(method, params string) string {
	meta := `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}`
	if params != "" {
		meta = params + "," + meta
	}
	return `{"jsonrpc":"2.0","id":1,"method":"` + method + `","params":{` + meta + `}}`
}

func headers(method, name string) map[string]string {
	h := map[string]string{"MCP-Protocol-Version": "2026-07-28", "Mcp-Method": method}
	if name != "" {
		h["Mcp-Name"] = name
	}
	return h
}

func TestTransport(t *testing.T) {
	t.Parallel()
	list := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	call := modern("tools/call", `"name":"list_projects","arguments":{}`)
	for name, c := range map[string]struct {
		req    req
		status int
		want   string
	}{
		"legacy list":            {req{body: list}, 200, `"name":"list_projects"`},
		"session id is ignored":  {req{body: list, headers: map[string]string{"Mcp-Session-Id": "x"}}, 200, `"tools"`},
		"old version header":     {req{body: list, headers: map[string]string{"MCP-Protocol-Version": "2025-06-18"}}, 200, `"tools"`},
		"unknown version header": {req{body: list, headers: map[string]string{"MCP-Protocol-Version": "1999-01-01"}}, 400, `-32600`},
		"initialize unknown version": {req{body: `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"1.0"}}`},
			200, `"protocolVersion":"2025-11-25"`},
		"ping":                  {req{body: `{"jsonrpc":"2.0","id":"a","method":"ping"}`}, 200, `"id":"a","result":{}`},
		"unknown method legacy": {req{body: `{"jsonrpc":"2.0","id":1,"method":"resources/list"}`}, 200, `-32601`},
		"notification":          {req{body: `{"jsonrpc":"2.0","method":"notifications/initialized"}`}, 202, ""},
		"client response":       {req{body: `{"jsonrpc":"2.0","id":7,"result":{}}`}, 202, ""},
		"batch":                 {req{body: `[` + list + `]`}, 400, `-32600`},
		"not json":              {req{body: `{`}, 400, `-32700`},
		"not rpc":               {req{body: `{"id":1,"method":"ping"}`}, 400, `-32600`},
		"bad id":                {req{body: `{"jsonrpc":"2.0","id":{},"method":"ping"}`}, 400, `-32600`},
		"bad params":            {req{body: `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":[1]}`}, 400, `-32602`},
		"unknown tool":          {req{body: `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"merge"}}`}, 200, `-32602`},
		"unknown argument": {req{body: `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_projects","arguments":{"sql":"x"}}}`},
			200, `"isError":true`},
		"wrong type": {req{body: `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_projects","arguments":[1]}}`},
			200, `"isError":true`},
		"too large":          {req{body: `{"jsonrpc":"2.0","id":1,"method":"ping","x":"` + strings.Repeat("a", 70<<10) + `"}`}, 413, ""},
		"wrong content type": {req{body: list, headers: map[string]string{"Content-Type": "text/plain"}}, 415, ""},
		"get":                {req{method: http.MethodGet}, 405, ""},
		"delete":             {req{method: http.MethodDelete}, 405, ""},

		"discover":    {req{body: modern("server/discover", ""), headers: headers("server/discover", "")}, 200, `"supportedVersions":["2026-07-28"`},
		"modern list": {req{body: modern("tools/list", ""), headers: headers("tools/list", "")}, 200, `"resultType":"complete"`},
		"modern call": {req{body: call, headers: headers("tools/call", "list_projects")}, 200, `"isError":false`},
		"base64 name": {req{body: call, headers: headers("tools/call",
			"=?base64?"+base64.StdEncoding.EncodeToString([]byte("list_projects"))+"?=")}, 200, `"isError":false`},
		"name mismatch":   {req{body: call, headers: headers("tools/call", "get_task")}, 400, `-32020`},
		"method mismatch": {req{body: call, headers: headers("tools/list", "list_projects")}, 400, `-32020`},
		"no version header": {req{body: modern("tools/list", ""), headers: map[string]string{"Mcp-Method": "tools/list"}},
			400, `-32020`},
		"header without meta": {req{body: list, headers: headers("tools/list", "")}, 400, `-32602`},
		"future version": {req{body: strings.Replace(modern("tools/list", ""), "2026-07-28", "2030-01-01", 1),
			headers: map[string]string{"MCP-Protocol-Version": "2030-01-01", "Mcp-Method": "tools/list"}}, 400, `-32022`},
		"modern unknown method": {req{body: modern("initialize", ""), headers: headers("initialize", "")}, 404, `-32601`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := do(t, newHandler(), c.req)
			if w.Code != c.status || !strings.Contains(w.Body.String(), c.want) || (c.want == "" && w.Body.Len() != 0) {
				t.Fatalf("%d %s, want %d %q", w.Code, w.Body, c.status, c.want)
			}
			if w.Header().Get("Mcp-Session-Id") != "" {
				t.Fatal("a session was issued")
			}
		})
	}
}

func TestResultsAreMaskedAndBounded(t *testing.T) {
	t.Parallel()
	w := do(t, newHandler(), req{body: `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_projects"}}`})
	var out struct {
		Result struct {
			Content []struct{ Text string }
		}
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || len(out.Result.Content) != 1 {
		t.Fatalf("%s %v", w.Body, err)
	}
	if strings.Contains(w.Body.String(), leaked) || !strings.Contains(out.Result.Content[0].Text, "[truncated]") ||
		len(out.Result.Content[0].Text) > 20_000 {
		t.Fatalf("not masked or not bounded: %.300s", w.Body)
	}
}

func TestUnauthorizedSaysNothing(t *testing.T) {
	t.Parallel()
	h := newHandler()
	for _, a := range []string{"Bearer wrong", "Basic " + good, "Bearer", good} {
		w := do(t, h, req{auth: a, body: "{}"})
		if w.Code != 401 || w.Body.Len() != 0 || w.Header().Get("WWW-Authenticate") != "Bearer" {
			t.Fatalf("%q: %d %s", a, w.Code, w.Body)
		}
	}
}

func TestOrigin(t *testing.T) {
	t.Parallel()
	ping := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	for _, c := range []struct {
		origins      []string
		origin, host string
		want         int
	}{
		{[]string{"https://panel.example.com"}, "https://panel.example.com", "panel.example.com", 200},
		{[]string{"https://panel.example.com"}, "https://evil.example.com", "panel.example.com", 403},
		{[]string{"https://panel.example.com"}, "null", "panel.example.com", 403},
		{nil, "http://localhost:8080", "localhost:8080", 200},
		{nil, "http://127.0.0.1:8080", "127.0.0.1:8080", 200},
		{nil, "http://rebound.example.com", "rebound.example.com", 403}, // DNS rebinding: origin and host agree
		{nil, "http://localhost:8080", "other:8080", 403},
	} {
		w := do(t, newHandler(c.origins...), req{body: ping, host: c.host, headers: map[string]string{"Origin": c.origin}})
		if w.Code != c.want {
			t.Errorf("%v %s %s = %d, want %d", c.origins, c.origin, c.host, w.Code, c.want)
		}
	}
}

func TestLimits(t *testing.T) {
	t.Parallel()
	ping := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	h := newHandler()
	for i := range 30 {
		if w := do(t, h, req{body: ping}); w.Code != 200 {
			t.Fatalf("request %d = %d", i, w.Code)
		}
	}
	if w := do(t, h, req{body: ping}); w.Code != 429 || w.Header().Get("Retry-After") == "" {
		t.Fatalf("over the token's limit = %d", w.Code)
	}
	for range 20 {
		do(t, h, req{auth: "Bearer wrong", remote: "203.0.113.9:1"})
	}
	if w := do(t, h, req{auth: "Bearer wrong", remote: "203.0.113.9:2"}); w.Code != 429 {
		t.Fatalf("guessing is not limited: %d", w.Code)
	}
}

func FuzzRequest(f *testing.F) {
	f.Add(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_projects","arguments":{}}}`, "", "")
	f.Add(modern("tools/call", `"name":"get_task","arguments":{"taskId":1}`), "2026-07-28", "tools/call")
	f.Add(`{"jsonrpc":"2.0","id":null,"method":"initialize","params":null}`, "2025-11-25", "")
	f.Add(`[[[[`, "x", "=?base64?@?=")
	f.Fuzz(func(t *testing.T, body, version, method string) {
		w := do(t, newHandler(), req{body: body, headers: map[string]string{"MCP-Protocol-Version": version,
			"Mcp-Method": method, "Mcp-Name": method}})
		if w.Code >= 500 {
			t.Fatalf("%d for %q %q %q", w.Code, body, version, method)
		}
		if w.Body.Len() > 0 && !json.Valid(w.Body.Bytes()) {
			t.Fatalf("not JSON: %s", w.Body)
		}
	})
}

// KIN-708: a client that connects is told of the project chat and of the files, and that nothing confirms a change.
func TestInstructionsNameTheChatAndTheFiles(t *testing.T) {
	t.Parallel()
	for _, c := range []req{
		{body: `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25"}}`},
		{body: modern("server/discover", ""), headers: headers("server/discover", "")},
	} {
		w := do(t, newHandler(), c)
		for _, want := range []string{"ask_project", "get_project_chat", "list_artifacts", "read_artifact", "/mcp/artifacts/", "confirm"} {
			if !strings.Contains(w.Body.String(), want) {
				t.Errorf("no %q in %s", want, w.Body)
			}
		}
	}
}
