package main

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

// ownerStepUp confirms scope for the session in client's cookie jar with the test Owner's password (KIN-441: the
// guarded endpoints answer 403 step_up_required until then).
func ownerStepUp(t *testing.T, client *http.Client, base, scope string) {
	t.Helper()
	req, _ := http.NewRequestWithContext(t.Context(), "POST", base+"/api/auth/step-up",
		strings.NewReader(`{"method":"password","scope":"`+scope+`","password":"correct horse battery"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("step-up %s = %d %s", scope, resp.StatusCode, b)
	}
}
