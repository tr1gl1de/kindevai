package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
)

// Reading a linked YouTrack project's issues for the import into the built-in board (KIN-252). Read-only: the port
// has no write method.

var (
	// ErrIssueUnusable: the issue is too large to read.
	ErrIssueUnusable = errors.New("youtrack: issue unusable")
	// ErrExportRefused: YouTrack refused the token or the request; retrying does not help.
	ErrExportRefused = errors.New("youtrack refused the request")
)

// IssueExportSource reads issues from the YouTrack REST API (the YouTrack client).
type IssueExportSource interface {
	OpenIssues(ctx context.Context, baseURL string, token domain.Secret, shortName string, skip, top int) ([]domain.ExportedIssue, error)
	// ExportIssue reads one issue by its internal id: domain.ErrIssueNotFound, ErrIssueUnusable.
	ExportIssue(ctx context.Context, baseURL string, token domain.Secret, id string, maxComments int) (domain.ExportedIssue, error)
}

// LinkedProject is a project's YouTrack project and the instance it lives on.
type LinkedProject struct {
	ShortName string
	BaseURL   string
}

// IssueExport reads issues of the YouTrack project a project is linked to. OpenIssues and Issue call YouTrack, so
// they run only from outbox deliveries, never from HTTP handlers.
type IssueExport struct {
	Integrations *Service
	Source       IssueExportSource
}

// Linked returns the linked YouTrack project without calling YouTrack: domain.ErrNotBound when there is none,
// domain.ErrNotConfigured when YouTrack is not connected.
func (e IssueExport) Linked(ctx context.Context, projectID string) (LinkedProject, error) {
	sn, err := e.Integrations.YouTrackProjectOf(ctx, projectID)
	if err != nil {
		return LinkedProject{}, err
	}
	if sn == "" {
		return LinkedProject{}, domain.ErrNotBound
	}
	c, err := e.Integrations.Store.YouTrack(ctx)
	if err != nil {
		return LinkedProject{}, err
	}
	return LinkedProject{ShortName: sn, BaseURL: c.BaseURL}, nil
}

// settings returns the connection, refusing one that moved to another instance than p's.
func (e IssueExport) settings(ctx context.Context, p LinkedProject) (YouTrackSettings, error) {
	s, err := e.Integrations.YouTrackSettings(ctx)
	if err != nil {
		return YouTrackSettings{}, err
	}
	if s.BaseURL != p.BaseURL {
		return YouTrackSettings{}, domain.ErrNotConfigured
	}
	return s, nil
}

// OpenIssues lists a page of the project's unresolved issues, oldest first.
func (e IssueExport) OpenIssues(ctx context.Context, p LinkedProject, skip, top int) ([]domain.ExportedIssue, error) {
	s, err := e.settings(ctx, p)
	if err != nil {
		return nil, err
	}
	is, err := e.Source.OpenIssues(ctx, s.BaseURL, s.Token, p.ShortName, skip, top)
	var se *StatusError
	if errors.Is(err, domain.ErrIssueNotFound) || (errors.As(err, &se) && se.Permanent()) {
		return nil, fmt.Errorf("%w: %w", ErrExportRefused, err)
	}
	if err != nil {
		return nil, err
	}
	out := is[:0]
	for _, i := range is {
		if i.Project != p.ShortName { // the query names the project; never hand out another one's issue
			return nil, fmt.Errorf("%w: an issue of another project", ErrExportRefused)
		}
		out = append(out, i)
	}
	return out, nil
}

// Issue reads one issue of the project; one that is gone, not readable or moved to another project is
// domain.ErrIssueNotFound.
func (e IssueExport) Issue(ctx context.Context, p LinkedProject, id string, maxComments int) (domain.ExportedIssue, error) {
	s, err := e.settings(ctx, p)
	if err != nil {
		return domain.ExportedIssue{}, err
	}
	i, err := e.Source.ExportIssue(ctx, s.BaseURL, s.Token, id, maxComments)
	var se *StatusError
	switch {
	case errors.As(err, &se) && (se.Status == 403 || se.Status == 410): // this issue only, the rest may be readable
		return domain.ExportedIssue{}, domain.ErrIssueNotFound
	case errors.As(err, &se) && se.Permanent():
		return domain.ExportedIssue{}, fmt.Errorf("%w: %w", ErrExportRefused, err)
	case err != nil:
		return domain.ExportedIssue{}, err
	case i.ID != id || i.Project != p.ShortName:
		return domain.ExportedIssue{}, domain.ErrIssueNotFound
	}
	return i, nil
}
