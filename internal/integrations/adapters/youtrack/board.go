package youtrack

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
)

// Reading what a board shows of a project (KIN-377): GET requests only, from the board's own background reader.

var _ app.BoardIssueSource = (*Client)(nil)

const (
	// boardFields: no description, comments or attachments, so the copy cannot hold them.
	boardFields = "idReadable,summary,updated,resolved,project(shortName),visibility($type),tags(name)," +
		"customFields($type,name,value(name,login,fullName)),links(direction,linkType(name),issues(idReadable))"
	agileFields = "name,projects(shortName),columnSettings(field(name),columns(presentation,isResolved,ordinal," +
		"wipLimit(max),fieldValues(name)))"
	projectFieldFields = "$type,field(name),bundle(values(name,ordinal,isResolved,archived))"
	agilePage          = 50
	maxAgilePages      = 4
)

type personValue struct {
	Login    string `json:"login"`
	FullName string `json:"fullName"`
}

// person is the field's (first) user.
func (f customFieldJSON) person() personValue {
	var v personValue
	if json.Unmarshal(f.Value, &v) == nil {
		return v
	}
	var vs []personValue
	if json.Unmarshal(f.Value, &vs) == nil && len(vs) > 0 {
		return vs[0]
	}
	return personValue{}
}

// assignee is the field named so, else the first one that holds a user.
func assignee(fs []customFieldJSON) personValue {
	for _, f := range fs {
		if strings.EqualFold(f.Name, "Assignee") || strings.EqualFold(f.Name, "Исполнитель") {
			return f.person()
		}
	}
	for _, f := range fs {
		if strings.HasSuffix(f.Type, "UserIssueCustomField") {
			return f.person()
		}
	}
	return personValue{}
}

type boardJSON struct {
	issueJSON
	Visibility *visibilityJSON   `json:"visibility"`
	Fields     []customFieldJSON `json:"customFields"`
	Links      []struct {
		Direction string `json:"direction"`
		LinkType  *struct {
			Name string `json:"name"`
		} `json:"linkType"`
		Issues []struct {
			ID string `json:"idReadable"`
		} `json:"issues"`
	} `json:"links"`
}

func (j boardJSON) issue(field string) domain.BoardIssue {
	s := j.snapshot()
	a := assignee(j.Fields)
	out := domain.BoardIssue{ID: s.ID, Project: s.Project, Summary: s.Summary, Priority: namedField(j.Fields, "Priority", "Приоритет").Name,
		AssigneeLogin: a.Login, AssigneeName: a.FullName, Tags: s.Tags, Updated: s.Updated, Resolved: s.Resolved, Restricted: j.Visibility.limited()}
	for _, l := range j.Links {
		if l.LinkType == nil {
			continue
		}
		kind := domain.LinkKindOf(l.LinkType.Name, l.Direction)
		for _, to := range l.Issues {
			out.Links = append(out.Links, domain.BoardLink{Kind: kind, IssueID: to.ID})
		}
	}
	if field != "" {
		out.State = namedField(j.Fields, field).Name
	} else {
		out.State = stateField(j.Fields)
	}
	return out
}

// projectQuery is the search for the project's issues, changed since the day before since (YouTrack compares whole days in
// the token owner's time zone).
func (c *Client) projectQuery(shortName string, since int64) string {
	s := fmt.Sprintf("project: {%s}", shortName)
	if since > 0 {
		from := time.UnixMilli(since).UTC().AddDate(0, 0, -1).Format(time.DateOnly)
		to := c.now().UTC().AddDate(0, 0, 1).Format(time.DateOnly)
		s += fmt.Sprintf(" updated: %s .. %s", from, to)
	}
	return s
}

// search reads a page of issues; a refused search means that YouTrack does not know the project.
func (c *Client) search(ctx context.Context, baseURL string, token domain.Secret, query, fields string, skip, top int, dst any) error {
	v := url.Values{}
	v.Set("query", query)
	v.Set("fields", fields)
	v.Set("$skip", strconv.Itoa(skip))
	v.Set("$top", strconv.Itoa(top))
	err := c.get(ctx, baseURL+"/api/issues?"+v.Encode(), token, dst)
	switch {
	case badQuery(err):
		return fmt.Errorf("%w (%w)", app.ErrYouTrackProjectMissing, err)
	case errors.Is(err, errBadResponse):
		return fmt.Errorf("%w: %w", app.ErrYouTrackResponse, err)
	}
	return err
}

// BoardIssues implements app.BoardIssueSource.
func (c *Client) BoardIssues(ctx context.Context, baseURL string, token domain.Secret, q app.BoardQuery) ([]domain.BoardIssue, error) {
	var page []boardJSON
	if err := c.search(ctx, baseURL, token, c.projectQuery(q.ShortName, q.Since)+" sort by: updated desc", boardFields, q.Skip, q.Top, &page); err != nil {
		return nil, err
	}
	out := make([]domain.BoardIssue, 0, len(page))
	for _, j := range page {
		out = append(out, j.issue(q.StateField))
	}
	return out, nil
}

// BoardIssueIDs implements app.BoardIssueSource.
func (c *Client) BoardIssueIDs(ctx context.Context, baseURL string, token domain.Secret, shortName string, skip, top int) ([]string, error) {
	var page []struct {
		ID string `json:"idReadable"`
	}
	if err := c.search(ctx, baseURL, token, c.projectQuery(shortName, 0)+" sort by: updated desc", "idReadable", skip, top, &page); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(page))
	for _, j := range page {
		out = append(out, j.ID)
	}
	return out, nil
}

// BoardIssue implements app.BoardIssueSource.
func (c *Client) BoardIssue(ctx context.Context, baseURL string, token domain.Secret, issueID, stateField string) (domain.BoardIssue, error) {
	p, err := issuePath(baseURL, issueID)
	if err != nil {
		return domain.BoardIssue{}, err
	}
	var j boardJSON
	if err := c.get(ctx, p+"?fields="+url.QueryEscape(boardFields), token, &j); err != nil {
		return domain.BoardIssue{}, err
	}
	return j.issue(stateField), nil
}

// BoardSchema implements app.BoardIssueSource: the agile board of the project alone, else one it shares, else the values of
// the project's state field. A token that may not read one of them gets the next.
func (c *Client) BoardSchema(ctx context.Context, baseURL string, token domain.Secret, shortName string) (domain.BoardSchema, error) {
	s, ok, err := c.agileSchema(ctx, baseURL, token, shortName)
	if ok || err != nil && !denied(err) {
		return s, err
	}
	s, ok, err = c.fieldSchema(ctx, baseURL, token, shortName)
	if ok || err != nil && !denied(err) {
		return s, err
	}
	return domain.BoardSchema{Source: domain.BoardFromIssues}, nil
}

// denied: the token may not read it, or this YouTrack does not have it. 401 is different: the token itself is refused.
func denied(err error) bool {
	var se *app.StatusError
	return errors.Is(err, domain.ErrIssueNotFound) || errors.Is(err, errBadResponse) || errors.As(err, &se) && se.Permanent() && se.Status != 401
}

type agileColumnJSON struct {
	Presentation string `json:"presentation"`
	Resolved     bool   `json:"isResolved"`
	Ordinal      int    `json:"ordinal"`
	WIP          *struct {
		Max *int `json:"max"`
	} `json:"wipLimit"`
	Values []struct {
		Name string `json:"name"`
	} `json:"fieldValues"`
}

type stateValueJSON struct {
	Name     string `json:"name"`
	Ordinal  int    `json:"ordinal"`
	Resolved bool   `json:"isResolved"`
	Archived bool   `json:"archived"`
}

type agileJSON struct {
	Name     string `json:"name"`
	Projects []struct {
		ShortName string `json:"shortName"`
	} `json:"projects"`
	Settings *struct {
		Field *struct {
			Name string `json:"name"`
		} `json:"field"`
		Columns []agileColumnJSON `json:"columns"`
	} `json:"columnSettings"`
}

func (a agileJSON) has(shortName string) bool {
	for _, p := range a.Projects {
		if p.ShortName == shortName {
			return true
		}
	}
	return false
}

func (a agileJSON) schema() domain.BoardSchema {
	s := domain.BoardSchema{Source: domain.BoardFromAgile, Field: a.Settings.Field.Name, Board: a.Name}
	cols := slices.Clone(a.Settings.Columns)
	slices.SortStableFunc(cols, func(x, y agileColumnJSON) int { return x.Ordinal - y.Ordinal })
	for _, c := range cols {
		n := domain.BoardColumn{Name: c.Presentation, Resolved: c.Resolved}
		if c.WIP != nil && c.WIP.Max != nil {
			n.WIPLimit = *c.WIP.Max
		}
		for _, v := range c.Values {
			n.States = append(n.States, v.Name)
		}
		s.Columns = append(s.Columns, n)
	}
	return s
}

func (c *Client) agileSchema(ctx context.Context, baseURL string, token domain.Secret, shortName string) (domain.BoardSchema, bool, error) {
	var best *agileJSON
	for page := range maxAgilePages {
		v := url.Values{}
		v.Set("fields", agileFields)
		v.Set("$skip", strconv.Itoa(page*agilePage))
		v.Set("$top", strconv.Itoa(agilePage))
		var boards []agileJSON
		if err := c.get(ctx, baseURL+"/api/agiles?"+v.Encode(), token, &boards); err != nil {
			return domain.BoardSchema{}, false, err
		}
		for i, a := range boards {
			if !a.has(shortName) || a.Settings == nil || a.Settings.Field == nil || len(a.Settings.Columns) == 0 {
				continue
			}
			if best == nil || len(a.Projects) < len(best.Projects) || len(a.Projects) == len(best.Projects) && a.Name < best.Name {
				best = &boards[i]
			}
		}
		if len(boards) < agilePage {
			break
		}
	}
	if best == nil {
		return domain.BoardSchema{}, false, nil
	}
	return best.schema(), true, nil
}

func (c *Client) fieldSchema(ctx context.Context, baseURL string, token domain.Secret, shortName string) (domain.BoardSchema, bool, error) {
	v := url.Values{}
	v.Set("fields", projectFieldFields)
	v.Set("$top", "200")
	var fields []struct {
		Type  string `json:"$type"`
		Field *struct {
			Name string `json:"name"`
		} `json:"field"`
		Bundle *struct {
			Values []stateValueJSON `json:"values"`
		} `json:"bundle"`
	}
	if err := c.get(ctx, baseURL+"/api/admin/projects/"+url.PathEscape(shortName)+"/customFields?"+v.Encode(), token, &fields); err != nil {
		return domain.BoardSchema{}, false, err
	}
	best, rank := -1, 0
	for i, f := range fields {
		if f.Field == nil || f.Bundle == nil || len(f.Bundle.Values) == 0 {
			continue
		}
		if r := stateRank(f.Type, f.Field.Name); r > rank {
			best, rank = i, r
		}
	}
	if best < 0 {
		return domain.BoardSchema{}, false, nil
	}
	f := fields[best]
	values := slices.Clone(f.Bundle.Values)
	slices.SortStableFunc(values, func(x, y stateValueJSON) int { return x.Ordinal - y.Ordinal })
	s := domain.BoardSchema{Source: domain.BoardFromField, Field: f.Field.Name}
	for _, x := range values {
		if !x.Archived {
			s.Columns = append(s.Columns, domain.BoardColumn{Name: x.Name, States: []string{x.Name}, Resolved: x.Resolved})
		}
	}
	return s, true, nil
}
