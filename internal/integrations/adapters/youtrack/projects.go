package youtrack

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"

	"github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
)

var _ app.YouTrackProjectSource = (*Client)(nil)

const projectsPage = 100

// Projects implements app.YouTrackProjectSource: the projects the token can see, page by page up to limit.
func (c *Client) Projects(ctx context.Context, baseURL string, token domain.Secret, limit int) ([]domain.YouTrackProject, bool, error) {
	out := []domain.YouTrackProject{}
	for {
		v := url.Values{}
		v.Set("fields", "id,shortName,name,archived")
		v.Set("$skip", strconv.Itoa(len(out)))
		v.Set("$top", strconv.Itoa(projectsPage))
		var page []struct {
			ID        string `json:"id"`
			ShortName string `json:"shortName"`
			Name      string `json:"name"`
			Archived  bool   `json:"archived"`
		}
		err := c.get(ctx, baseURL+"/api/admin/projects?"+v.Encode(), token, &page)
		switch {
		case errors.Is(err, domain.ErrIssueNotFound): // how get reports a 404
			return nil, false, domain.ErrNotFound
		case errors.Is(err, errBadResponse):
			return nil, false, fmt.Errorf("%w: %w", app.ErrYouTrackResponse, err)
		case err != nil:
			return nil, false, err
		}
		for _, p := range page {
			if len(out) == limit {
				return out, true, nil
			}
			out = append(out, domain.YouTrackProject{ID: p.ID, ShortName: p.ShortName, Name: p.Name, Archived: p.Archived})
		}
		if len(page) < projectsPage {
			return out, false, nil
		}
	}
}
