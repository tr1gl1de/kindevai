package youtrack

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
)

// Reading an issue's page (KIN-378): GET requests only, from outbox deliveries.

var _ app.IssueDetailSource = (*Client)(nil)

const (
	// detailFields: a file's url is signed, so it is not even asked for.
	detailFields = "idReadable,description,created,reporter(login,fullName),comments(id),attachments(name,size,mimeType)," +
		"links(direction,linkType(name,sourceToTarget,targetToSource),issues(idReadable,summary,resolved,visibility($type)))"
	detailCommentFields = "text,created,deleted,author(login,fullName),visibility($type)"
)

func (p personValue) name() string {
	if n := strings.TrimSpace(p.FullName); n != "" {
		return n
	}
	return p.Login
}

// IssueDetail implements app.IssueDetailSource.
func (c *Client) IssueDetail(ctx context.Context, baseURL string, token domain.Secret, issueID string) (domain.IssueDetail, error) {
	p, err := issuePath(baseURL, issueID)
	if err != nil {
		return domain.IssueDetail{}, err
	}
	var j struct {
		ID          string       `json:"idReadable"`
		Description string       `json:"description"`
		Created     int64        `json:"created"`
		Reporter    *personValue `json:"reporter"`
		Comments    []struct{}   `json:"comments"`
		Attachments []struct {
			Name string `json:"name"`
			Size int64  `json:"size"`
			Mime string `json:"mimeType"`
		} `json:"attachments"`
		Links []struct {
			Direction string `json:"direction"`
			LinkType  *struct {
				Name           string `json:"name"`
				SourceToTarget string `json:"sourceToTarget"`
				TargetToSource string `json:"targetToSource"`
			} `json:"linkType"`
			Issues []struct {
				ID         string          `json:"idReadable"`
				Summary    string          `json:"summary"`
				Resolved   *int64          `json:"resolved"`
				Visibility *visibilityJSON `json:"visibility"`
			} `json:"issues"`
		} `json:"links"`
	}
	if err := c.get(ctx, p+"?fields="+url.QueryEscape(detailFields), token, &j); err != nil {
		return domain.IssueDetail{}, err
	}
	out := domain.IssueDetail{Description: j.Description, Moved: j.ID != issueID}
	if j.Created > 0 {
		out.Created = time.UnixMilli(j.Created).UTC()
	}
	if j.Reporter != nil {
		out.Reporter = j.Reporter.name()
	}
	for _, a := range j.Attachments {
		out.Attachments = append(out.Attachments, domain.DetailAttachment{Name: a.Name, Mime: a.Mime, Size: a.Size})
	}
	for _, l := range j.Links {
		if l.LinkType == nil {
			continue
		}
		relation := l.LinkType.SourceToTarget
		if l.Direction == "INWARD" && l.LinkType.TargetToSource != "" {
			relation = l.LinkType.TargetToSource
		}
		if relation == "" {
			relation = l.LinkType.Name
		}
		kind := domain.LinkKindOf(l.LinkType.Name, l.Direction)
		for _, to := range l.Issues {
			out.Links = append(out.Links, domain.DetailLink{Relation: relation, Kind: kind, IssueID: to.ID, Summary: to.Summary,
				Resolved: to.Resolved != nil, Restricted: to.Visibility.limited()})
		}
	}
	if out.Moved || len(j.Comments) == 0 {
		return out, nil
	}
	out.CommentsOmitted = max(len(j.Comments)-domain.MaxDetailComments, 0)
	v := url.Values{}
	v.Set("fields", detailCommentFields)
	v.Set("$skip", strconv.Itoa(out.CommentsOmitted))
	v.Set("$top", strconv.Itoa(domain.MaxDetailComments))
	var comments []struct {
		Text       string          `json:"text"`
		Created    int64           `json:"created"`
		Deleted    bool            `json:"deleted"`
		Author     *personValue    `json:"author"`
		Visibility *visibilityJSON `json:"visibility"`
	}
	if err := c.get(ctx, p+"/comments?"+v.Encode(), token, &comments); err != nil {
		return domain.IssueDetail{}, err
	}
	for _, x := range comments {
		if x.Deleted {
			continue
		}
		n := domain.DetailComment{At: time.UnixMilli(x.Created).UTC(), Text: x.Text, Restricted: x.Visibility.limited()}
		if x.Author != nil {
			n.Author = x.Author.name()
		}
		out.Comments = append(out.Comments, n)
	}
	return out, nil
}
