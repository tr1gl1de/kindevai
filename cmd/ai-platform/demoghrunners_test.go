package main

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"
)

// AC (KIN-219): the demo shows GitHub runners in every state the UI explains — busy and idle ones, a runner the
// governor suspended for memory pressure (with its decisions), one the Owner stopped, one on an offline server and
// a failed one — so the list, the runner page and the Overview tile have something real to show.
func TestDemoSeedHasGitHubRunners(t *testing.T) {
	t.Parallel()
	dir := demoTemplate.copy(t)
	d, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "db", "platform.db")+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	got := queryText(t, d, `SELECT r.hostname, g.repo_full_name, g.actual, coalesce(g.reason, ''), g.manual_off FROM ghrunners g
		JOIN runners r ON r.id = g.node_id ORDER BY g.name`)
	want := "" +
		"build-01 acme-payments/payments-api busy  0\n" +
		"build-01 acme-payments/payments-api idle  0\n" +
		"build-01 acme-payments/checkout-web idle  0\n" +
		"build-01 nimbus-data/ingest-pipeline suspended memory_pressure 0\n" +
		"build-01 atlas-mobile/atlas-app disabled manual 1\n" +
		"win-ws-07 atlas-mobile/atlas-app offline connectivity 0\n" +
		"win-ws-07 acme-payments/checkout-web failed image_pull_failed 0\n"
	if got != want {
		t.Fatalf("GitHub runners:\n%s\nwant:\n%s", got, want)
	}
	if n := queryText(t, d, "SELECT count(*) FROM ghrunner_decisions"); n != "3\n" {
		t.Fatalf("governor decisions: %q, want 3", n)
	}
}

// AC (KIN-221, deploy wizard in the demo): the demo's Linux servers that host GitHub runners report CI workload
// support, so the wizard offers Docker modes there and a deploy on build-01 goes through, as it would on a real
// server started with --ci-workloads (before, every mode read "unavailable" and the wizard dead-ended).
func TestDemoServersOfferCIWorkloads(t *testing.T) {
	t.Parallel()
	dir := seededDemo(t)
	base, stop := startServe(t, dir)
	defer stop()
	s := signInDemo(t, base)
	_, body := s.do("GET", "/api/runners", "")
	var nodes []struct {
		ID       string `json:"id"`
		Hostname string `json:"hostname"`
	}
	if err := json.Unmarshal([]byte(body), &nodes); err != nil {
		t.Fatalf("runners %s: %v", body, err)
	}
	ids := map[string]string{}
	for _, n := range nodes {
		ids[n.Hostname] = n.ID
	}
	var modes struct {
		Modes []struct {
			Mode      string `json:"mode"`
			Available bool   `json:"available"`
		} `json:"modes"`
	}
	_, body = s.do("GET", "/api/runners/"+ids["build-01"]+"/docker-modes", "")
	if err := json.Unmarshal([]byte(body), &modes); err != nil {
		t.Fatalf("docker modes %s: %v", body, err)
	}
	for _, m := range modes.Modes {
		if !m.Available {
			t.Errorf("build-01: Docker mode %s unavailable in the demo: %s", m.Mode, body)
		}
	}
	code, body := s.do("POST", "/api/ghrunners", `{"nodeIds":["`+ids["build-01"]+`"],"count":1,"repositoryId":81204118,`+
		`"labels":["self-hosted","linux"],"dockerMode":"dind","cpuMillis":1000,"memoryBytes":1000000000}`)
	if code != 201 {
		t.Errorf("deploy on build-01: %d %s, want 201", code, body)
	}
}

// Regression (KIN-221): a host-socket deploy asks for a step-up whose scope the step-up endpoint accepts. The scope
// was "ghrunners_host_socket" without a target, which identity refuses (400 invalid_scope): no host-socket deploy
// could ever be confirmed.
func TestHostSocketDeployStepUpCanBeGranted(t *testing.T) {
	t.Parallel()
	dir := seededDemo(t)
	base, stop := startServe(t, dir)
	defer stop()
	s := signInDemo(t, base)
	_, body := s.do("GET", "/api/runners", "")
	var nodes []struct {
		ID       string `json:"id"`
		Hostname string `json:"hostname"`
	}
	if err := json.Unmarshal([]byte(body), &nodes); err != nil {
		t.Fatalf("runners %s: %v", body, err)
	}
	build := ""
	for _, n := range nodes {
		if n.Hostname == "build-01" {
			build = n.ID
		}
	}
	deploy := `{"nodeIds":["` + build + `"],"count":1,"repositoryId":81204118,"labels":["self-hosted"],"dockerMode":"host-socket",` +
		`"trustedHostSocket":true,"cpuMillis":500,"memoryBytes":1000000000,"confirmCriticalApps":true}`
	code, body := s.do("POST", "/api/ghrunners", deploy)
	var su struct {
		Error string `json:"error"`
		Scope string `json:"scope"`
	}
	if err := json.Unmarshal([]byte(body), &su); err != nil || code != 403 || su.Error != "step_up_required" {
		t.Fatalf("host-socket deploy without a step-up: %d %s, want 403 step_up_required", code, body)
	}
	if code, body := s.do("POST", "/api/auth/step-up", `{"method":"password","scope":"`+su.Scope+`","password":"`+demoPassword+`"}`); code != 200 {
		t.Fatalf("step-up for scope %q: %d %s, want 200", su.Scope, code, body)
	}
	if code, body := s.do("POST", "/api/ghrunners", deploy); code != 201 {
		t.Errorf("host-socket deploy after the step-up: %d %s, want 201", code, body)
	}
}
