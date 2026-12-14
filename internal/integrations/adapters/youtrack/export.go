package youtrack

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
)

// Reading issues for the import into the built-in board (KIN-252): GET requests only, from outbox deliveries.

var _ app.IssueExportSource = (*Client)(nil)

const (
	exportListFields = "id,idReadable,project(shortName),visibility($type),attachments(id),customFields($type,name,value(name))"
	exportFields     = "id,idReadable,project(shortName),visibility($type),attachments(id),summary,description,resolved," +
		"tags(name),comments(id),customFields($type,name,value(name,minutes))," +
		"links(direction,linkType(name,sourceToTarget,targetToSource),issues(id))"
	exportCommentFields = "text,created,deleted,author(login,fullName),visibility($type)"
	// unlimitedVisibility is the $type of a visibility that is not narrowed to groups or users.
	unlimitedVisibility = "UnlimitedVisibility"
)

type visibilityJSON struct {
	Type string `json:"$type"`
}

// limited: anything but "everybody" counts as narrowed, so an unknown kind is not published on the board.
func (v *visibilityJSON) limited() bool { return v != nil && v.Type != unlimitedVisibility }

type customFieldJSON struct {
	Type  string          `json:"$type"`
	Name  string          `json:"name"`
	Value json.RawMessage `json:"value"` // an object, an array, a scalar or null, depending on the field
}

type fieldValue struct {
	Name    string `json:"name"`
	Minutes *int   `json:"minutes"`
}

// value is the field's (first) value; zero for an empty or scalar one.
func (f customFieldJSON) value() fieldValue {
	var v fieldValue
	if json.Unmarshal(f.Value, &v) == nil {
		return v
	}
	var vs []fieldValue
	if json.Unmarshal(f.Value, &vs) == nil && len(vs) > 0 {
		return vs[0]
	}
	return fieldValue{}
}

type exportJSON struct {
	ID         string `json:"id"`
	IDReadable string `json:"idReadable"`
	Project    *struct {
		ShortName string `json:"shortName"`
	} `json:"project"`
	Visibility  *visibilityJSON `json:"visibility"`
	Attachments []struct{}      `json:"attachments"`
	Summary     string          `json:"summary"`
	Description string          `json:"description"`
	Resolved    *int64          `json:"resolved"`
	Tags        []struct {
		Name string `json:"name"`
	} `json:"tags"`
	Comments []struct{}        `json:"comments"`
	Fields   []customFieldJSON `json:"customFields"`
	Links    []struct {
		Direction string `json:"direction"`
		LinkType  struct {
			Name           string `json:"name"`
			SourceToTarget string `json:"sourceToTarget"`
			TargetToSource string `json:"targetToSource"`
		} `json:"linkType"`
		Issues []struct {
			ID string `json:"id"`
		} `json:"issues"`
	} `json:"links"`
}

// stateField picks the issue's state: the field named State, else another field of a state type (a project may
// rename it, e.g. "Stage"), else one named like a state.
func stateField(fs []customFieldJSON) string {
	best, rank := "", 0
	for _, f := range fs {
		if v, r := f.value().Name, stateRank(f.Type, f.Name); r > rank && v != "" {
			best, rank = v, r
		}
	}
	return best
}

// stateRank says how surely a custom field, of an issue or a project, holds the state; 0: it does not.
func stateRank(typ, name string) int {
	switch n := strings.ToLower(name); {
	case n == "state":
		return 3
	case strings.HasPrefix(typ, "State"): // StateIssueCustomField, StateMachineIssueCustomField, StateProjectCustomField
		return 2
	case n == "stage" || n == "status" || n == "состояние" || n == "статус":
		return 1
	}
	return 0
}

func namedField(fs []customFieldJSON, names ...string) fieldValue {
	for _, want := range names {
		for _, f := range fs {
			if strings.EqualFold(f.Name, want) {
				return f.value()
			}
		}
	}
	return fieldValue{}
}

func (j exportJSON) issue() (domain.ExportedIssue, error) {
	id, err := domain.NewInternalIssueID(j.ID)
	if err != nil {
		return domain.ExportedIssue{}, fmt.Errorf("youtrack: %w", errBadResponse)
	}
	key, err := domain.NewIssueID(j.IDReadable)
	if err != nil || j.Project == nil {
		return domain.ExportedIssue{}, fmt.Errorf("youtrack: %w", errBadResponse)
	}
	out := domain.ExportedIssue{ID: id, Key: key, Project: j.Project.ShortName, State: stateField(j.Fields),
		Priority:        namedField(j.Fields, "Priority", "Приоритет").Name,
		EstimateMinutes: namedField(j.Fields, "Estimation", "Estimate", "Original estimation", "Оценка").Minutes,
		Summary:         j.Summary, Description: j.Description, Attachments: len(j.Attachments),
		Restricted: j.Visibility.limited(), Resolved: j.Resolved != nil}
	for _, t := range j.Tags[:min(len(j.Tags), domain.MaxExportTags)] {
		out.Tags = append(out.Tags, t.Name)
	}
	for _, l := range j.Links {
		for _, to := range l.Issues {
			out.Links = append(out.Links, domain.ExportedLink{To: to.ID, Outward: l.Direction != "INWARD",
				Type: l.LinkType.Name, SourceToTarget: l.LinkType.SourceToTarget, TargetToSource: l.LinkType.TargetToSource})
		}
	}
	return out, nil
}

// OpenIssues implements app.IssueExportSource: a page of the project's unresolved issues, oldest first.
func (c *Client) OpenIssues(ctx context.Context, baseURL string, token domain.Secret, shortName string, skip, top int) ([]domain.ExportedIssue, error) {
	v := url.Values{}
	v.Set("query", fmt.Sprintf("project: {%s} #Unresolved sort by: created asc", shortName))
	v.Set("fields", exportListFields)
	v.Set("$skip", strconv.Itoa(skip))
	v.Set("$top", strconv.Itoa(top))
	var page []exportJSON
	if err := c.get(ctx, baseURL+"/api/issues?"+v.Encode(), token, &page); err != nil {
		return nil, err
	}
	out := make([]domain.ExportedIssue, 0, len(page))
	for _, j := range page {
		i, err := j.issue()
		if err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, nil
}

// ExportIssue implements app.IssueExportSource: an issue by its internal id with its newest maxComments comments.
func (c *Client) ExportIssue(ctx context.Context, baseURL string, token domain.Secret, id string, maxComments int) (domain.ExportedIssue, error) {
	id, err := domain.NewInternalIssueID(id)
	if err != nil {
		return domain.ExportedIssue{}, err
	}
	p := baseURL + "/api/issues/" + url.PathEscape(id)
	var j exportJSON
	if err := c.get(ctx, p+"?fields="+url.QueryEscape(exportFields), token, &j); err != nil {
		return domain.ExportedIssue{}, unusable(err)
	}
	out, err := j.issue()
	if err != nil || len(j.Comments) == 0 || out.Restricted || out.Resolved {
		return out, err
	}
	out.CommentsOmitted = max(len(j.Comments)-maxComments, 0)
	v := url.Values{}
	v.Set("fields", exportCommentFields)
	v.Set("$skip", strconv.Itoa(out.CommentsOmitted))
	v.Set("$top", strconv.Itoa(maxComments))
	var comments []struct {
		Text    string `json:"text"`
		Created int64  `json:"created"`
		Deleted bool   `json:"deleted"`
		Author  *struct {
			Login    string `json:"login"`
			FullName string `json:"fullName"`
		} `json:"author"`
		Visibility *visibilityJSON `json:"visibility"`
	}
	if err := c.get(ctx, p+"/comments?"+v.Encode(), token, &comments); err != nil {
		return domain.ExportedIssue{}, unusable(err)
	}
	for _, x := range comments {
		if x.Deleted {
			continue
		}
		e := domain.ExportedComment{At: time.UnixMilli(x.Created).UTC(), Text: x.Text, Restricted: x.Visibility.limited()}
		if x.Author != nil {
			if e.Author = x.Author.FullName; strings.TrimSpace(e.Author) == "" {
				e.Author = x.Author.Login
			}
		}
		out.Comments = append(out.Comments, e)
	}
	return out, nil
}

// unusable marks an answer that is too large to read as app.ErrIssueUnusable.
func unusable(err error) error {
	if errors.Is(err, errTooLarge) {
		return fmt.Errorf("%w: %w", app.ErrIssueUnusable, err)
	}
	return err
}
