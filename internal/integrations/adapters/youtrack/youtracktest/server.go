// Package youtracktest is a strict YouTrack for tests (KIN-377). It answers like the real REST API where a kind fake
// hides mistakes: only the requested fields are returned, a search that names an unknown project, tag or word is HTTP 400
// with YouTrack's wording, pages are cut at $top, what the token's user may not see does not exist, and a command or an update that
// a workflow or the project refuses is HTTP 400 with the reason.
package youtracktest

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// Issue is an issue of the fake.
type Issue struct {
	ID          string // readable
	Summary     string
	Description string
	State       string
	Priority    string
	Assignee    User
	Tags        []string
	Created     int64
	Updated     int64
	Resolved    bool
	Limited     bool // its visibility is narrowed to a group
	Hidden      bool // the token's user may not see it
	Comments    []Comment
	Attachments []Attachment
	Links       []Link
	TagHistory  []map[string]any
}

// User is a YouTrack user.
type User struct{ Login, Name string }

// Comment is a comment of an issue.
type Comment struct {
	Author  User
	Text    string
	Created int64
	Deleted bool
	Limited bool
}

// Attachment is a file of an issue.
type Attachment struct {
	Name, Mime string
	Size       int64
}

// Link is a link to another issue: its direction, its type's name (SourceToTarget when empty) and how it reads from each side.
type Link struct {
	Name                                      string
	Direction, SourceToTarget, TargetToSource string
	Issues                                    []string
}

// State is a value of the project's state field.
type State struct {
	Name      string
	Localized string // the token user's translation, if any
	Resolved  bool
}

// Agile is an agile board.
type Agile struct {
	Name     string
	Projects []string
	Columns  []State // the column of each state
}

// Server is the fake. Change its fields only through Do.
type Server struct {
	URL   string
	Token string

	mu      sync.Mutex
	Project string // the short name
	Field   string // the state field's name
	// FieldType is the $type of the issues' state field; "" is a plain state field. A state machine takes commands only.
	FieldType string
	States    []State
	Tags      []string
	Issues    map[string]*Issue
	Agiles    []Agile
	Status    map[string]int                          // path prefix -> an answer instead of the real one
	Retry     int                                     // Retry-After seconds sent with 429
	Refuse    func(issue *Issue, state string) string // a workflow rule: why the change is refused; "" lets it through
	Requests  []string                                // "METHOD path?query", decoded
	Now       func() time.Time
}

// New starts a YouTrack with one project whose state field has the states.
func New(t *testing.T, project string, states ...State) *Server {
	t.Helper()
	s := Make(project, states...)
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	s.URL = srv.URL
	return s
}

// Make is New without a listener, for the program in serve/.
func Make(project string, states ...State) *Server {
	return &Server{Token: "perm:" + "fake.token", Project: project, Field: "State", States: states, Tags: []string{"kindevai"},
		Issues: map[string]*Issue{}, Status: map[string]int{}, Now: time.Now}
}

// Do changes the fake.
func (s *Server) Do(fn func(s *Server)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(s)
}

// Add adds or replaces issues.
func (s *Server) Add(issues ...Issue) {
	s.Do(func(s *Server) {
		for _, i := range issues {
			s.Issues[i.ID] = &i
		}
	})
}

// Seen counts the requests whose line contains part.
func (s *Server) Seen(part string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, r := range s.Requests {
		if strings.Contains(r, part) {
			n++
		}
	}
	return n
}

// Issue returns a copy of an issue.
func (s *Server) Issue(id string) Issue {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := s.Issues[id]; i != nil {
		return *i
	}
	return Issue{}
}

func fail(w http.ResponseWriter, status int, code, text string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code, "error_description": text})
}

// ServeHTTP answers a request.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	q := r.URL.Query()
	s.Requests = append(s.Requests, r.Method+" "+r.URL.Path+" "+q.Get("query"))
	for prefix, status := range s.Status {
		if strings.HasPrefix(r.URL.Path, prefix) || strings.HasPrefix(r.Method+" "+r.URL.Path, prefix) {
			if status == http.StatusTooManyRequests && s.Retry > 0 {
				w.Header().Set("Retry-After", strconv.Itoa(s.Retry))
			}
			fail(w, status, http.StatusText(status), "")
			return
		}
	}
	if r.Header.Get("Authorization") != "Bearer "+s.Token {
		fail(w, http.StatusUnauthorized, "Unauthorized", "")
		return
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	var out any
	switch {
	case r.URL.Path == "/api/users/me":
		out = map[string]any{"login": "kindevai", "fullName": "Kindevai", "id": "1-1"}
	case r.URL.Path == "/api/agiles":
		out = page(s.agiles(), q.Get("$skip"), q.Get("$top"))
	case r.URL.Path == "/api/admin/projects":
		out = []map[string]any{{"id": "0-1", "shortName": s.Project, "name": s.Project, "archived": false}}
	case r.URL.Path == "/api/admin/projects/"+s.Project+"/customFields":
		out = s.projectFields()
	case r.Method == http.MethodGet && r.URL.Path == "/api/issues":
		found, why := s.search(q.Get("query"))
		if why != "" {
			fail(w, http.StatusBadRequest, "invalid_query", why)
			return
		}
		list := []map[string]any{}
		for _, i := range page(found, q.Get("$skip"), q.Get("$top")) {
			list = append(list, s.issue(i))
		}
		out = list
	case r.Method == http.MethodPost && r.URL.Path == "/api/issues":
		var n struct{ Summary, Description string }
		_ = json.NewDecoder(r.Body).Decode(&n)
		last := 0
		for id := range s.Issues {
			v, _ := strconv.Atoi(strings.TrimPrefix(id, s.Project+"-"))
			last = max(last, v)
		}
		i := &Issue{ID: s.Project + "-" + strconv.Itoa(last+1), Summary: n.Summary, Description: n.Description,
			Created: s.Now().UnixMilli(), Updated: s.Now().UnixMilli()}
		if len(s.States) > 0 {
			i.State = s.States[0].Name
		}
		s.Issues[i.ID] = i
		out = map[string]any{"idReadable": i.ID}
	case r.Method == http.MethodPost && r.URL.Path == "/api/commands":
		var why string
		if out, why = s.command(r); why != "" {
			fail(w, http.StatusBadRequest, "bad_request", why)
			return
		}
	case r.Method == http.MethodPost && r.URL.Path == "/api/commands/assist":
		var c struct{ Query string }
		_ = json.NewDecoder(r.Body).Decode(&c)
		_, why := s.parseCommand(c.Query)
		out = map[string]any{"commands": []map[string]any{{"error": why != "", "description": cmp.Or(why, c.Query)}}}
	case r.Method == http.MethodPost && len(parts) == 3 && parts[0] == "api" && parts[1] == "issues":
		i := s.Issues[parts[2]]
		if i == nil || i.Hidden {
			fail(w, http.StatusNotFound, "Not Found", "Entity with id "+parts[2]+" not found")
			return
		}
		if status, why := s.update(i, r); why != "" {
			fail(w, status, "bad_request", why)
			return
		}
		out = map[string]any{"id": "2-" + i.ID}
	case len(parts) >= 3 && parts[0] == "api" && parts[1] == "issues":
		i := s.Issues[parts[2]]
		if i == nil || i.Hidden {
			fail(w, http.StatusNotFound, "Not Found", "Entity with id "+parts[2]+" not found")
			return
		}
		switch {
		case len(parts) == 3:
			out = s.issue(i)
		case parts[3] == "comments" && r.Method == http.MethodPost:
			var c struct{ Text string }
			_ = json.NewDecoder(r.Body).Decode(&c)
			i.Comments = append(i.Comments, Comment{Author: User{"kindevai", "Kindevai"}, Text: c.Text, Created: s.Now().UnixMilli()})
			out = map[string]any{"id": "4-1"}
		case parts[3] == "comments":
			out = page(comments(i), q.Get("$skip"), q.Get("$top"))
		case parts[3] == "activities":
			out = page(slices.Clone(i.TagHistory), q.Get("$skip"), q.Get("$top"))
		}
	}
	if out == nil {
		fail(w, http.StatusNotFound, "Not Found", "")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(project(normal(out), parseFields(q.Get("fields"))))
}

func visibility(limited bool) map[string]any {
	if limited {
		return map[string]any{"$type": "LimitedVisibility"}
	}
	return map[string]any{"$type": "UnlimitedVisibility"}
}

func (s *Server) fieldType() string {
	return cmp.Or(s.FieldType, "StateIssueCustomField")
}

func (s *Server) issue(i *Issue) map[string]any {
	field := func(typ, name string, value any) map[string]any {
		return map[string]any{"$type": typ, "name": name, "value": value}
	}
	named := func(n string) any {
		if n == "" {
			return nil // an empty field: YouTrack sends null
		}
		return map[string]any{"$type": "EnumBundleElement", "name": n}
	}
	var person any
	if i.Assignee.Login != "" {
		person = map[string]any{"$type": "User", "login": i.Assignee.Login, "fullName": i.Assignee.Name, "name": i.Assignee.Name}
	}
	tags := []map[string]any{}
	for _, t := range i.Tags {
		tags = append(tags, map[string]any{"name": t})
	}
	files := []map[string]any{}
	for n, a := range i.Attachments {
		files = append(files, map[string]any{"id": fmt.Sprintf("8-%d", n), "name": a.Name, "mimeType": a.Mime, "size": a.Size,
			"url": "/api/files/8-" + strconv.Itoa(n) + "?sign=secret"})
	}
	links := []map[string]any{}
	for _, l := range i.Links {
		to := []map[string]any{}
		for _, id := range l.Issues {
			if x := s.Issues[id]; x != nil && !x.Hidden {
				to = append(to, map[string]any{"id": "2-" + id, "idReadable": id, "summary": x.Summary, "resolved": resolved(x), "visibility": visibility(x.Limited)})
			}
		}
		links = append(links, map[string]any{"direction": l.Direction, "issues": to,
			"linkType": map[string]any{"name": cmp.Or(l.Name, l.SourceToTarget), "sourceToTarget": l.SourceToTarget, "targetToSource": l.TargetToSource}})
	}
	prefix, _, _ := strings.Cut(i.ID, "-")
	return map[string]any{"id": "2-" + i.ID, "idReadable": i.ID, "summary": i.Summary, "description": i.Description, "created": i.Created,
		"updated": i.Updated, "resolved": resolved(i), "reporter": map[string]any{"login": "reporter", "fullName": "Reporter"},
		"project": map[string]any{"shortName": prefix}, "visibility": visibility(i.Limited), "tags": tags, "attachments": files,
		"links": links, "comments": comments(i), "commentsCount": len(i.Comments),
		"customFields": []map[string]any{
			field("SingleEnumIssueCustomField", "Priority", named(i.Priority)),
			s.stateFieldOf(named(i.State)),
			field("SingleUserIssueCustomField", "Assignee", person),
			field("SimpleIssueCustomField", "Story points", 3), // a scalar, as YouTrack sends numbers and dates
		}}
}

// stateFieldOf is the issue's state field with the values the project's field takes.
func (s *Server) stateFieldOf(value any) map[string]any {
	values := []map[string]any{}
	for _, v := range s.States {
		values = append(values, map[string]any{"name": v.Name, "localizedName": v.Localized})
	}
	return map[string]any{"$type": s.fieldType(), "name": s.Field, "value": value,
		"projectCustomField": map[string]any{"bundle": map[string]any{"values": values}}}
}

func resolved(i *Issue) any {
	if i.Resolved {
		return i.Updated
	}
	return nil
}

func comments(i *Issue) []map[string]any {
	out := []map[string]any{}
	for n, c := range i.Comments {
		out = append(out, map[string]any{"id": fmt.Sprintf("4-%d", n), "text": c.Text, "created": c.Created, "deleted": c.Deleted,
			"author": map[string]any{"login": c.Author.Login, "fullName": c.Author.Name}, "visibility": visibility(c.Limited)})
	}
	return out
}

func (s *Server) agiles() []map[string]any {
	out := []map[string]any{}
	for _, a := range s.Agiles {
		ps, cols := []map[string]any{}, []map[string]any{}
		for _, p := range a.Projects {
			ps = append(ps, map[string]any{"shortName": p})
		}
		for n, c := range a.Columns {
			cols = append(cols, map[string]any{"presentation": c.Name, "isResolved": c.Resolved, "ordinal": n, "wipLimit": nil,
				"fieldValues": []map[string]any{{"name": c.Name}}})
		}
		slices.Reverse(cols) // the order is in ordinal
		out = append(out, map[string]any{"name": a.Name, "projects": ps,
			"columnSettings": map[string]any{"field": map[string]any{"name": s.Field}, "columns": cols}})
	}
	return out
}

func (s *Server) projectFields() []map[string]any {
	values := []map[string]any{}
	for n, v := range s.States {
		values = append(values, map[string]any{"name": v.Name, "isResolved": v.Resolved, "ordinal": n, "archived": false})
	}
	return []map[string]any{
		{"$type": "EnumProjectCustomField", "field": map[string]any{"name": "Priority"}, "bundle": map[string]any{"values": []map[string]any{{"name": "Normal", "ordinal": 0}}}},
		{"$type": "StateProjectCustomField", "field": map[string]any{"name": s.Field}, "bundle": map[string]any{"values": values}},
		{"$type": "SimpleProjectCustomField", "field": map[string]any{"name": "Story points"}},
	}
}

var (
	termRE = regexp.MustCompile(`^(project|tag): \{([^{}]*)\}`)
	dateRE = regexp.MustCompile(`^updated: (\d{4}-\d{2}-\d{2}) \.\. (\d{4}-\d{2}-\d{2})`)
	sortRE = regexp.MustCompile(`^sort by: (updated|created) (asc|desc)$`)
)

// search answers a YouTrack query of the kind Kindevai sends; anything else is what YouTrack says to a query it cannot read.
func (s *Server) search(query string) ([]*Issue, string) {
	found := []*Issue{}
	for _, i := range s.Issues {
		if !i.Hidden {
			found = append(found, i)
		}
	}
	keep := func(ok func(*Issue) bool) {
		found = slices.DeleteFunc(found, func(i *Issue) bool { return !ok(i) })
	}
	by, desc := "updated", true
	for rest := strings.TrimSpace(query); rest != ""; rest = strings.TrimSpace(rest) {
		if m := termRE.FindStringSubmatch(rest); m != nil {
			rest = rest[len(m[0]):]
			switch {
			case m[1] == "project" && m[2] == s.Project:
				keep(func(i *Issue) bool { return strings.HasPrefix(i.ID, s.Project+"-") })
			case m[1] == "tag" && slices.Contains(s.Tags, m[2]):
				keep(func(i *Issue) bool { return slices.Contains(i.Tags, m[2]) })
			default:
				return nil, fmt.Sprintf("The value %q isn't used for the %s field.", m[2], m[1])
			}
			continue
		}
		// A quoted phrase: the text search of a marker (KIN-649); "project: {X}" is the braced spelling of it.
		if after, ok := strings.CutPrefix(rest, "project: {"+s.Project+"}"); ok {
			rest = after
			keep(func(i *Issue) bool { return strings.HasPrefix(i.ID, s.Project+"-") })
			continue
		}
		if phrase, after, ok := quoted(rest); ok {
			rest = after
			keep(func(i *Issue) bool { return strings.Contains(i.Description, phrase) })
			continue
		}
		if m := dateRE.FindStringSubmatch(rest); m != nil {
			rest = rest[len(m[0]):]
			from, _ := time.Parse(time.DateOnly, m[1])
			to, _ := time.Parse(time.DateOnly, m[2])
			keep(func(i *Issue) bool {
				return i.Updated >= from.UnixMilli() && i.Updated < to.AddDate(0, 0, 1).UnixMilli()
			})
			continue
		}
		if after, ok := strings.CutPrefix(rest, "#Unresolved"); ok {
			rest = after
			keep(func(i *Issue) bool { return !i.Resolved })
			continue
		}
		if m := sortRE.FindStringSubmatch(rest); m != nil {
			rest, by, desc = "", m[1], m[2] == "desc"
			continue
		}
		return nil, "Can't parse search query: " + rest
	}
	at := func(i *Issue) int64 {
		if by == "created" {
			return i.Created
		}
		return i.Updated
	}
	slices.SortFunc(found, func(a, b *Issue) int {
		d := at(a) - at(b)
		if d == 0 {
			d = int64(strings.Compare(a.ID, b.ID))
		}
		if desc {
			d = -d
		}
		return int(max(min(d, 1), -1))
	})
	return found, ""
}

func quoted(s string) (phrase, rest string, ok bool) {
	after, ok := strings.CutPrefix(s, `"`)
	if !ok {
		return "", s, false
	}
	return strings.Cut(after, `"`)
}

// command applies "State Fixed" to the issues. Like the real parser it takes no braces around a value: "State {Fixed}" is
// refused (KIN-641).
func (s *Server) command(r *http.Request) (any, string) {
	var c struct {
		Query  string
		Issues []struct {
			IDReadable string `json:"idReadable"`
		}
	}
	_ = json.NewDecoder(r.Body).Decode(&c)
	value, why := s.parseCommand(c.Query)
	if why != "" {
		return nil, why
	}
	for _, x := range c.Issues {
		i := s.Issues[x.IDReadable]
		if i == nil || i.Hidden {
			return nil, "Entity with id " + x.IDReadable + " not found"
		}
		if why := s.set(i, value); why != "" {
			return nil, why
		}
	}
	return map[string]any{"query": c.Query}, ""
}

// page cuts a list like YouTrack: 42 entries unless $top says otherwise.
func page[T any](all []T, skip, top string) []T {
	from, _ := strconv.Atoi(skip)
	n, err := strconv.Atoi(top)
	if err != nil {
		n = 42
	}
	from = min(from, len(all))
	return all[from:min(from+n, len(all))]
}

// fields is a parsed `fields` parameter.
type fields map[string]fields

func parseFields(s string) fields {
	out, _ := parseInto(s)
	return out
}

func parseInto(s string) (fields, string) {
	out := fields{}
	for s != "" {
		n := strings.IndexAny(s, ",()")
		if n < 0 {
			out[s] = nil
			return out, ""
		}
		name, sep := s[:n], s[n]
		s = s[n+1:]
		switch sep {
		case '(':
			var sub fields
			sub, s = parseInto(s)
			out[name] = sub
			s = strings.TrimPrefix(s, ",")
		case ')':
			if name != "" {
				out[name] = nil
			}
			return out, s
		default:
			if name != "" {
				out[name] = nil
			}
		}
	}
	return out, ""
}

// normal turns an answer into plain JSON values.
func normal(v any) any {
	b, _ := json.Marshal(v)
	var out any
	_ = json.Unmarshal(b, &out)
	return out
}

// project keeps the requested fields; like YouTrack, an object asked for without its fields has only its id and type.
func project(v any, f fields) any {
	switch x := v.(type) {
	case []any:
		for i := range x {
			x[i] = project(x[i], f)
		}
		return x
	case map[string]any:
		out := map[string]any{}
		for k, sub := range x {
			want, ok := f[k]
			if ok || k == "$type" || len(f) == 0 && k == "id" {
				out[k] = project(sub, want)
			}
		}
		return out
	}
	return v
}

// update is POST /api/issues/{id}: the state field set by name. A wrong $type is what YouTrack answers with a 500.
func (s *Server) update(i *Issue, r *http.Request) (int, string) {
	var body struct {
		Fields []struct {
			Type  string `json:"$type"`
			Name  string `json:"name"`
			Value struct {
				Name string `json:"name"`
			} `json:"value"`
		} `json:"customFields"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Fields) != 1 {
		return http.StatusBadRequest, "Cannot read the request"
	}
	f := body.Fields[0]
	if f.Name != s.Field || f.Type != s.fieldType() || f.Type == "StateMachineIssueCustomField" {
		return http.StatusInternalServerError, "cannot be cast to class"
	}
	if why := s.set(i, f.Value.Name); why != "" {
		return http.StatusBadRequest, why
	}
	return http.StatusOK, ""
}

// parseCommand reads "<field> <value>"; why is what YouTrack says to a command it cannot read.
func (s *Server) parseCommand(query string) (value, why string) {
	name, value, ok := strings.Cut(query, " ")
	if !ok || !strings.EqualFold(name, s.Field) {
		return "", "Command [" + query + "] is invalid"
	}
	if !slices.ContainsFunc(s.States, func(x State) bool { return x.Name == value }) {
		return "", "Expected " + name + ": " + value
	}
	return value, ""
}

// set gives the issue a state of the project, unless a workflow rule refuses.
func (s *Server) set(i *Issue, value string) string {
	n := slices.IndexFunc(s.States, func(x State) bool { return x.Name == value })
	if n < 0 {
		return "Expected " + s.Field + ": " + value
	}
	if s.Refuse != nil {
		if why := s.Refuse(i, value); why != "" {
			return why
		}
	}
	i.State, i.Resolved, i.Updated = value, s.States[n].Resolved, s.Now().UnixMilli()
	return ""
}
