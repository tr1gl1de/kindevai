package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/youtrack/youtracktest"
	"github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
)

type fakeArticles struct {
	asked []string
	byID  map[string]domain.Article
}

func (f *fakeArticles) Article(_ context.Context, _ string, _ domain.Secret, id string) (domain.Article, error) {
	f.asked = append(f.asked, id)
	a, ok := f.byID[id]
	if !ok {
		return a, domain.ErrIssueNotFound
	}
	return a, nil
}

type readsEnv struct {
	*viewEnv
	reads    *app.TaskReads
	articles *app.ArticleReads
	source   *fakeArticles
}

// newReadsEnv has a strict YouTrack project SHOP linked to p1; while a call waits, the outbox is delivered.
func newReadsEnv(t *testing.T) *readsEnv {
	t.Helper()
	e := &readsEnv{viewEnv: newViewEnv(t), source: &fakeArticles{byID: map[string]domain.Article{}}}
	e.articles = &app.ArticleReads{Integrations: e.svc, Source: e.source}
	e.reads = &app.TaskReads{Integrations: e.svc, Viewers: e.boards.Viewers, Wait: time.Second,
		YouTrack: &app.YouTrackTasks{Boards: e.boards, Articles: e.articles}}
	e.reads.YouTrack.(*app.YouTrackTasks).Pause = func(ctx context.Context) error {
		e.deliver(t)
		for _, m := range e.out.take(app.TopicYouTrackArticle) {
			if err := e.articles.HandleArticle(ctx, messaging.Delivery{Topic: m.Topic, Key: m.Key, Payload: m.Payload, Attempt: 1}); err != nil {
				t.Fatal(err)
			}
		}
		return nil
	}
	e.yt.Do(func(s *youtracktest.Server) { s.States = ytStates("Open", "In Progress", "Done") })
	return e
}

func secretText() string { return "token: ghp_" + strings.Repeat("a1B2", 9) }

func TestTaskReadGivesTheIssueWithItsCommentsAndLinks(t *testing.T) {
	t.Parallel()
	e := newReadsEnv(t)
	e.yt.Add(
		youtracktest.Issue{ID: "SHOP-1", Summary: "Pay by card", State: "Open", Priority: "Major", Updated: 2,
			Description: "Do it\u200b.\n" + secretText(),
			Comments:    []youtracktest.Comment{{Text: "public " + secretText()}, {Text: "only for some", Limited: true}},
			Links:       []youtracktest.Link{{SourceToTarget: "depends on", Direction: "OUTWARD", Issues: []string{"SHOP-2", "OTHER-9"}}}},
		youtracktest.Issue{ID: "SHOP-2", Summary: "Gateway", State: "Open", Updated: 1},
		youtracktest.Issue{ID: "OTHER-9", Summary: "Another project's title", State: "Open", Updated: 1},
	)
	e.cycle(t)
	for name, who := range map[string]struct {
		p        auth.Principal
		comments int
	}{"owner": {owner, 2}, "member": {bob, 1}} {
		v, err := e.reads.Task(t.Context(), who.p, "p1", "shop-1")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if v.Reading || v.Key != "SHOP-1" || v.Title != "Pay by card" || v.Stage != "Open" || v.Priority != "Major" || len(v.Comments) != who.comments {
			t.Fatalf("%s: %+v", name, v)
		}
		out, _ := json.Marshal(v)
		if s := string(out); strings.Contains(s, "ghp_") || strings.Contains(s, "\u200b") || strings.Contains(s, "Another project's title") {
			t.Fatalf("%s: unsafe text in %s", name, s)
		}
		if len(v.Links) != 2 || v.Links[0].Title != "Gateway" || v.Links[1].Title != "" || v.Notice != app.UntrustedNotice {
			t.Fatalf("%s: links %+v %q", name, v.Links, v.Notice)
		}
	}
}

func TestTaskReadBoundsTexts(t *testing.T) {
	t.Parallel()
	e := newReadsEnv(t)
	long := strings.Repeat("я", app.MaxAgentDescription)
	comments := make([]youtracktest.Comment, app.MaxAgentComments+5)
	for i := range comments {
		comments[i] = youtracktest.Comment{Text: long}
	}
	e.yt.Add(youtracktest.Issue{ID: "SHOP-1", Summary: "x", State: "Open", Updated: 1, Description: long, Comments: comments})
	e.cycle(t)
	v, err := e.reads.Task(t.Context(), owner, "p1", "SHOP-1")
	if err != nil {
		t.Fatal(err)
	}
	total := 0
	for _, c := range v.Comments {
		total += len(c.Text)
	}
	if !v.DescriptionCut || len(v.Description) > app.MaxAgentDescription || total > app.MaxAgentCommentsText || v.CommentsOmitted+len(v.Comments) != len(comments) {
		t.Fatalf("description %d, %d comments of %d bytes, %d omitted", len(v.Description), len(v.Comments), total, v.CommentsOmitted)
	}
}

func TestTaskReadRefusesOtherProjectsAndOutsiders(t *testing.T) {
	t.Parallel()
	e := newReadsEnv(t)
	e.yt.Add(youtracktest.Issue{ID: "SHOP-1", Summary: "x", State: "Open", Updated: 1},
		youtracktest.Issue{ID: "SHOP-5", Summary: "secret", State: "Open", Updated: 1, Limited: true})
	e.cycle(t)
	for name, c := range map[string]struct {
		who  auth.Principal
		key  string
		want error
	}{
		"another project's key": {owner, "OTHER-1", domain.ErrOtherProject},
		"not a key":             {owner, "../users/me", domain.ErrIssueNotFound},
		"restricted":            {bob, "SHOP-5", domain.ErrIssueNotFound},
		"unknown":               {bob, "SHOP-77", domain.ErrIssueNotFound},
		"outsider":              {auth.Principal{UserID: "eve"}, "SHOP-1", domain.ErrNotFound},
		"outsider, other key":   {auth.Principal{UserID: "eve"}, "OTHER-1", domain.ErrNotFound},
	} {
		if _, err := e.reads.Task(t.Context(), c.who, "p1", c.key); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	e.reads.Allow = func(string) bool { return false }
	if _, err := e.reads.Task(t.Context(), owner, "p1", "SHOP-1"); !errors.Is(err, app.ErrReadsLimited) {
		t.Fatalf("rate limit: %v", err)
	}
}

func TestTaskReadOfAMovedIssueIsAnotherProject(t *testing.T) {
	t.Parallel()
	e := newReadsEnv(t)
	e.yt.Add(youtracktest.Issue{ID: "SHOP-1", Summary: "x", State: "Open", Updated: 1})
	e.cycle(t)
	e.yt.Do(func(s *youtracktest.Server) { s.Issues["SHOP-1"].ID = "OTHER-4" })
	if v, err := e.reads.Task(t.Context(), owner, "p1", "SHOP-1"); !errors.Is(err, domain.ErrOtherProject) {
		t.Fatalf("%+v %v", v, err)
	}
}

func TestTaskReadSaysItIsStillReading(t *testing.T) {
	t.Parallel()
	e := newReadsEnv(t)
	e.yt.Add(youtracktest.Issue{ID: "SHOP-1", Summary: "x", State: "Open", Updated: 1})
	e.cycle(t)
	e.reads.Wait = 300 * time.Millisecond
	e.reads.YouTrack.(*app.YouTrackTasks).Pause = nil // nothing delivers the outbox
	before := e.yt.Seen("/api/issues/SHOP-1")
	v, err := e.reads.Task(t.Context(), owner, "p1", "SHOP-1")
	if err != nil || !v.Reading || v.Title != "x" || v.Description != "" {
		t.Fatalf("%+v %v", v, err)
	}
	if e.yt.Seen("/api/issues/SHOP-1") != before {
		t.Fatal("YouTrack was called outside the outbox")
	}
}

func TestTaskListSearchesAndFiltersByStage(t *testing.T) {
	t.Parallel()
	e := newReadsEnv(t)
	e.yt.Add(
		youtracktest.Issue{ID: "SHOP-1", Summary: "Pay by card", State: "Open", Updated: 1},
		youtracktest.Issue{ID: "SHOP-2", Summary: "Pay by cash", State: "In Progress", Updated: 2},
		youtracktest.Issue{ID: "SHOP-3", Summary: "Delivery", State: "Open", Updated: 3},
		youtracktest.Issue{ID: "SHOP-5", Summary: "Pay secretly", State: "Open", Updated: 5, Limited: true},
	)
	e.cycle(t)
	keys := func(q app.TaskQuery) string {
		t.Helper()
		v, err := e.reads.List(t.Context(), bob, "p1", q)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, x := range v.Tasks {
			out = append(out, x.Key)
		}
		if v.Total != len(out) || len(v.Stages) != 2 {
			t.Fatalf("%+v", v)
		}
		return strings.Join(out, " ")
	}
	for name, c := range map[string]struct {
		q    app.TaskQuery
		want string
	}{
		"search": {app.TaskQuery{Query: "pay"}, "SHOP-2 SHOP-1"}, "stage, any case": {app.TaskQuery{Stage: "open"}, "SHOP-3 SHOP-1"},
		"both": {app.TaskQuery{Query: "pay", Stage: "Open"}, "SHOP-1"}, "no such stage": {app.TaskQuery{Stage: "Nope"}, ""},
	} {
		if got := keys(c.q); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	if _, err := e.reads.List(t.Context(), auth.Principal{UserID: "eve"}, "p1", app.TaskQuery{}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal(err)
	}
}

func TestArticleReadIsBoundToTheProject(t *testing.T) {
	t.Parallel()
	e := newReadsEnv(t)
	e.cycle(t)
	e.source.byID["SHOP-A-1"] = domain.Article{ID: "SHOP-A-1", Title: "Payments", Content: "how " + secretText()}
	e.source.byID["SHOP-A-2"] = domain.Article{ID: "SHOP-A-2", Title: "Keys", Content: "x", Restricted: true}
	e.source.byID["SHOP-A-3"] = domain.Article{ID: "SHOP-A-3", Title: "Moved", Content: "x", Moved: true}
	v, err := e.reads.Article(t.Context(), bob, "p1", "SHOP-A-1")
	if err != nil || v.Title != "Payments" || v.Reading || strings.Contains(v.Content, "ghp_") || v.Notice != app.UntrustedNotice {
		t.Fatalf("%+v %v", v, err)
	}
	for id, want := range map[string]error{"OTHER-A-1": domain.ErrOtherProject, "SHOP-A-2": domain.ErrIssueNotFound,
		"SHOP-A-3": domain.ErrOtherProject, "SHOP-A-9": domain.ErrIssueNotFound, "SHOP-1": domain.ErrIssueNotFound} {
		if _, err := e.reads.Article(t.Context(), bob, "p1", id); !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", id, err, want)
		}
	}
	if v, err := e.reads.Article(t.Context(), owner, "p1", "SHOP-A-2"); err != nil || v.Title != "Keys" {
		t.Fatalf("the Owner: %+v %v", v, err)
	}
	for _, id := range e.source.asked {
		if !strings.HasPrefix(id, "SHOP-A-") {
			t.Fatalf("asked YouTrack for %s", id)
		}
	}
}

func TestTaskOperationsAreReadsWithSchemas(t *testing.T) {
	t.Parallel()
	e := newReadsEnv(t)
	e.yt.Add(youtracktest.Issue{ID: "SHOP-1", Summary: "Pay by card", State: "Open", Updated: 1})
	e.cycle(t)
	ops := e.reads.Operations()
	var names []string
	for _, o := range ops {
		names = append(names, o.Name)
		var schema struct {
			Type     string   `json:"type"`
			Required []string `json:"required"`
		}
		if err := json.Unmarshal(o.Schema, &schema); err != nil || schema.Type != "object" || schema.Required[0] != "projectId" || o.Action || o.Description == "" || o.Permission == "" {
			t.Fatalf("%s: %+v %v", o.Name, schema, err)
		}
	}
	if got := strings.Join(names, " "); got != "tracker_task tracker_search tracker_list tracker_article" {
		t.Fatal(got)
	}
	out, err := ops[0].Handle(t.Context(), owner, json.RawMessage(`{"projectId":"p1","key":"SHOP-1"}`))
	if v, ok := out.(app.TaskView); err != nil || !ok || v.Title != "Pay by card" {
		t.Fatalf("%+v %v", out, err)
	}
	for _, bad := range []string{``, `{`, `{"key":"SHOP-1"}`, `{"projectId":"p1","key":"SHOP-1","extra":1}`} {
		if _, err := ops[0].Handle(t.Context(), owner, json.RawMessage(bad)); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
