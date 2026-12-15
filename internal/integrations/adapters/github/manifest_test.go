package github_test

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/github"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
)

const manifestCode = "a180b1a3d263c81bc6441d7b990bae27d4c10679"

// The manifest asks for what installation tokens request: a permission added to one place only would break every token.
// Commit statuses (KIN-436) have tokens of their own, so an App installed before it asked for them keeps working.
func TestManifestPermissionsMatchTheTokens(t *testing.T) {
	t.Parallel()
	all := maps.Clone(github.TokenPermissions)
	maps.Copy(all, github.StatusTokenPermissions)
	if !maps.Equal(domain.AppPermissions, all) {
		t.Fatalf("manifest %v, tokens %v", domain.AppPermissions, all)
	}
	if _, ok := github.TokenPermissions["statuses"]; ok {
		t.Fatal("every token would fail on an App installed without commit statuses")
	}
	if github.RunnerTokenPermissions[domain.AdministrationPermission] != "write" {
		t.Fatal("runner tokens need administration")
	}
}

func TestConvertManifest(t *testing.T) {
	t.Parallel()
	code, _ := domain.NewManifestCode(manifestCode)
	pem := strconv.Quote(creds(t).PrivateKey.Reveal())
	for _, c := range []struct {
		name   string
		status int
		body   string
		want   error
		ok     bool
		hook   string
	}{
		{"created", 201, `{"id":42,"slug":"kindevai-x","pem":` + pem + `,"webhook_secret":"0123456789abcdef0123","client_secret":"cs"}`, nil, true, "0123456789abcdef0123"},
		{"without a webhook", 201, `{"id":42,"slug":"kindevai-x","pem":` + pem + `,"webhook_secret":null}`, nil, true, ""},
		{"no key", 201, `{"id":42,"slug":"kindevai-x","pem":""}`, nil, false, ""},
		{"expired or used code", 404, `{"message":"Not Found"}`, domain.ErrGitHubNotFound, false, ""},
		{"refused", 422, `{}`, domain.ErrGitHubUnprocessable, false, ""},
		{"outage", 503, ``, domain.ErrGitHubUnavailable, false, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			cl, s, _ := runnerClient(t, func(w http.ResponseWriter, r *http.Request, _ string) {
				if r.Method != http.MethodPost || r.URL.Path != "/app-manifests/"+manifestCode+"/conversions" || r.Header.Get("Authorization") != "" {
					w.WriteHeader(http.StatusTeapot)
					return
				}
				w.WriteHeader(c.status)
				_, _ = io.WriteString(w, c.body)
			})
			got, err := cl.ConvertManifest(t.Context(), code)
			if (err == nil) != c.ok || (c.want != nil && !errors.Is(err, c.want)) {
				t.Fatalf("err = %v", err)
			}
			if s.count() != 1 {
				t.Fatalf("a one-time code was sent %d times", s.count())
			}
			if c.ok && (got.AppID != 42 || got.Slug != "kindevai-x" || got.PrivateKey.IsZero() || got.WebhookSecret.Reveal() != c.hook) {
				t.Fatalf("%+v", got)
			}
			if out := fmt.Sprintf("%v %+v", err, got); strings.Contains(out, manifestCode) || strings.Contains(out, "PRIVATE KEY") {
				t.Fatalf("leaked: %s", out)
			}
		})
	}
}
