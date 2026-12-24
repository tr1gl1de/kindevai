package youtrack

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
)

// Write-back (KIN-38): comments, commands and Knowledge Base articles, written as the connection's (integration)
// user. Like the reads, it runs only from outbox deliveries.

var _ app.SyncClient = (*Client)(nil)

// maxCommentScan is how many of an issue's comments the marker search reads (the newest ones).
const maxCommentScan = 200

func issuePath(baseURL, issueID string) (string, error) {
	id, err := domain.NewIssueID(issueID)
	if err != nil {
		return "", err
	}
	return baseURL + "/api/issues/" + url.PathEscape(id), nil
}

// IssueComments implements app.SyncClient: the texts of the issue's newest comments.
func (c *Client) IssueComments(ctx context.Context, baseURL string, token domain.Secret, issueID string) ([]string, error) {
	p, err := issuePath(baseURL, issueID)
	if err != nil {
		return nil, err
	}
	var n struct {
		Comments []struct{} `json:"comments"`
	}
	if err := c.get(ctx, p+"?fields=comments(id)", token, &n); err != nil {
		return nil, err
	}
	v := url.Values{}
	v.Set("fields", "text")
	v.Set("$skip", "0")
	if len(n.Comments) > maxCommentScan {
		v.Set("$skip", strconv.Itoa(len(n.Comments)-maxCommentScan))
	}
	v.Set("$top", strconv.Itoa(maxCommentScan))
	var out []struct {
		Text string `json:"text"`
	}
	if err := c.get(ctx, p+"/comments?"+v.Encode(), token, &out); err != nil {
		return nil, err
	}
	texts := make([]string, 0, len(out))
	for _, x := range out {
		texts = append(texts, x.Text)
	}
	return texts, nil
}

// AddComment implements app.SyncClient.
func (c *Client) AddComment(ctx context.Context, baseURL string, token domain.Secret, issueID, text string) error {
	p, err := issuePath(baseURL, issueID)
	if err != nil {
		return err
	}
	body, err := json.Marshal(map[string]string{"text": text})
	if err != nil {
		return err
	}
	var out struct{}
	return c.do(ctx, "POST", p+"/comments?fields=id", token, body, &out)
}

// ApplyCommand runs a YouTrack command (e.g. "State In Progress") on one issue.
func (c *Client) ApplyCommand(ctx context.Context, baseURL string, token domain.Secret, issueID, command string) error {
	id, err := domain.NewIssueID(issueID)
	if err != nil {
		return err
	}
	body, err := json.Marshal(map[string]any{"query": command, "issues": []map[string]string{{"idReadable": id}}})
	if err != nil {
		return err
	}
	var out struct{}
	return c.do(ctx, "POST", baseURL+"/api/commands?fields=id", token, body, &out)
}

// stateFieldsFields reads what setting a state needs: the issue's fields, their types and the values each takes.
const stateFieldsFields = "customFields($type,name,projectCustomField(bundle(values(name,localizedName))))"

type settableFieldJSON struct {
	Type    string `json:"$type"`
	Name    string `json:"name"`
	Project *struct {
		Bundle *struct {
			Values []struct {
				Name      string `json:"name"`
				Localized string `json:"localizedName"`
			} `json:"values"`
		} `json:"bundle"`
	} `json:"projectCustomField"`
}

// value is the field's own name of the state, which may be given in any case or as its translation; listed: the field
// tells which values it takes; known: the state is one of them.
func (f settableFieldJSON) value(state string) (name string, listed, known bool) {
	if f.Project == nil || f.Project.Bundle == nil || len(f.Project.Bundle.Values) == 0 {
		return state, false, false
	}
	for _, v := range f.Project.Bundle.Values {
		if strings.EqualFold(v.Name, state) {
			return v.Name, true, true
		}
	}
	for _, v := range f.Project.Bundle.Values {
		if strings.EqualFold(v.Localized, state) {
			return v.Name, true, true
		}
	}
	return state, true, false
}

// directTypes are the fields whose value is set by its name. A state machine takes events instead, and other types are
// left to the command parser.
var directTypes = []string{"StateIssueCustomField", "SingleEnumIssueCustomField", "SingleOwnedIssueCustomField",
	"SingleVersionIssueCustomField", "SingleBuildIssueCustomField"}

func unsent(detail string) error {
	return fmt.Errorf("%w (%w)", app.ErrStateUnsent, &app.StatusError{Status: http.StatusBadRequest, Detail: detail})
}

// SetState implements app.SyncClient. The issue says which type its field has: most are updated directly, which depends on
// neither the command syntax nor the token user's language (KIN-641); workflow rules run either way.
func (c *Client) SetState(ctx context.Context, baseURL string, token domain.Secret, issueID, field, state string) error {
	p, err := issuePath(baseURL, issueID)
	if err != nil {
		return err
	}
	var issue struct {
		Fields []settableFieldJSON `json:"customFields"`
	}
	if err := c.get(ctx, p+"?fields="+url.QueryEscape(stateFieldsFields), token, &issue); err != nil {
		return err
	}
	var target *settableFieldJSON
	rank := 0
	for i, f := range issue.Fields {
		switch r := stateRank(f.Type, f.Name); {
		case field != "" && strings.EqualFold(f.Name, field):
			target, rank = &issue.Fields[i], 4
		case field == "" && r > rank:
			target, rank = &issue.Fields[i], r
		}
	}
	if target == nil {
		return unsent("the issue has no field " + cmp.Or(field, "of states"))
	}
	value, listed, known := target.value(state)
	noValue := "the field " + target.Name + " has no value " + state
	if slices.Contains(directTypes, target.Type) {
		if listed && !known { // removed or renamed in YouTrack: not to be mistaken for a rule that refuses the move
			return unsent(noValue)
		}
		body, err := json.Marshal(map[string]any{"customFields": []map[string]any{
			{"name": target.Name, "$type": target.Type, "value": map[string]string{"name": value}}}})
		if err != nil {
			return err
		}
		var out struct{}
		return c.do(ctx, "POST", p+"?fields=id", token, body, &out)
	}
	// The command is text: only a value the field takes goes into it, so it cannot carry a second command.
	command, ok := domain.StateCommand(target.Name, value)
	if !ok || !known {
		return unsent(noValue)
	}
	err = c.ApplyCommand(ctx, baseURL, token, issueID, command)
	var se *app.StatusError
	if errors.As(err, &se) && se.Status == http.StatusBadRequest && c.unreadable(ctx, baseURL, token, issueID, command) {
		return fmt.Errorf("%w (%w)", app.ErrStateUnsent, err)
	}
	return err
}

// unreadable asks YouTrack to read a command without running it: true when its parser cannot, as opposed to a rule that
// refuses a command it understands. No answer: false, the refusal stands as it came.
func (c *Client) unreadable(ctx context.Context, baseURL string, token domain.Secret, issueID, command string) bool {
	body, err := json.Marshal(map[string]any{"query": command, "caret": utf8.RuneCountInString(command),
		"issues": []map[string]string{{"idReadable": issueID}}})
	if err != nil {
		return false
	}
	var out struct {
		Commands []struct {
			Error bool `json:"error"`
		} `json:"commands"`
	}
	if err := c.do(ctx, "POST", baseURL+"/api/commands/assist?fields=commands(error,description)", token, body, &out); err != nil {
		return false
	}
	for _, x := range out.Commands {
		if x.Error {
			return true
		}
	}
	return false
}

// ArticleRevision implements app.SyncClient: the article's content and `updated` time.
func (c *Client) ArticleRevision(ctx context.Context, baseURL string, token domain.Secret, articleID string) (app.ArticleRevision, error) {
	if !articleIDRe.MatchString(articleID) {
		return app.ArticleRevision{}, domain.ErrIssueNotFound
	}
	var j struct {
		Content string `json:"content"`
		Updated int64  `json:"updated"`
	}
	if err := c.get(ctx, baseURL+"/api/articles/"+url.PathEscape(articleID)+"?fields=content,updated", token, &j); err != nil {
		return app.ArticleRevision{}, err
	}
	return app.ArticleRevision{Content: j.Content, Updated: j.Updated}, nil
}

// UpdateArticle implements app.SyncClient: replaces the article's content.
func (c *Client) UpdateArticle(ctx context.Context, baseURL string, token domain.Secret, articleID, content string) error {
	if !articleIDRe.MatchString(articleID) {
		return domain.ErrIssueNotFound
	}
	body, err := json.Marshal(map[string]string{"content": content})
	if err != nil {
		return err
	}
	var out struct{}
	return c.do(ctx, "POST", baseURL+"/api/articles/"+url.PathEscape(articleID)+"?fields=id", token, body, &out)
}
