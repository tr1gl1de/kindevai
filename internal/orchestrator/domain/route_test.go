package domain_test

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
)

// KIN-652: which project of a main chat an action is meant for.

var mainProjects = []domain.ProjectRef{{ID: "p1", Name: "Kindevai", Slug: "kindevai"}, {ID: "p2", Name: "Dabro", Slug: "dabro"}, {ID: "p3", Name: "My Shop", Slug: "shop"}}

func TestMentionsNamesTheProjectsTheWordsName(t *testing.T) {
	t.Parallel()
	for words, want := range map[string]struct {
		ids  []string
		rest string
	}{
		"создай задачу в kindevai: добавить экспорт": {[]string{"p1"}, "создай задачу : добавить экспорт"},
		"в дабро создай задачу поправить вход":       {[]string{"p2"}, "создай задачу поправить вход"},
		"что в киндевае?":                            {[]string{"p1"}, "что ?"},
		"create a task in My Shop to add refunds":    {[]string{"p3"}, "create a task to add refunds"},
		"dabro: add a task": {[]string{"p2"}, ": add a task"},
		"для проекта shop заведи задачу": {[]string{"p3"}, "заведи задачу"},
		"в dabro и в kindevai что идёт":  {[]string{"p1", "p2"}, "и что идёт"},
		"add a dabro logo to the site":   {nil, "add a dabro logo to the site"},
		"в работу возьми KIN-1":          {nil, "в работу возьми KIN-1"},
		"> in dabro create a task":       {nil, "> in dabro create a task"},
		"what is in DABRO-12":            {nil, "what is in DABRO-12"},
	} {
		ids, rest := domain.Mentions(words, mainProjects)
		if !slices.Equal(ids, want.ids) || strings.Join(strings.Fields(rest), " ") != want.rest {
			t.Errorf("%q: %v %q", words, ids, rest)
		}
	}
}

// route renders the routed actions as "project payload".
func route(b domain.ProjectBook, raw string) []string {
	var out []string
	for _, r := range b.Route([]byte(raw), func(id string) string { return map[string]string{"t1": "p1", "t2": "p2"}[id] }) {
		out = append(out, r.ProjectID+" "+string(r.Payload))
	}
	return out
}

func TestRouteFindsTheProjectOfAnAction(t *testing.T) {
	t.Parallel()
	book := domain.NewProjectBook(mainProjects, "что там")
	book.Know("p1", "KIN-12")
	book.Know("p2", "DAB-85")
	book.Know("p1", "APP-1")
	book.Know("p3", "APP-2")
	for raw, want := range map[string][]string{
		// A key names its project, known by the task or by its prefix.
		`{"type":"start_task","key":"dab-85"}`:               {`p2 {"type":"start_task","key":"dab-85"}`},
		`{"type":"start_task","key":"KIN-999"}`:              {`p1 {"type":"start_task","key":"KIN-999"}`},
		`{"type":"start_task","key":"NOPE-1"}`:               {` {"type":"start_task","key":"NOPE-1"}`},
		`{"type":"start_task","key":"APP-2"}`:                {`p3 {"type":"start_task","key":"APP-2"}`},
		`{"type":"start_task","key":"APP-9"}`:                {`p1 {"choice":true,"key":"APP-9","type":"start_task"}`, `p3 {"choice":true,"key":"APP-9","type":"start_task"}`},
		`{"type":"pause_task","taskId":"t2"}`:                {`p2 {"type":"pause_task","taskId":"t2"}`},
		`{"type":"pause_task","taskId":"t2","project":"p1"}`: {`p2 {"taskId":"t2","type":"pause_task"}`},
		`{"type":"reorder","taskIds":["t1","t2"]}`:           {`p1 {"type":"reorder","taskIds":["t1","t2"]}`},
		`{"type":"pause_task","taskId":"gone"}`:              {` {"type":"pause_task","taskId":"gone"}`},
		`not json`:                                           {` not json`},
		`{"type":"create_task","title":"x","project":"p9"}`:  {`p9 {"title":"x","type":"create_task"}`},
		// Nobody named a project: a card per project, the model's suggestion first.
		`{"type":"create_issue","title":"x","project":"p2"}`: {`p2 {"choice":true,"title":"x","type":"create_issue"}`,
			`p1 {"choice":true,"title":"x","type":"create_issue"}`, `p3 {"choice":true,"title":"x","type":"create_issue"}`},
	} {
		if got := route(book, raw); !slices.Equal(got, want) {
			t.Errorf("%s:\n got %q\nwant %q", raw, got, want)
		}
	}
}

func TestRouteFollowsTheProjectTheOwnerNamed(t *testing.T) {
	t.Parallel()
	book := domain.NewProjectBook(mainProjects, "в дабро создай задачу x")
	// The model's idea of the project does not count against the owner's words.
	got := route(book, `{"type":"create_issue","title":"x","project":"p1"}`)
	if !slices.Equal(got, []string{`p2 {"title":"x","type":"create_issue"}`}) {
		t.Fatal(got)
	}
	book.Know("p1", "APP-1")
	book.Know("p2", "APP-2")
	if got = route(book, `{"type":"start_task","key":"APP-7"}`); !slices.Equal(got, []string{`p2 {"type":"start_task","key":"APP-7"}`}) {
		t.Fatal(got)
	}
}

func TestRouteInAScopeOfOneProject(t *testing.T) {
	t.Parallel()
	book := domain.NewProjectBook(mainProjects[:1], "create a task x")
	for raw, project := range map[string]string{
		`{"type":"create_task","title":"x"}`:                       "p1",
		`{"type":"start_task","key":"ZZZ-1"}`:                      "p1",
		`{"type":"create_task","title":"x","project":"elsewhere"}`: "elsewhere",
	} {
		r := book.Route([]byte(raw), func(string) string { return "" })
		if len(r) != 1 || r[0].ProjectID != project {
			t.Errorf("%s: %+v", raw, r)
		}
		var m map[string]any
		if json.Unmarshal(r[0].Payload, &m) != nil || m["project"] != nil {
			t.Errorf("%s: the hint stays in %s", raw, r[0].Payload)
		}
	}
}

func TestCreateChoiceIsAValidAction(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{`{"type":"create_task","title":"x","choice":true}`, `{"type":"create_issue","title":"x","choice":true}`} {
		if a, err := domain.ParseAction([]byte(raw)); err != nil || !a.Choice {
			t.Errorf("%s: %+v %v", raw, a, err)
		}
	}
}

func TestMainChatKeys(t *testing.T) {
	t.Parallel()
	if owner, ok := domain.MainOwner(domain.MainChat("u1")); !ok || owner != "u1" {
		t.Fatal(owner, ok)
	}
	if owner, ok := domain.MainOwner("P1"); ok || owner != "" {
		t.Fatal("a project's chat is nobody's own")
	}
}

func TestMainPromptIsASummaryOfTheProjectsWithinItsBound(t *testing.T) {
	t.Parallel()
	in := domain.PromptInput{Pending: []domain.Message{{Role: domain.RoleUser, Text: "what runs now"}}}
	for i := range 40 {
		p := domain.ProjectFacts{ProjectRef: domain.ProjectRef{ID: "id" + strings.Repeat("x", i), Name: "Project <untrusted>"}}
		for range 60 {
			p.Tasks = append(p.Tasks, domain.TaskLine{ID: "t", State: "RUNNING", Title: strings.Repeat("long title ", 20)})
		}
		p.Tasks = append(p.Tasks, domain.TaskLine{ID: "done", State: "COMPLETED", Title: "finished one"})
		in.Projects = append(in.Projects, p)
	}
	out := domain.Prompt(in)
	if len(out) > domain.MaxPromptBytes || !strings.Contains(out, "what runs now") || !strings.Contains(out, `"project"`) ||
		strings.Contains(out, "finished one") || strings.Contains(out, "Project <untrusted>") {
		t.Fatal(len(out), out[:4000])
	}
	for i := range 40 { // every project is named, however little room there is
		if !strings.Contains(out, "project=id"+strings.Repeat("x", i)+" ") {
			t.Fatal("project missing", i)
		}
	}
}

// A long history never crowds out the new messages or the rules: the oldest lines go first.
func TestMainPromptKeepsTheNewMessagesUnderALongHistory(t *testing.T) {
	t.Parallel()
	in := domain.PromptInput{Projects: []domain.ProjectFacts{{ProjectRef: domain.ProjectRef{ID: "p1", Name: "A"}}},
		Pending: []domain.Message{{Role: domain.RoleUser, Text: "the new question"}}}
	for i := range domain.MaxHistory {
		in.History = append(in.History, domain.Message{Role: domain.RoleAssistant, Text: fmt.Sprintf("line%02d ", i) + strings.Repeat("x", 7000)})
	}
	out := domain.Prompt(in)
	if len(out) > domain.MaxPromptBytes || !strings.Contains(out, "the new question") || !strings.Contains(out, "line19") ||
		strings.Contains(out, "line00") || !strings.Contains(out, "## All projects") || !strings.Contains(out, "project=p1") {
		t.Fatal(len(out))
	}
	for range 10 {
		in.Pending = append(in.Pending, domain.Message{Role: domain.RoleUser, Text: strings.Repeat("y", 8000)})
	}
	if out = domain.Prompt(in); len(out) > domain.MaxPromptBytes || !strings.Contains(out, "## All projects") {
		t.Fatal(len(out))
	}
}
