package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/youtrack"
	integrationsapp "github.com/tr1gl1de/kindevai/internal/integrations/app"
	integrations "github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	"github.com/tr1gl1de/kindevai/internal/platform/ratelimit"
	"github.com/tr1gl1de/kindevai/internal/platform/redact"
	"github.com/tr1gl1de/kindevai/internal/server"
	trackerhttp "github.com/tr1gl1de/kindevai/internal/tracker/adapters/httpapi"
	trackerdb "github.com/tr1gl1de/kindevai/internal/tracker/adapters/sqlite"
	trackerapp "github.com/tr1gl1de/kindevai/internal/tracker/app"
	tracker "github.com/tr1gl1de/kindevai/internal/tracker/domain"
)

// wireTrackerImport turns on the import of open YouTrack issues into the built-in board (KIN-252): its HTTP API and
// the outbox handler that reads YouTrack step by step. Call it before msg.start.
func wireTrackerImport(trk *trackerModule, inst *bootstrap.Installation, msg *messagingModule, integ *integrationsModule) server.Module {
	source := trackerImportSource{integrationsapp.IssueExport{Integrations: integ.Service, Source: &youtrack.Client{}}}
	trk.Service.Linked = source // KIN-261: an archived board links to its YouTrack project
	imports := &trackerapp.Imports{Board: trk.Service, Store: trackerdb.New(inst.DB), Outbox: msg.Outbox,
		Rights: trk.Service.People.(trackerProjects),
		Source: source}
	msg.Outbox.Handle(trackerapp.TopicImport, imports.HandleStep)
	msg.Outbox.OnDead(trackerapp.TopicImport, imports.HandleDead)
	return &trackerhttp.ImportHandler{Imports: imports, Errors: trk.HTTP.(*trackerhttp.Handler),
		Limiter: ratelimit.New(ratelimit.Config{Burst: 10, Every: time.Minute, MaxKeys: 10_000}, time.Now)}
}

// trackerImportSource gives the tracker the integrations context's issue export, translating types and errors.
// Credentials inside the imported texts are masked: a card is visible to every project member and goes into
// prompts.
type trackerImportSource struct{ export integrationsapp.IssueExport }

func importSourceErr(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, integrations.ErrNotBound):
		return tracker.ErrImportUnlinked
	case errors.Is(err, integrations.ErrNotConfigured), errors.Is(err, integrations.ErrSecretNotSet):
		return trackerapp.ErrSourceNotConnected
	case errors.Is(err, integrationsapp.ErrExportRefused):
		return fmt.Errorf("%w: %w", trackerapp.ErrSourceRefused, err)
	case errors.Is(err, integrations.ErrIssueNotFound):
		return trackerapp.ErrSourceIssueGone
	case errors.Is(err, integrationsapp.ErrIssueUnusable):
		return trackerapp.ErrSourceIssueUnusable
	}
	return err
}

func (s trackerImportSource) LinkedProject(ctx context.Context, projectID string) (tracker.ImportProject, error) {
	p, err := s.export.Linked(ctx, projectID)
	if err != nil {
		return tracker.ImportProject{}, importSourceErr(err)
	}
	return tracker.ImportProject{Key: p.ShortName, Instance: p.BaseURL}, nil
}

func linkedProject(p tracker.ImportProject) integrationsapp.LinkedProject {
	return integrationsapp.LinkedProject{ShortName: p.Key, BaseURL: p.Instance}
}

func (s trackerImportSource) OpenIssues(ctx context.Context, p tracker.ImportProject, skip, top int) ([]trackerapp.SourceIssue, error) {
	is, err := s.export.OpenIssues(ctx, linkedProject(p), skip, top)
	if err != nil {
		return nil, importSourceErr(err)
	}
	out := make([]trackerapp.SourceIssue, 0, len(is))
	for _, i := range is {
		out = append(out, importedIssue(i))
	}
	return out, nil
}

func (s trackerImportSource) Issue(ctx context.Context, p tracker.ImportProject, id string, maxComments int) (trackerapp.SourceIssue, error) {
	i, err := s.export.Issue(ctx, linkedProject(p), id, maxComments)
	if err != nil {
		return trackerapp.SourceIssue{}, importSourceErr(err)
	}
	return importedIssue(i), nil
}

// maskCredentials masks credentials line by line, so the other lines keep their Markdown layout (redact joins the
// words of a text it changes); what only shows across lines, such as a key block, falls back to the whole text.
func maskCredentials(s string) string {
	if redact.Credentials(s) == s {
		return s
	}
	lines := strings.Split(s, "\n")
	for n, l := range lines {
		lines[n] = redact.Credentials(l)
	}
	return redact.Credentials(strings.Join(lines, "\n"))
}

func importedIssue(i integrations.ExportedIssue) trackerapp.SourceIssue {
	out := trackerapp.SourceIssue{ID: i.ID, Key: i.Key, State: i.State, Title: maskCredentials(i.Summary),
		Description: maskCredentials(i.Description), Priority: i.Priority, EstimateMinutes: i.EstimateMinutes,
		Attachments: i.Attachments, Restricted: i.Restricted, Resolved: i.Resolved,
		CommentsOmitted: i.CommentsOmitted}
	for _, t := range i.Tags {
		out.Tags = append(out.Tags, maskCredentials(t))
	}
	for _, l := range i.Links {
		out.Links = append(out.Links, trackerapp.SourceIssueLink{To: l.To, SourceLink: tracker.SourceLink{Outward: l.Outward,
			Type: l.Type, SourceToTarget: l.SourceToTarget, TargetToSource: l.TargetToSource}})
	}
	for _, c := range i.Comments {
		out.Comments = append(out.Comments, trackerapp.SourceComment{Author: c.Author, At: c.At,
			Body: maskCredentials(c.Text), Restricted: c.Restricted})
	}
	return out
}
