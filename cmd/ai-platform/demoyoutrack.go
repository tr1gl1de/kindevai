package main

import (
	"context"

	integrationsapp "github.com/tr1gl1de/kindevai/internal/integrations/app"
	integrations "github.com/tr1gl1de/kindevai/internal/integrations/domain"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
)

// wireDemoWriteBack points the YouTrack write-back at the demo's YouTrack (KIN-195): the overview shows the demo's
// integrations as "Demo", so a seeded task linked to an issue that completes on stage writes back to it, and every
// write succeeds without a call — nothing goes dead, no write-back alert is raised. Outside demo mode (demo nil: no
// valid demo marker) it changes nothing, so a missing YouTrack connection still fails the write. Call it after
// wireWriteBack, before msg.start.
func wireDemoWriteBack(demo *demoInfo, wf *workflowapp.Service) {
	w, ok := wf.IssueSync.(workflowIssueSync)
	if demo == nil || !ok {
		return
	}
	s := w.s
	s.Connection = demoYouTrackConnection{YouTrackConnection: s.Connection}
	s.Client = demoYouTrackClient{}
}

// demoYouTrackConnection is the demo's YouTrack connection: an address that is never called (demoYouTrackClient
// makes no request) and no token; the projects' bindings are the seeded ones.
type demoYouTrackConnection struct {
	integrationsapp.YouTrackConnection
}

func (demoYouTrackConnection) YouTrackSettings(context.Context) (integrationsapp.YouTrackSettings, error) {
	return integrationsapp.YouTrackSettings{BaseURL: "https://youtrack.demo.invalid"}, nil
}

// demoYouTrackClient accepts every write-back as done and makes no outbound call: an issue without comments, an
// empty article.
type demoYouTrackClient struct{}

func (demoYouTrackClient) IssueComments(context.Context, string, integrations.Secret, string) ([]string, error) {
	return nil, nil
}

func (demoYouTrackClient) AddComment(context.Context, string, integrations.Secret, string, string) error {
	return nil
}

func (demoYouTrackClient) SetState(context.Context, string, integrations.Secret, string, string, string) error {
	return nil
}

func (demoYouTrackClient) ArticleRevision(context.Context, string, integrations.Secret, string) (integrationsapp.ArticleRevision, error) {
	return integrationsapp.ArticleRevision{}, nil
}

func (demoYouTrackClient) UpdateArticle(context.Context, string, integrations.Secret, string, string) error {
	return nil
}
