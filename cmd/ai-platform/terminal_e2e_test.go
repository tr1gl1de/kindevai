package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coder/websocket"

	"github.com/tr1gl1de/kindevai/internal/protocol"
)

// KIN-139 end to end through the real Control Plane: the runner gets the terminal key, an Owner needs a fresh
// step-up for terminal:<runner>, the session is relayed both ways over the runner's WSS with a grant bound to that
// connection, and both ends are audited.
func TestRunnerTerminalEndToEnd(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), e2eWait) // no read may hang the suite
	defer cancel()
	dataDir := newDataDir(t)
	base, stop := startServe(t, dataDir)
	defer stop()
	tok, _ := os.ReadFile(filepath.Join(dataDir, "secrets", "setup-token"))
	setup := `{"token":"` + strings.TrimSpace(string(tok)) + `","login":"owner","password":"correct horse battery","platformName":"Acme"}`
	if code, body := call(t, "POST", base+"/api/setup", setup); code != 201 {
		t.Fatalf("setup = %d %s", code, body)
	}
	client := newClient(t)
	owner := func(method, path, body string) (int, string) {
		req, _ := http.NewRequestWithContext(t.Context(), method, base+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	if code, _ := owner("POST", "/api/auth/login", `{"login":"owner","password":"correct horse battery"}`); code != 200 {
		t.Fatalf("login = %d", code)
	}
	_, body := owner("POST", "/api/projects", `{"name":"Web","slug":"web"}`)
	var project struct{ ID string }
	_ = json.Unmarshal([]byte(body), &project)
	ownerStepUp(t, client, base, "enrollment_token:create") // KIN-441
	_, body = owner("POST", "/api/runners/enrollment-tokens", "")
	var created struct{ Token string }
	_ = json.Unmarshal([]byte(body), &created)
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	code, body := call(t, "POST", base+"/api/runners/enroll", `{"token":"`+created.Token+`","publicKey":"`+
		base64.StdEncoding.EncodeToString(pub)+`","hostname":"box","os":"linux","arch":"amd64","version":"0.1.0"}`)
	var reg struct{ RunnerID string }
	if err := json.Unmarshal([]byte(body), &reg); code != 201 || err != nil {
		t.Fatalf("enroll = %d %s", code, body)
	}
	ownerStepUp(t, client, base, "runner_approve:"+reg.RunnerID) // KIN-441
	if code, body := owner("POST", "/api/runners/"+reg.RunnerID+"/approve", `{"projectIds":["`+project.ID+`"]}`); code != 200 {
		t.Fatalf("approve = %d %s", code, body)
	}

	// The runner connects and learns the terminal key.
	rws, _, err := websocket.Dial(t.Context(), "ws"+strings.TrimPrefix(base, "http")+protocol.ConnectPath,
		&websocket.DialOptions{HTTPClient: newClient(t), Subprotocols: []string{protocol.Subprotocol}})
	if err != nil {
		t.Fatal(err)
	}
	defer rws.CloseNow()
	read := func(typ string, v any) {
		t.Helper()
		for {
			_, b, err := rws.Read(ctx)
			if err != nil {
				t.Fatalf("runner waiting for %s: %v", typ, err)
			}
			var e protocol.Envelope
			if json.Unmarshal(b, &e) == nil && e.Type == typ {
				if err := json.Unmarshal(e.Payload, v); err != nil {
					t.Fatal(err)
				}
				return
			}
		}
	}
	write := func(typ string, v any) {
		t.Helper()
		p, _ := json.Marshal(v)
		f, _ := json.Marshal(protocol.Envelope{Type: typ, Payload: p})
		if err := rws.Write(t.Context(), websocket.MessageText, f); err != nil {
			t.Fatal(err)
		}
	}
	var ch protocol.Challenge
	read(protocol.TypeChallenge, &ch)
	transcript, _ := protocol.AuthTranscript(protocol.AuthFields{RunnerID: reg.RunnerID, Audience: ch.Audience,
		Nonce: ch.Nonce, ExpiresAt: ch.ExpiresAt, ConnectionID: ch.ConnectionID})
	write(protocol.TypeAuthenticate, protocol.Authenticate{Version: 1, RunnerID: reg.RunnerID,
		Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(priv, transcript))})
	var authz protocol.Authorized
	read(protocol.TypeAuthorized, &authz)
	termKey, err := protocol.ParseTerminalKey(authz.TerminalKey)
	if err != nil {
		t.Fatalf("authorized without a terminal key: %+v", authz)
	}

	status := func() string {
		_, b := owner("GET", "/api/runners/"+reg.RunnerID+"/terminal/status", "")
		return b
	}
	// The gateway sends authorized before it starts the session's features, so the terminal broker attaches the
	// link a moment later and status says runner_offline until then (KIN-178). Wait for that by time; once
	// online, a runner without capabilities must be terminal_disabled, never available.
	var before string
	waitFor(t, "the runner link to attach", func() (bool, string) {
		before = status()
		return !strings.Contains(before, `"runner_offline"`), before
	})
	if !strings.Contains(before, `"terminal_disabled"`) {
		t.Fatalf("status before capabilities: %s", before)
	}
	write(protocol.TypeCapabilities, protocol.Capabilities{OS: "linux", Arch: "amd64", Terminal: true})
	// The capabilities frame is handled asynchronously: wait for it by time, not by a count of status requests
	// (KIN-175: 500 back-to-back requests could finish before a loaded -race run handled the frame).
	waitFor(t, "the terminal to become available", func() (bool, string) {
		s := status()
		return strings.Contains(s, `"available":true`), s
	})

	wsURL := "ws" + strings.TrimPrefix(base, "http") + "/api/runners/" + reg.RunnerID + "/terminal?cols=90&rows=20"
	dialTerm := func() (*websocket.Conn, *http.Response, error) {
		return websocket.Dial(t.Context(), wsURL, &websocket.DialOptions{HTTPClient: client,
			HTTPHeader: http.Header{"Origin": []string{base}}})
	}
	// Without a step-up: refused before anything reaches the runner.
	if _, resp, err := dialTerm(); err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("terminal without step-up: %v %v", resp, err)
	}
	if code, body := owner("POST", "/api/auth/step-up", `{"method":"password","scope":"terminal:`+reg.RunnerID+
		`","password":"correct horse battery"}`); code != 200 {
		t.Fatalf("step-up = %d %s", code, body)
	}
	bws, _, err := dialTerm()
	if err != nil {
		t.Fatalf("terminal with step-up: %v", err)
	}
	defer bws.CloseNow()
	if _, b, err := bws.Read(ctx); err != nil || !strings.Contains(string(b), `"opened"`) {
		t.Fatalf("opened frame %s %v", b, err)
	}
	var open protocol.TerminalOpen
	read(protocol.TypeTerminalOpen, &open)
	if err := protocol.VerifyTerminalGrant(termKey, reg.RunnerID, authz.SessionID, open.Session, open.Grant); err != nil {
		t.Fatalf("grant: %v", err)
	}
	if open.Cols != 90 || open.Rows != 20 || open.Grant.User != "owner" {
		t.Fatalf("open %+v", open)
	}
	// The grant was single use: a second socket needs a new step-up.
	if _, resp, err := dialTerm(); err == nil || resp.StatusCode == http.StatusSwitchingProtocols {
		t.Fatal("step-up grant reused")
	}
	if err := bws.Write(t.Context(), websocket.MessageBinary, []byte("id\n")); err != nil {
		t.Fatal(err)
	}
	var in protocol.TerminalInput
	read(protocol.TypeTerminalInput, &in)
	if string(in.Data) != "id\n" {
		t.Fatalf("input %q", in.Data)
	}
	write(protocol.TypeTerminalOutput, protocol.TerminalOutput{Session: open.Session, Offset: 0, Data: []byte("uid=1000\n")})
	if typ, b, err := bws.Read(ctx); err != nil || typ != websocket.MessageBinary || string(b) != "uid=1000\n" {
		t.Fatalf("output %q %v", b, err)
	}
	var ack protocol.TerminalAck
	read(protocol.TypeTerminalAck, &ack)
	if ack.Offset != 9 {
		t.Fatalf("ack %+v", ack)
	}
	write(protocol.TypeTerminalExit, protocol.TerminalExit{Session: open.Session, Reason: protocol.TerminalExited, Code: 0})
	if _, b, err := bws.Read(ctx); err != nil || !strings.Contains(string(b), `"reason":"exited"`) {
		t.Fatalf("exit frame %s %v", b, err)
	}
	if _, b := owner("GET", "/api/audit?kind=runner.terminal_opened", ""); !strings.Contains(b, "runner.terminal_opened") {
		t.Fatalf("audit opened: %s", b)
	}
	waitFor(t, "the terminal_closed audit event", func() (bool, string) { // written as the session ends
		_, b := owner("GET", "/api/audit?kind=runner.terminal_closed", "")
		return strings.Contains(b, "runner.terminal_closed") && strings.Contains(b, `"bytesOut":"9"`), b
	})
	// The runner link survived all of it.
	write(protocol.TypeHeartbeat, protocol.Heartbeat{})
}
