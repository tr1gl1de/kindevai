package youtrack

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/platform/redact"
)

// maxIssuesBytes bounds one issues response (a page of 50 snapshots is a few KiB; summaries are short).
const maxIssuesBytes = 4 << 20

// issueFields are the only fields requested: the description and comments are never read by the intake.
const issueFields = "idReadable,summary,updated,resolved,reporter(login),tags(name),project(shortName)"

// Client reads issues for the intake (KIN-27). It runs from the poller and from outbox deliveries, never from
// HTTP handlers. Redirects are not followed, so the token only ever goes to the configured base URL.
type Client struct {
	HTTP    *http.Client     // default: a plain client
	Timeout time.Duration    // per request, default 30s
	Now     func() time.Time // default time.Now; bounds the date window of a poll query
}

func (c *Client) client() *http.Client {
	h := http.Client{}
	if c.HTTP != nil {
		h = *c.HTTP
	}
	h.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &h
}

func (c *Client) now() time.Time {
	if c.Now == nil {
		return time.Now()
	}
	return c.Now()
}

type issueJSON struct {
	IDReadable string `json:"idReadable"`
	Summary    string `json:"summary"`
	Updated    int64  `json:"updated"`
	Resolved   *int64 `json:"resolved"`
	Reporter   *struct {
		Login string `json:"login"`
	} `json:"reporter"`
	Tags []struct {
		Name string `json:"name"`
	} `json:"tags"`
	Project *struct {
		ShortName string `json:"shortName"`
	} `json:"project"`
}

func (j issueJSON) snapshot() domain.IssueSnapshot {
	s := domain.IssueSnapshot{ID: j.IDReadable, Summary: j.Summary, Updated: j.Updated, Resolved: j.Resolved != nil}
	if j.Reporter != nil {
		s.Reporter = j.Reporter.Login
	}
	if j.Project != nil {
		s.Project = j.Project.ShortName
	}
	for i, t := range j.Tags {
		if i == domain.MaxSnapshotTags {
			break
		}
		s.Tags = append(s.Tags, t.Name)
	}
	return s
}

// query is the YouTrack search for a poll page. The date window is coarse (YouTrack compares whole days in the
// token owner's time zone), so it starts a day before the cursor; already received issues are deduplicated by the
// inbox and a late page never loses an issue.
func (c *Client) query(q app.IssueQuery) string {
	s := fmt.Sprintf("project: {%s} tag: {%s}", q.ShortName, q.Tag)
	if q.Since > 0 {
		from := time.UnixMilli(q.Since).UTC().AddDate(0, 0, -1).Format(time.DateOnly)
		to := c.now().UTC().AddDate(0, 0, 1).Format(time.DateOnly)
		s += fmt.Sprintf(" updated: %s .. %s", from, to)
	}
	return s + " sort by: updated asc"
}

// UpdatedIssues implements app.IssueSource.
func (c *Client) UpdatedIssues(ctx context.Context, baseURL string, token domain.Secret, q app.IssueQuery) ([]domain.IssueSnapshot, error) {
	v := url.Values{}
	v.Set("query", c.query(q))
	v.Set("fields", issueFields)
	v.Set("$skip", strconv.Itoa(q.Skip))
	v.Set("$top", strconv.Itoa(q.Top))
	var out []issueJSON
	if err := c.get(ctx, baseURL+"/api/issues?"+v.Encode(), token, &out); err != nil {
		return nil, c.explainQuery(ctx, baseURL, token, q, err)
	}
	issues := make([]domain.IssueSnapshot, 0, len(out))
	for _, j := range out {
		issues = append(issues, j.snapshot())
	}
	return issues, nil
}

// explainQuery turns the HTTP 400 YouTrack gives for a search that names an unknown project or tag ("Can't parse search
// query") into what is missing. The two are asked for one at a time: the error text is not a contract, and the tag's
// own API may show the token's user less than the search does. Any other failure stays as it is.
func (c *Client) explainQuery(ctx context.Context, baseURL string, token domain.Secret, q app.IssueQuery, cause error) error {
	if !badQuery(cause) {
		return cause
	}
	for _, part := range []struct {
		query   string
		missing error
	}{
		{fmt.Sprintf("project: {%s}", q.ShortName), app.ErrYouTrackProjectMissing},
		{fmt.Sprintf("tag: {%s}", q.Tag), app.ErrYouTrackTagMissing},
	} {
		v := url.Values{}
		v.Set("query", part.query)
		v.Set("fields", "id")
		v.Set("$top", "1")
		var out []struct{}
		if err := c.get(ctx, baseURL+"/api/issues?"+v.Encode(), token, &out); badQuery(err) {
			return fmt.Errorf("%w (%w)", part.missing, err)
		} else if err != nil {
			return err
		}
	}
	return cause
}

func badQuery(err error) bool {
	var se *app.StatusError
	return errors.As(err, &se) && se.Status == http.StatusBadRequest
}

// Issue implements app.IssueSource.
func (c *Client) Issue(ctx context.Context, baseURL string, token domain.Secret, issueID string) (domain.IssueSnapshot, error) {
	id, err := domain.NewIssueID(issueID)
	if err != nil {
		return domain.IssueSnapshot{}, err
	}
	var j issueJSON
	if err := c.get(ctx, baseURL+"/api/issues/"+url.PathEscape(id)+"?fields="+url.QueryEscape(issueFields), token, &j); err != nil {
		return domain.IssueSnapshot{}, err
	}
	return j.snapshot(), nil
}

// errBadResponse: YouTrack answered 200 with a body that cannot be used (malformed or too large).
var errBadResponse = errors.New("malformed response")

// errTooLarge: the body is over maxIssuesBytes; asking again does not help, so the outbox does not (KIN-347).
var errTooLarge = messaging.Permanent(fmt.Errorf("%w: over Kindevai's limit of %d KiB", errBadResponse, maxIssuesBytes>>10))

// tagEventFields are the fields of a tag activity: who changed which tags when.
const tagEventFields = "id,timestamp,author(login),added(name),removed(name)"

type tagEventJSON struct {
	Timestamp int64 `json:"timestamp"`
	Author    *struct {
		Login string `json:"login"`
	} `json:"author"`
	Added []struct {
		Name string `json:"name"`
	} `json:"added"`
	Removed []struct {
		Name string `json:"name"`
	} `json:"removed"`
}

// TagEvents implements app.IssueSource: the issue's tag history, newest first (KIN-50). A history longer than
// domain.MaxTagEvents, or one that cannot be parsed, is app.ErrTagHistoryUnusable.
func (c *Client) TagEvents(ctx context.Context, baseURL string, token domain.Secret, issueID string) ([]domain.TagEvent, error) {
	id, err := domain.NewIssueID(issueID)
	if err != nil {
		return nil, err
	}
	v := url.Values{}
	v.Set("categories", "TagsCategory")
	v.Set("fields", tagEventFields)
	v.Set("reverse", "true")
	v.Set("$top", strconv.Itoa(domain.MaxTagEvents+1))
	var out []tagEventJSON
	err = c.get(ctx, baseURL+"/api/issues/"+url.PathEscape(id)+"/activities?"+v.Encode(), token, &out)
	switch {
	case errors.Is(err, errBadResponse):
		return nil, fmt.Errorf("%w: %w", app.ErrTagHistoryUnusable, err)
	case err != nil:
		return nil, err
	case len(out) > domain.MaxTagEvents:
		return nil, fmt.Errorf("%w: more than %d tag changes", app.ErrTagHistoryUnusable, domain.MaxTagEvents)
	}
	events := make([]domain.TagEvent, 0, len(out))
	for _, j := range out {
		e := domain.TagEvent{At: j.Timestamp}
		if j.Author != nil {
			e.Author = j.Author.Login
		}
		for _, t := range j.Added {
			e.Added = append(e.Added, t.Name)
		}
		for _, t := range j.Removed {
			e.Removed = append(e.Removed, t.Name)
		}
		events = append(events, e)
	}
	return events, nil
}

func (c *Client) get(ctx context.Context, u string, token domain.Secret, dst any) error {
	return c.do(ctx, http.MethodGet, u, token, nil, dst)
}

// do sends one request (payload: JSON or nil) and decodes a 200 response into dst.
func (c *Client) do(ctx context.Context, method, u string, token domain.Secret, payload []byte, dst any) error {
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var rd io.Reader
	if payload != nil {
		rd = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return errors.New("youtrack: bad base URL")
	}
	req.Header.Set("Authorization", "Bearer "+token.Reveal())
	req.Header.Set("Accept", "application/json")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.client().Do(req)
	if err != nil {
		return fmt.Errorf("youtrack: %s", networkDetail(err))
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return domain.ErrIssueNotFound
	case resp.StatusCode != http.StatusOK:
		return &app.StatusError{Status: resp.StatusCode, Detail: errorDetail(resp, token), RetryAfter: retryAfter(resp.Header.Get("Retry-After"))}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxIssuesBytes+1))
	if err != nil {
		return fmt.Errorf("youtrack: reading response: %s", networkDetail(err))
	}
	if len(body) > maxIssuesBytes {
		return fmt.Errorf("youtrack: %w", errTooLarge)
	}
	if err := json.Unmarshal(body, dst); err != nil {
		return fmt.Errorf("youtrack: %w", errBadResponse)
	}
	return nil
}

// maxDetail bounds YouTrack's explanation in characters.
const maxDetail = 200

// errorDetail is YouTrack's explanation of a refused request, made safe for logs and the panel: from its JSON error only,
// one line, short, without the token or anything that looks like a credential.
func errorDetail(resp *http.Response, token domain.Secret) string {
	if resp.StatusCode < 400 || resp.StatusCode >= 500 {
		return ""
	}
	var e struct {
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&e) != nil {
		return ""
	}
	text := cmp.Or(e.Description, e.Error)
	if t := token.Reveal(); t != "" {
		text = strings.ReplaceAll(text, t, "[redacted]")
	}
	text = strings.Join(strings.FieldsFunc(text, func(r rune) bool { return unicode.IsSpace(r) || !unicode.IsPrint(r) }), " ")
	text = redact.Text(text)
	if r := []rune(text); len(r) > maxDetail {
		text = string(r[:maxDetail]) + "…"
	}
	return text
}

// retryAfter parses a Retry-After in seconds (HTTP dates are rare from YouTrack and ignored), capped at an hour.
func retryAfter(h string) time.Duration {
	n, err := strconv.Atoi(h)
	if err != nil || n <= 0 {
		return 0
	}
	return min(time.Duration(n)*time.Second, time.Hour)
}
