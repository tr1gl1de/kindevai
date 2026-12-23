package httpapi_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/ghrunners/adapters/httpapi"
	"github.com/tr1gl1de/kindevai/internal/ghrunners/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/ghrunners/app"
	"github.com/tr1gl1de/kindevai/internal/ghrunners/domain"
	identity "github.com/tr1gl1de/kindevai/internal/identity/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/platform/db/dbtest"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/platform/stepuptest"
	"github.com/tr1gl1de/kindevai/internal/protocol"
)

var t0 = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

type nodes struct{}

func (nodes) Node(_ context.Context, id string) (app.NodeInfo, error) {
	if id != "nodea" {
		return app.NodeInfo{}, domain.ErrNotFound
	}
	return app.NodeInfo{ID: id, Approved: true, Online: true, Workloads: true, Modes: protocol.DockerModes, Threads: 4, MemoryBytes: 8 << 30}, nil
}

type commands struct{}

func (commands) Send(context.Context, string, string, string, any) error { return nil }

type outbox struct{}

func (outbox) Enqueue(context.Context, messaging.Message) error { return nil }

type audit struct{}

func (audit) Record(context.Context, auditapp.Entry) error { return nil }

type stepUp struct{ granted map[string]bool }

func (s *stepUp) guard(scope func(*http.Request) string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.granted[scope(r)] {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"step_up_required","scope":"` + scope(r) + `"}`))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// raw is the JSON body a decoded answer came from, for stepuptest.Covers.
func raw(t *testing.T, out map[string]any) []byte {
	t.Helper()
	b, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func setup(t *testing.T) (*httptest.Server, *stepUp) {
	t.Helper()
	srv, su, _ := setupService(t)
	return srv, su
}

func setupService(t *testing.T) (*httptest.Server, *stepUp, *app.Service) {
	t.Helper()
	d := dbtest.Open(t)
	insertNode(t, d)
	repo := sqlite.New(d)
	// 1 and 2 are private (the UI deploys only on those); 3 is public.
	for _, x := range []domain.Repository{{ID: 1, InstallationID: 2, FullName: "acme/app", Private: true, SyncedAt: t0},
		{ID: 3, InstallationID: 2, FullName: "acme/oss", SyncedAt: t0}} {
		if err := repo.SaveRepository(t.Context(), x); err != nil {
			t.Fatal(err)
		}
	}
	if err := repo.SaveRepository(t.Context(), domain.Repository{ID: 2, InstallationID: 2, FullName: "acme/private", Private: true, SyncedAt: t0}); err != nil {
		t.Fatal(err)
	}
	n := 0
	svc := &app.Service{Repo: repo, Nodes: nodes{}, Commands: commands{}, Outbox: outbox{}, Tx: db.Transactor{DB: d},
		Audit: audit{}, Now: func() time.Time { return t0 }, NewID: func() string { n++; return "A" + strings.Repeat("b", n) }}
	su := &stepUp{granted: map[string]bool{}}
	h := &httpapi.Handler{Service: svc, StepUp: su.guard}
	mux := http.NewServeMux()
	h.Register(mux)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := auth.Principal{UserID: "u1", Login: "owner", Owner: r.Header.Get("X-Member") == ""}
		mux.ServeHTTP(w, r.WithContext(auth.WithPrincipal(r.Context(), p)))
	}))
	t.Cleanup(srv.Close)
	return srv, su, svc
}

// suspendingGitHub is an App whose only installation is suspended, or refused for a reason.
type suspendingGitHub struct {
	app.GitHub
	refusal string
}

func (suspendingGitHub) App(context.Context) (int64, error) { return 1, nil }

func (g suspendingGitHub) Repositories(context.Context) ([]domain.Repository, domain.Suspensions, error) {
	return nil, domain.Suspensions{{InstallationID: 2, Account: "acme", Refusal: g.refusal}}, nil
}

// KIN-619: deploy and reregister answer 409 installation_suspended, and the runner says why.
func TestSuspendedInstallationRefuses(t *testing.T) {
	t.Parallel()
	srv, _, svc := setupService(t)
	deploy := `{"nodeIds":["nodea"],"count":1,"repositoryId":1,"cpuMillis":1000}`
	_, out := do(t, srv, "POST", "/api/ghrunners", deploy, false)
	first := out["runners"].([]any)[0].(map[string]any)
	id := first["id"].(string)
	if first["installationSuspended"] != false {
		t.Fatalf("%v", first)
	}
	svc.GitHub = suspendingGitHub{}
	if err := svc.HandleSync(t.Context(), messaging.Delivery{}); err != nil {
		t.Fatal(err)
	}
	for _, c := range [][3]string{{"POST", "/api/ghrunners", deploy}, {"POST", "/api/ghrunners/" + id + "/reregister", ""}} {
		if code, out := do(t, srv, c[0], c[1], c[2], false); code != http.StatusConflict || out["error"] != "installation_suspended" {
			t.Fatalf("%s: %d %v", c[1], code, out)
		}
	}
	if code, out := do(t, srv, "GET", "/api/ghrunners/"+id, "", false); code != http.StatusOK || out["installationSuspended"] != true {
		t.Fatalf("%d %v", code, out)
	}
}

// KIN-621: a refused installation answers 409 with its reason, and the runner says why.
func TestRefusedInstallationRefuses(t *testing.T) {
	t.Parallel()
	srv, _, svc := setupService(t)
	deploy := `{"nodeIds":["nodea"],"count":1,"repositoryId":1,"cpuMillis":1000}`
	_, out := do(t, srv, "POST", "/api/ghrunners", deploy, false)
	id := out["runners"].([]any)[0].(map[string]any)["id"].(string)
	svc.GitHub = suspendingGitHub{refusal: domain.RefusalIPAllowList}
	if err := svc.HandleSync(t.Context(), messaging.Delivery{}); err != nil {
		t.Fatal(err)
	}
	for _, c := range [][3]string{{"POST", "/api/ghrunners", deploy}, {"POST", "/api/ghrunners/" + id + "/reregister", ""}} {
		if code, out := do(t, srv, c[0], c[1], c[2], false); code != http.StatusConflict || out["error"] != "installation_ip_allow_list" {
			t.Fatalf("%s: %d %v", c[1], code, out)
		}
	}
	_, one := do(t, srv, "GET", "/api/ghrunners/"+id, "", false)
	_, all := do(t, srv, "GET", "/api/ghrunners", "", false)
	for _, v := range []map[string]any{one, all["runners"].([]any)[0].(map[string]any)} {
		if v["installationSuspended"] != false || v["installationRefusal"] != "ip_allow_list" {
			t.Fatalf("%v", v)
		}
	}
}

func insertNode(t *testing.T, d *sql.DB) {
	t.Helper()
	if _, err := d.ExecContext(t.Context(), `INSERT INTO runners(id, public_key, fingerprint, hostname, os, arch, status,
		enrollment_token_id, enrolled_at, approved_at) VALUES ('nodea', ?, 'fp', 'host', 'linux', 'amd64', 'approved', 't', ?, ?)`,
		[]byte(strings.Repeat("k", 32)), t0.Format(time.RFC3339), t0.Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
}

func do(t *testing.T, srv *httptest.Server, method, path, body string, member bool) (int, map[string]any) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, srv.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if member {
		req.Header.Set("X-Member", "1")
	}
	res, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out
}

func TestDeployAndOversubscription(t *testing.T) {
	t.Parallel()
	srv, _ := setup(t)
	// 4 CPUs: three 2-CPU runners need the confirmation.
	body := `{"nodeIds":["nodea"],"count":3,"repositoryId":1,"cpuMillis":2000,"memoryBytes":1073741824}`
	code, out := do(t, srv, "POST", "/api/ghrunners", body, false)
	if code != http.StatusConflict || out["error"] != "oversubscribed" {
		t.Fatalf("oversubscribed: %d %v", code, out)
	}
	code, out = do(t, srv, "POST", "/api/ghrunners", strings.Replace(body, "}", `,"confirmOversubscription":true}`, 1), false)
	if code != http.StatusCreated || len(out["runners"].([]any)) != 3 {
		t.Fatalf("confirmed: %d %v", code, out)
	}
	code, out = do(t, srv, "GET", "/api/ghrunners?node=nodea", "", false)
	if code != http.StatusOK || len(out["runners"].([]any)) != 3 {
		t.Fatalf("list: %d %v", code, out)
	}
	code, out = do(t, srv, "GET", "/api/runners/nodea/budget", "", false)
	if code != http.StatusOK || out["source"] != "hardware" || out["available"].(map[string]any)["cpuMillis"].(float64) != -2000 {
		t.Fatalf("budget: %d %v", code, out)
	}
	if code, _ := do(t, srv, "GET", "/api/ghrunners", "", true); code != http.StatusForbidden {
		t.Fatalf("member: %d", code)
	}
	code, out = do(t, srv, "POST", "/api/ghrunners", `{"nodeIds":["nodea"],"count":1,"repositoryId":1,"image":"x:latest"}`, false)
	if code != http.StatusUnprocessableEntity || out["field"] != "spec" {
		t.Fatalf("bad image: %d %v", code, out)
	}
	code, out = do(t, srv, "POST", "/api/ghrunners", `{"nodeIds":["nodea"],"count":1,"repositoryId":1,"dockerMode":"host-socket","trustedHostSocket":true}`, false)
	stepuptest.Covers(t, "POST /api/ghrunners", "ghrunners_host_socket:deploy", code, raw(t, out))
}

func TestOperationsLockAndStepUp(t *testing.T) {
	t.Parallel()
	srv, su := setup(t)
	_, out := do(t, srv, "POST", "/api/ghrunners", `{"nodeIds":["nodea"],"count":1,"repositoryId":1,"cpuMillis":1000}`, false)
	id := out["runners"].([]any)[0].(map[string]any)["id"].(string)
	code, out := do(t, srv, "POST", "/api/ghrunners/"+id+"/stop", "", false)
	if code != http.StatusAccepted || out["operation"].(map[string]any)["op"] != "stop" || out["manualOff"] != true {
		t.Fatalf("stop: %d %v", code, out)
	}
	if code, out := do(t, srv, "POST", "/api/ghrunners/"+id+"/restart", "", false); code != http.StatusConflict || out["error"] != "operation_in_progress" {
		t.Fatalf("conflicting op: %d %v", code, out)
	}
	if code, _ := do(t, srv, "POST", "/api/ghrunners/"+id+"/explode", "", false); code != http.StatusNotFound {
		t.Fatalf("unknown op: %d", code)
	}
	code, out = do(t, srv, "DELETE", "/api/ghrunners/"+id, "", false)
	if code != http.StatusForbidden || out["scope"] != httpapi.RemoveScope(id) {
		t.Fatalf("remove without step-up: %d %v", code, out)
	}
	code, out = do(t, srv, "POST", "/api/ghrunners/"+id+"/force-stop", "", false)
	stepuptest.Covers(t, "POST /api/ghrunners/{id}/{op}", "ghrunner_force_stop:"+id, code, raw(t, out))
	su.granted[httpapi.ForceStopScope(id)] = true
	if code, out := do(t, srv, "POST", "/api/ghrunners/"+id+"/force-stop", "", false); code != http.StatusConflict || out["error"] != "operation_in_progress" {
		t.Fatalf("force stop while locked: %d %v", code, out)
	}
	code, out = do(t, srv, "POST", "/api/ghrunners/bulk", `{"ids":["`+id+`","nope"],"op":"drain"}`, false)
	res := out["results"].([]any)
	if code != http.StatusOK || res[0].(map[string]any)["error"] != "operation_in_progress" || res[1].(map[string]any)["error"] != "not_found" {
		t.Fatalf("bulk: %d %v", code, out)
	}
	code, out = do(t, srv, "POST", "/api/ghrunners/bulk", `{"ids":["`+id+`"],"op":"remove"}`, false)
	if code != http.StatusForbidden || out["scope"] != httpapi.BulkScope("remove") {
		t.Fatalf("bulk remove without step-up: %d %v", code, out)
	}
	if code, out := do(t, srv, "PATCH", "/api/ghrunners/"+id, `{"priority":10}`, false); code != http.StatusConflict {
		t.Fatalf("patch while locked: %d %v", code, out)
	}
	if code, out := do(t, srv, "POST", "/api/ghrunners/"+id+"/logs?tailLines=50", "", false); code != http.StatusAccepted || out["pending"] != true {
		t.Fatalf("logs: %d %v", code, out)
	}
}

func TestPolicyAndRepositories(t *testing.T) {
	t.Parallel()
	srv, _ := setup(t)
	code, out := do(t, srv, "GET", "/api/runners/nodea/resource-policy", "", false)
	if code != http.StatusOK || out["default"] != true {
		t.Fatalf("policy: %d %v", code, out)
	}
	p, _ := json.Marshal(map[string]any{"policy": app.DefaultPolicy(), "budget": map[string]int64{"cpuMillis": 3000}})
	code, out = do(t, srv, "PUT", "/api/runners/nodea/resource-policy", string(p), false)
	if code != http.StatusOK || out["default"] != false || out["budget"].(map[string]any)["cpuMillis"].(float64) != 3000 {
		t.Fatalf("set policy: %d %v", code, out)
	}
	if code, _ := do(t, srv, "GET", "/api/runners/other/resource-policy", "", false); code != http.StatusNotFound {
		t.Fatalf("unknown node: %d", code)
	}
	code, out = do(t, srv, "GET", "/api/github/repositories?query=APP", "", false)
	if code != http.StatusOK || len(out["repositories"].([]any)) != 1 {
		t.Fatalf("repositories: %d %v", code, out)
	}
	if code, _ := do(t, srv, "POST", "/api/github/repositories/refresh", "", false); code != http.StatusAccepted {
		t.Fatalf("refresh: %d", code)
	}
	if code, out := do(t, srv, "GET", "/api/runners/nodea/governor-decisions", "", false); code != http.StatusOK || out["decisions"] == nil {
		t.Fatalf("decisions: %d %v", code, out)
	}
}

// AC (KIN-217): host-socket needs the step-up and the trusted flag, is refused for a public repository and, on a
// node hosting other applications (here: the agent reported no container count), without confirmCriticalApps.
func TestHostSocketModesAPI(t *testing.T) {
	t.Parallel()
	srv, su := setup(t)
	su.granted[httpapi.HostSocketScope] = true
	deploy := func(repo int, extra string) (int, map[string]any) {
		return do(t, srv, "POST", "/api/ghrunners", `{"nodeIds":["nodea"],"count":1,"repositoryId":`+strconv.Itoa(repo)+
			`,"dockerMode":"host-socket","cpuMillis":500`+extra+`}`, false)
	}
	if code, out := deploy(2, ``); code != http.StatusUnprocessableEntity || out["field"] != "trustedHostSocket" {
		t.Fatalf("without the trusted flag: %d %v", code, out)
	}
	if code, out := deploy(3, `,"trustedHostSocket":true,"confirmCriticalApps":true`); code != http.StatusConflict || out["error"] != "public_repository" {
		t.Fatalf("public repository: %d %v", code, out)
	}
	if code, out := deploy(2, `,"trustedHostSocket":true`); code != http.StatusConflict || out["error"] != "critical_apps" {
		t.Fatalf("protected node: %d %v", code, out)
	}
	code, out := deploy(2, `,"trustedHostSocket":true,"confirmCriticalApps":true`)
	if code != http.StatusCreated {
		t.Fatalf("confirmed: %d %v", code, out)
	}
	r := out["runners"].([]any)[0].(map[string]any)
	if r["trustedHostSocket"] != true || r["resourceGuarantee"] != false {
		t.Fatalf("runner view %v", r)
	}

	code, out = do(t, srv, "GET", "/api/runners/nodea/docker-modes", "", false)
	if code != http.StatusOK || out["protected"] != true || out["foreignContainers"] != nil || out["criticalApps"] != false {
		t.Fatalf("docker modes: %d %v", code, out)
	}
	modes := out["modes"].([]any)
	hs := modes[2].(map[string]any)
	if len(modes) != 3 || hs["mode"] != "host-socket" || hs["resourceGuarantee"] != false || hs["trusted"] != true ||
		hs["needsConfirmation"] != true || hs["risk"] != "host_socket_root" || modes[0].(map[string]any)["recommended"] != true {
		t.Fatalf("modes %v", modes)
	}
	if code, out = do(t, srv, "PUT", "/api/runners/nodea/critical-apps", `{"criticalApps":true}`, false); code != http.StatusOK || out["criticalApps"] != true {
		t.Fatalf("flag: %d %v", code, out)
	}
	if code, _ = do(t, srv, "PUT", "/api/runners/nodea/critical-apps", `{"criticalApps":true}`, true); code != http.StatusForbidden {
		t.Fatalf("member flag: %d", code)
	}
	if code, _ = do(t, srv, "GET", "/api/runners/nope/docker-modes", "", false); code != http.StatusNotFound {
		t.Fatalf("unknown node: %d", code)
	}
}

// KIN-216: the node's schedule + on_boot policy and a runner's schedule override.
func TestScheduleAPI(t *testing.T) {
	t.Parallel()
	srv, _ := setup(t)
	code, out := do(t, srv, "GET", "/api/runners/nodea/schedule", "", false)
	if code != http.StatusOK || out["schedule"] != nil || out["onBoot"] != "respect_policy" {
		t.Fatalf("default: %d %v", code, out)
	}
	body := `{"schedule":{"timezone":"Europe/Berlin","windows":[{"days":["fri"],"start":"22:00","stop":"06:00"}]},"onBoot":"stay_off"}`
	code, out = do(t, srv, "PUT", "/api/runners/nodea/schedule", body, false)
	if code != http.StatusOK || out["onBoot"] != "stay_off" || out["schedule"].(map[string]any)["timezone"] != "Europe/Berlin" {
		t.Fatalf("set: %d %v", code, out)
	}
	code, out = do(t, srv, "PUT", "/api/runners/nodea/schedule", `{"schedule":{"timezone":"Nowhere/Land","windows":[]}}`, false)
	if code != http.StatusUnprocessableEntity || out["field"] != "schedule" {
		t.Fatalf("invalid: %d %v", code, out)
	}
	code, out = do(t, srv, "POST", "/api/ghrunners", `{"nodeIds":["nodea"],"count":1,"repositoryId":1,"cpuMillis":500}`, false)
	if code != http.StatusCreated {
		t.Fatalf("deploy: %d %v", code, out)
	}
	id := out["runners"].([]any)[0].(map[string]any)["id"].(string)
	code, out = do(t, srv, "PUT", "/api/ghrunners/"+id+"/schedule", `{"schedule":{"timezone":"UTC","windows":[]}}`, false)
	if code != http.StatusOK || out["schedule"].(map[string]any)["timezone"] != "UTC" {
		t.Fatalf("runner schedule: %d %v", code, out)
	}
	code, out = do(t, srv, "PUT", "/api/ghrunners/"+id+"/schedule", `{"schedule":null}`, false)
	if code != http.StatusOK || out["schedule"] != nil {
		t.Fatalf("cleared: %d %v", code, out)
	}
}

// Regression (KIN-221): every step-up scope this API asks for is one identity accepts ("<action>:<target>"); the
// host-socket scope had no target, so its step-up could never be granted.
func TestStepUpScopesAreValidForIdentity(t *testing.T) {
	t.Parallel()
	for _, s := range []string{httpapi.HostSocketScope, httpapi.RemoveScope("demoghbuild2aaac"), httpapi.ForceStopScope("7jms6nd4tg3g7pud"),
		httpapi.BulkScope(domain.OpForceStop), httpapi.BulkScope(domain.OpRemove), httpapi.PublicDindScope,
		httpapi.PublicDindStartScope("7jms6nd4tg3g7pud")} {
		if _, err := identity.NewStepUpScope(s); err != nil {
			t.Errorf("step-up scope %q: %v", s, err)
		}
	}
}

// AC (KIN-223): dind for a public repository — deploy and start — is 409 public_repository_dind without
// confirmPublicDind, and the confirmation needs a step-up; a bulk start reports it per runner. Private repositories
// (dind and host-socket, loaded from SQLite) start without any of it.
func TestPublicDindAPI(t *testing.T) {
	t.Parallel()
	srv, su := setup(t)
	const pub = `{"nodeIds":["nodea"],"count":1,"repositoryId":3,"cpuMillis":500`
	if code, out := do(t, srv, "POST", "/api/ghrunners", pub+`}`, false); code != http.StatusConflict || out["error"] != "public_repository_dind" {
		t.Fatalf("unconfirmed deploy: %d %v", code, out)
	}
	code, out := do(t, srv, "POST", "/api/ghrunners", pub+`,"confirmPublicDind":true}`, false)
	stepuptest.Covers(t, "POST /api/ghrunners", "ghrunners_public_dind:deploy", code, raw(t, out))
	su.granted[httpapi.PublicDindScope] = true
	code, out = do(t, srv, "POST", "/api/ghrunners", pub+`,"confirmPublicDind":true}`, false)
	if code != http.StatusCreated {
		t.Fatalf("confirmed deploy: %d %v", code, out)
	}
	id := out["runners"].([]any)[0].(map[string]any)["id"].(string)
	if code, out := do(t, srv, "POST", "/api/ghrunners/"+id+"/start", "", false); code != http.StatusConflict || out["error"] != "public_repository_dind" {
		t.Fatalf("unconfirmed start: %d %v", code, out)
	}
	code, out = do(t, srv, "POST", "/api/ghrunners/bulk", `{"ids":["`+id+`"],"op":"start"}`, false)
	if code != http.StatusOK || out["results"].([]any)[0].(map[string]any)["error"] != "public_repository_dind" {
		t.Fatalf("bulk start: %d %v", code, out)
	}
	code, out = do(t, srv, "POST", "/api/ghrunners/"+id+"/start", `{"confirmPublicDind":true}`, false)
	stepuptest.Covers(t, "POST /api/ghrunners/{id}/{op}", "ghrunner_public_dind:"+id, code, raw(t, out))
	if code, _ := do(t, srv, "POST", "/api/ghrunners/"+id+"/start", `{"confirmPublicDind":true}`, true); code != http.StatusForbidden {
		t.Fatalf("member confirmed start: %d", code)
	}
	su.granted[httpapi.PublicDindStartScope(id)] = true
	if code, out := do(t, srv, "POST", "/api/ghrunners/"+id+"/start", `{"confirmPublicDind":true}`, false); code != http.StatusAccepted {
		t.Fatalf("confirmed start: %d %v", code, out)
	}
	if code, out := do(t, srv, "POST", "/api/ghrunners/"+id+"/start", `{"confirmPublicDind":"yes"}`, false); code != http.StatusBadRequest {
		t.Fatalf("bad body: %d %v", code, out)
	}
	// Regression: a private repository's runners start (the privacy used to be lost when loading from SQLite).
	_, out = do(t, srv, "POST", "/api/ghrunners", `{"nodeIds":["nodea"],"count":1,"repositoryId":1,"cpuMillis":500}`, false)
	priv := out["runners"].([]any)[0].(map[string]any)["id"].(string)
	if code, out := do(t, srv, "POST", "/api/ghrunners/"+priv+"/start", "", false); code != http.StatusAccepted {
		t.Fatalf("private dind start: %d %v", code, out)
	}
	su.granted[httpapi.HostSocketScope] = true
	code, out = do(t, srv, "POST", "/api/ghrunners", `{"nodeIds":["nodea"],"count":1,"repositoryId":2,"dockerMode":"host-socket",`+
		`"trustedHostSocket":true,"confirmCriticalApps":true,"confirmOversubscription":true,"cpuMillis":500}`, false)
	if code != http.StatusCreated {
		t.Fatalf("host-socket deploy: %d %v", code, out)
	}
	hs := out["runners"].([]any)[0].(map[string]any)["id"].(string)
	if code, out := do(t, srv, "POST", "/api/ghrunners/"+hs+"/start", "", false); code != http.StatusAccepted {
		t.Fatalf("private host-socket start: %d %v", code, out)
	}
}

// Review finding (KIN-223): a start with an empty chunked body (no Content-Length) is a plain start, not a 400.
func TestStartWithAnEmptyChunkedBody(t *testing.T) {
	t.Parallel()
	srv, _ := setup(t)
	_, out := do(t, srv, "POST", "/api/ghrunners", `{"nodeIds":["nodea"],"count":1,"repositoryId":1,"cpuMillis":500}`, false)
	id := out["runners"].([]any)[0].(map[string]any)["id"].(string)
	req, err := http.NewRequestWithContext(t.Context(), "POST", srv.URL+"/api/ghrunners/"+id+"/start", io.NopCloser(strings.NewReader("")))
	if err != nil {
		t.Fatal(err)
	}
	req.ContentLength = -1
	res, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusAccepted {
		t.Fatalf("chunked empty start: %d", res.StatusCode)
	}
}
