package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
)

const (
	oldYouTrack = "https://acme.youtrack.cloud"
	newYouTrack = "https://new.youtrack.cloud"
	newToken    = "perm:bmV3.s3cr3tNew" //nolint:gosec // G101: a test value
)

// connected is an environment whose YouTrack connection was accepted.
func connected(t *testing.T) *env {
	t.Helper()
	e := newEnv(t)
	if _, err := e.svc.ConfigureYouTrack(t.Context(), owner, oldYouTrack, token); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.CheckYouTrack(t.Context(), owner); err != nil {
		t.Fatal(err)
	}
	e.probe.result = domain.CheckResult{OK: true, Detail: "robot"}
	e.deliverCheck(t)
	return e
}

// deliverCheck hands the last queued connection test to its handler.
func (e *env) deliverCheck(t *testing.T) {
	t.Helper()
	for _, m := range slices.Backward(e.out.msgs) {
		handle := map[string]messaging.DeliverFunc{app.TopicYouTrackCheck: e.svc.HandleYouTrackCheck,
			app.TopicYouTrackCandidateCheck: e.svc.HandleYouTrackCandidateCheck}[m.Topic]
		if handle == nil {
			continue
		}
		if err := handle(t.Context(), messaging.Delivery{Payload: m.Payload, Attempt: 1}); err != nil {
			t.Fatal(err)
		}
		return
	}
	t.Fatal("no connection test queued")
}

// replaceConnection saves new settings that YouTrack accepts at once.
func (e *env) replaceConnection(ctx context.Context, baseURL, tok string) error {
	if _, err := e.svc.ConfigureYouTrack(ctx, owner, baseURL, tok); err != nil {
		return err
	}
	e.probe.result = domain.CheckResult{OK: true, Detail: "robot"}
	return e.svc.HandleYouTrackCandidateCheck(ctx, messaging.Delivery{Payload: e.out.msgs[len(e.out.msgs)-1].Payload, Attempt: 1})
}

func (e *env) inUse(t *testing.T, baseURL, tok string) {
	t.Helper()
	s, err := e.svc.YouTrackSettings(t.Context())
	if err != nil || s.BaseURL != baseURL || s.Token.Reveal() != tok {
		t.Fatalf("in use: %s (token as expected: %v), %v; want %s", s.BaseURL, s.Token.Reveal() == tok, err, baseURL)
	}
}

// KIN-589: a wrong token (or address) does not replace a working one, and says why.
func TestRefusedYouTrackSettingsLeaveTheWorkingOnes(t *testing.T) {
	t.Parallel()
	e := connected(t)
	ctx := t.Context()
	e.store.bindings["p1"] = "KIN"
	probes := len(e.probe.calls)
	v, err := e.svc.ConfigureYouTrack(ctx, owner, newYouTrack, newToken)
	if err != nil {
		t.Fatal(err)
	}
	if len(e.probe.calls) != probes {
		t.Fatal("the use case called YouTrack directly")
	}
	if v.Connection.BaseURL != oldYouTrack || v.Connection.Check.Status != domain.CheckOK || v.Candidate == nil ||
		v.Candidate.BaseURL != newYouTrack || v.Candidate.Check.Status != domain.CheckPending {
		t.Fatalf("view %+v", v)
	}
	if want := []app.YouTrackLinkedProject{{ProjectRef: app.ProjectRef{ID: "p1", Name: v.Projects[0].Name}, ShortName: "KIN"}}; !slices.Equal(v.Projects, want) {
		t.Fatalf("touched projects %+v", v.Projects)
	}
	e.inUse(t, oldYouTrack, token)
	// The page asks for a test after each save: it waits for the one on its way.
	queued := len(e.out.msgs)
	if _, err := e.svc.CheckYouTrack(ctx, owner); err != nil || len(e.out.msgs) != queued {
		t.Fatalf("a second test was queued: %v", err)
	}

	e.probe.result = domain.CheckResult{Code: "unauthorized", Detail: "HTTP 401 Bearer " + newToken}
	e.deliverCheck(t)
	if last := e.probe.calls[len(e.probe.calls)-1]; last != newYouTrack+" "+newToken {
		t.Fatalf("probed %q", last)
	}
	e.inUse(t, oldYouTrack, token)
	got, err := e.svc.YouTrack(ctx, owner)
	if err != nil || got.Connection.Check.Status != domain.CheckOK || got.Candidate == nil || got.Candidate.Check.Code != "unauthorized" {
		t.Fatalf("after the refusal: %+v %v", got, err)
	}
	if _, err := e.svc.Vault.Credential(ctx, domain.SecretYouTrackCandidateToken); !errors.Is(err, domain.ErrSecretNotSet) {
		t.Fatalf("the refused token was kept: %v", err)
	}
	b, _ := json.Marshal(got)
	noLeak(t, "view", string(b))
	noLeak(t, "audit", e.audit.dump())
	noLeak(t, "logs", e.logs.String())

	// Testing the connection again puts the refusal away.
	if v, err := e.svc.CheckYouTrack(ctx, owner); err != nil || v.Candidate != nil {
		t.Fatalf("next test: %+v %v", v, err)
	}
}

func TestAcceptedYouTrackSettingsReplaceTheOldOnes(t *testing.T) {
	t.Parallel()
	e := connected(t)
	ctx := t.Context()
	e.store.bindings["p1"] = "KIN"
	e.store.ytProj = []domain.YouTrackProject{{ID: "0-1", ShortName: "KIN"}}
	if _, err := e.svc.ConfigureYouTrack(ctx, owner, newYouTrack, newToken); err != nil {
		t.Fatal(err)
	}
	if len(e.store.ytProj) != 1 {
		t.Fatal("the list of the server in use was dropped before the new one was accepted")
	}
	e.deliverCheck(t)
	e.inUse(t, newYouTrack, newToken)
	v, err := e.svc.YouTrack(ctx, owner)
	if err != nil || v.Candidate != nil || v.Connection.Check.Status != domain.CheckOK || v.Token.UpdatedBy != owner.UserID {
		t.Fatalf("view %+v %v", v, err)
	}
	if len(e.store.ytProj) != 0 || e.out.msgs[len(e.out.msgs)-1].Topic != app.TopicYouTrackProjects {
		t.Fatal("the projects of the new server are not read")
	}
	if e.store.bindings["p1"] != "KIN" {
		t.Fatal("the project's link was lost")
	}
	if _, err := e.svc.Vault.Credential(ctx, domain.SecretYouTrackCandidateToken); !errors.Is(err, domain.ErrSecretNotSet) {
		t.Fatalf("a second copy of the token was kept: %v", err)
	}
	if k := e.audit.kinds(); !slices.Contains(k, app.KindYouTrackChangeRequested) || k[len(k)-2] != app.KindYouTrackConfigured {
		t.Fatalf("audit %v", k)
	}
}

func TestSupersededAndLateYouTrackTestsChangeNothing(t *testing.T) {
	t.Parallel()
	e := connected(t)
	ctx := t.Context()
	configure := func(u string) messaging.Message {
		t.Helper()
		if _, err := e.svc.ConfigureYouTrack(ctx, owner, u, newToken); err != nil {
			t.Fatal(err)
		}
		return e.out.msgs[len(e.out.msgs)-1]
	}
	deliver := func(m messaging.Message) {
		t.Helper()
		if err := e.svc.HandleYouTrackCandidateCheck(ctx, messaging.Delivery{Payload: m.Payload, Attempt: 1}); err != nil {
			t.Fatal(err)
		}
	}
	first := configure("https://typo.youtrack.cloud")
	second := configure(newYouTrack)
	probes := len(e.probe.calls)
	deliver(first)
	if len(e.probe.calls) != probes {
		t.Fatal("a superseded test ran")
	}
	// Past the time limit the Owner is told that nothing changed: a late answer must not change it after all.
	e.now = e.now.Add(domain.CheckTimeout + time.Second)
	if v, _ := e.svc.YouTrack(ctx, owner); v.Candidate == nil || v.Candidate.Check.Code != "timeout" {
		t.Fatalf("expired: %+v", v.Candidate)
	}
	deliver(second)
	if len(e.probe.calls) != probes {
		t.Fatal("an expired test ran")
	}
	e.inUse(t, oldYouTrack, token)
	if _, err := e.svc.Vault.Credential(ctx, domain.SecretYouTrackCandidateToken); !errors.Is(err, domain.ErrSecretNotSet) {
		t.Fatalf("the expired token was kept: %v", err)
	}

	third := configure(newYouTrack)
	if err := e.svc.DisconnectYouTrack(ctx, owner); err != nil {
		t.Fatal(err)
	}
	deliver(third)
	if v, err := e.svc.YouTrack(ctx, owner); err != nil || v != nil {
		t.Fatalf("a test brought a disconnected YouTrack back: %+v %v", v, err)
	}
	if len(e.store.secrets) != 0 {
		t.Fatal("a token was kept after disconnecting")
	}
}

// A connection whose address or token is known to be wrong has nothing to protect; an outage does not make it one.
func TestOnlyABrokenYouTrackConnectionIsReplacedAtOnce(t *testing.T) {
	t.Parallel()
	for code, atOnce := range map[string]bool{"unauthorized": true, "not_found": true, "unreachable": false, "timeout": false, "unexpected_status": false} {
		t.Run(code, func(t *testing.T) {
			t.Parallel()
			e := connected(t)
			if _, err := e.svc.CheckYouTrack(t.Context(), owner); err != nil {
				t.Fatal(err)
			}
			e.probe.result = domain.CheckResult{Code: code}
			e.deliverCheck(t)
			v, err := e.svc.ConfigureYouTrack(t.Context(), owner, newYouTrack, newToken)
			if err != nil || (v.Candidate == nil) != atOnce || (v.Connection.BaseURL == newYouTrack) != atOnce {
				t.Fatalf("%+v %v", v, err)
			}
		})
	}
}

// The answer may come after the Owner was told that nothing changed: then nothing changes.
func TestYouTrackAnswerAfterTheTimeLimitIsRefused(t *testing.T) {
	t.Parallel()
	e := connected(t)
	if _, err := e.svc.ConfigureYouTrack(t.Context(), owner, newYouTrack, newToken); err != nil {
		t.Fatal(err)
	}
	e.svc.Probe = slowProbe{e}
	e.deliverCheck(t)
	e.inUse(t, oldYouTrack, token)
	v, err := e.svc.YouTrack(t.Context(), owner)
	if err != nil || v.Candidate == nil || v.Candidate.Check.Status != domain.CheckFailed || v.Candidate.Check.Code != "timeout" {
		t.Fatalf("view %+v %v", v, err)
	}
	e.noCandidateToken(t)
}

// slowProbe answers "yes" after the time limit.
type slowProbe struct{ e *env }

func (p slowProbe) Probe(context.Context, string, domain.Secret) domain.CheckResult {
	p.e.now = p.e.now.Add(domain.CheckTimeout + time.Second)
	return domain.CheckResult{OK: true}
}

func (e *env) noCandidateToken(t *testing.T) {
	t.Helper()
	if _, err := e.svc.Vault.Credential(t.Context(), domain.SecretYouTrackCandidateToken); !errors.Is(err, domain.ErrSecretNotSet) {
		t.Fatalf("the token was kept: %v", err)
	}
}

// The token goes when the time is over, whether or not the message is ever delivered.
func TestYouTrackCandidateExpiresWithoutItsMessage(t *testing.T) {
	t.Parallel()
	e := connected(t)
	ctx := t.Context()
	if _, err := e.svc.ConfigureYouTrack(ctx, owner, newYouTrack, newToken); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.ExpireYouTrackCandidate(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Vault.Credential(ctx, domain.SecretYouTrackCandidateToken); err != nil {
		t.Fatalf("a running test lost its token: %v", err)
	}
	e.now = e.now.Add(domain.CheckTimeout + time.Second)
	if err := e.svc.ExpireYouTrackCandidate(ctx); err != nil {
		t.Fatal(err)
	}
	e.noCandidateToken(t)
	e.inUse(t, oldYouTrack, token)
	if v, _ := e.svc.YouTrack(ctx, owner); v.Candidate == nil || v.Candidate.Check.Code != "timeout" {
		t.Fatalf("the Owner is not told: %+v", v.Candidate)
	}
}

// countingTx counts the transactions.
type countingTx struct{ n int }

func (c *countingTx) InTx(ctx context.Context, fn func(context.Context) error) error {
	c.n++
	return fn(ctx)
}

func TestYouTrackSettingsAreReadInOneTransaction(t *testing.T) {
	t.Parallel()
	e := connected(t)
	c := &countingTx{}
	e.svc.Tx = c
	e.inUse(t, oldYouTrack, token)
	if c.n != 1 {
		t.Fatalf("%d transactions", c.n)
	}
}
