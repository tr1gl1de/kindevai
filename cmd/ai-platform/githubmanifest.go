package main

import (
	"crypto/rand"

	identityhttp "github.com/tr1gl1de/kindevai/internal/identity/adapters/httpapi"
	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/github"
	integrationshttp "github.com/tr1gl1de/kindevai/internal/integrations/adapters/httpapi"
	integrationsdb "github.com/tr1gl1de/kindevai/internal/integrations/adapters/sqlite"
	integrationsapp "github.com/tr1gl1de/kindevai/internal/integrations/app"
	integrations "github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
)

// wireGitHubManifest enables creating the GitHub App in one click (KIN-280). GitHub Enterprise Server and the demo keep
// the manual way only; the App gets a webhook when the first --public-url origin is one GitHub can reach.
func wireGitHubManifest(inst *bootstrap.Installation, msg *messagingModule, integ *integrationsModule,
	stepUp integrationshttp.StepUpFunc, githubAPI, publicURL string, demo bool) {
	cfg := integrationsapp.ManifestConfig{Store: integrationsdb.New(inst.DB), NewState: func() string { return rand.Text() + rand.Text() }}
	switch {
	case demo:
		cfg.Reason = "demo"
	case githubAPI != github.DefaultBaseURL:
		cfg.Reason = "enterprise"
	default:
		cfg.WebURL = integrationsapp.GitHubWebURL
	}
	if origin := taskLinkBase(publicURL); integrations.WebhookReachable(origin) {
		cfg.PublicOrigin = origin
	}
	integ.GitHub.Manifests = cfg
	msg.Outbox.Handle(integrationsapp.TopicManifestExchange, integ.GitHub.HandleManifestExchange)
	msg.Outbox.OnDead(integrationsapp.TopicManifestExchange, integ.GitHub.ManifestExchangeDead)
	if h, ok := integ.HTTP.(*integrationshttp.Handler); ok {
		h.StepUp, h.SessionHash = stepUp, identityhttp.SessionHash
	}
}
