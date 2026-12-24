package httpapi

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/workflow/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KIN-435: the server names the kind of the next message and stores one only as that kind; the message lands in the
// history of its kind, a second try with the same key gives it back whatever the task has become since.
func TestTalkAPI(t *testing.T) {
	t.Parallel()
	do, id, svc, later := discussionServer(t)
	repo := svc.Repo.(*sqlite.Repository)
	svc.Chats, svc.AgentNotes = repo, repo
	base := "/api/tasks/" + id
	var talk TalkView
	if c := do("owner", "GET", base+"/talk", "", &talk); c != http.StatusOK || talk.Kind != "plan" || talk.Messages == nil ||
		*talk.Messages != (TalkBudgetView{Used: 0, Max: 20}) || talk.MaxMessageChars != 4000 || talk.Hour.Max == 0 {
		t.Fatalf("owner %d %+v", c, talk)
	}
	if len(talk.Modes) != 2 || talk.Modes[0].Kind != "question" || talk.Modes[0].Because != "" || talk.Modes[1].Kind != "plan" ||
		talk.Modes[1].Because != "" || talk.Modes[1].Messages == nil {
		t.Fatalf("the owner chooses from %+v", talk.Modes)
	}
	talk = TalkView{}
	if c := do("member", "GET", base+"/talk", "", &talk); c != http.StatusOK || talk.Kind != "question" || talk.Messages != nil ||
		len(talk.Modes) != 2 || talk.Modes[1].Because != "no_right" {
		t.Fatalf("member %d %+v", c, talk)
	}
	if c := do("outsider", "GET", base+"/talk", "", nil); c != http.StatusNotFound {
		t.Fatalf("outsider reads %d", c)
	}
	say := base + "/talk/messages"
	if c := do("outsider", "POST", say, `{"as":"question","text":"hi"}`, nil); c != http.StatusNotFound {
		t.Fatalf("outsider writes %d", c)
	}
	if c := do("owner", "POST", say, `{"as":"approve","text":"hi"}`, nil); c != http.StatusUnprocessableEntity {
		t.Fatalf("a made-up kind %d", c)
	}
	var moved TalkMovedBody
	for _, as := range []string{"plan", "note", "interrupt"} { // KIN-422: who may only ask, only asks
		if c := do("member", "POST", say, `{"as":"`+as+`","text":"Drop the tests"}`, &moved); c != http.StatusConflict || moved.Error != "talk_moved" || moved.Now != "question" {
			t.Fatalf("a member as %s %d %+v", as, c, moved)
		}
	}
	var said, again SaidView
	body := `{"as":"plan","text":"Split step a","requestKey":"draft-0001"}`
	if c := do("owner", "POST", say, body, &said); c != http.StatusAccepted || said.Kind != "plan" || said.Plan == nil || said.Plan.Status != "PENDING" ||
		said.Question != nil || said.Note != nil {
		t.Fatalf("about the plan %d %+v", c, said)
	}
	var th ThreadView
	if c := do("owner", "GET", base+"/discussion", "", &th); c != http.StatusOK || len(th.Messages) != 1 || th.Messages[0].ID != said.Plan.ID || th.Earlier {
		t.Fatalf("the plan discussion has it %d %+v", c, th)
	}
	// One answer at a time, in the words of the plan discussion.
	var le LimitErrorBody
	if c := do("owner", "POST", say, `{"as":"plan","text":"And b"}`, &le); c != http.StatusTooManyRequests || le.Code != domain.LimitAnswerInFlight {
		t.Fatalf("in flight %d %+v", c, le)
	}
	// The task ends; the first try's answer was lost.
	later(time.Minute)
	if _, err := svc.CancelTask(t.Context(), id, "enough"); err != nil {
		t.Fatal(err)
	}
	if c := do("owner", "POST", say, body, &again); c != http.StatusOK || again.Kind != "plan" || again.Plan.ID != said.Plan.ID {
		t.Fatalf("the same key %d %+v", c, again)
	}
	// The former endpoint with the same draft's key stores no second message.
	var used struct{ Error string }
	if c := do("owner", "POST", base+"/chat/messages", `{"text":"Split step a","requestKey":"draft-0001"}`, &used); c != http.StatusConflict || used.Error != "request_key_used" {
		t.Fatalf("the key of a plan message as a question %d %+v", c, used)
	}
	if c := do("owner", "POST", say, `{"as":"plan","text":"And c"}`, &moved); c != http.StatusConflict || moved.Now != "question" {
		t.Fatalf("a task that ended %d %+v", c, moved)
	}
	var asked SaidView
	if c := do("owner", "POST", say, `{"as":"question","text":"What was done?"}`, &asked); c != http.StatusAccepted || asked.Question == nil ||
		asked.Question.Message.Turn == nil {
		t.Fatalf("a question %d %+v", c, asked)
	}
	if c := do("owner", "POST", say, `{"as":"question","text":"See this","attachments":["a1"]}`, nil); c != http.StatusUnprocessableEntity {
		t.Fatalf("files with a question %d", c)
	}
}

// KIN-435: a history longer than one response says so, and more of it is there for who asks.
func TestTalkHistoriesSayThereIsMore(t *testing.T) {
	t.Parallel()
	do, id, svc, _ := discussionServer(t)
	repo := svc.Repo.(*sqlite.Repository)
	svc.Chats = repo
	ctx := t.Context()
	at := time.Now().UTC().Add(-time.Hour)
	for i := range 205 {
		when := at.Add(time.Duration(i) * time.Second)
		if err := repo.CreateChatMessage(ctx, domain.ChatMessage{ID: fmt.Sprintf("q%03d", i), TaskID: id, Role: domain.RoleUser, Author: "owner",
			Text: "?", CreatedAt: when}); err != nil {
			t.Fatal(err)
		}
		m := domain.DiscussionMessage{ID: fmt.Sprintf("m%03d", i), TaskID: id, Role: domain.RoleUser, Author: "owner", PlanRevision: 1, Text: "!",
			Status: domain.MessageAnswered, SentAt: when, CreatedAt: when, UpdatedAt: when}
		if err := repo.CreateMessage(ctx, &m); err != nil {
			t.Fatal(err)
		}
	}
	for path, first := range map[string]string{"/chat": "q", "/discussion": "m"} {
		var got struct {
			Messages []struct{ ID string }
			Earlier  bool
		}
		if c := do("owner", "GET", "/api/tasks/"+id+path, "", &got); c != http.StatusOK || len(got.Messages) != 200 || !got.Earlier || got.Messages[0].ID != first+"005" {
			t.Fatalf("%s %d %d %v", path, c, len(got.Messages), got.Earlier)
		}
		if c := do("owner", "GET", "/api/tasks/"+id+path+"?before="+first+"005", "", &got); c != http.StatusOK || len(got.Messages) != 5 || got.Earlier ||
			got.Messages[0].ID != first+"000" || got.Messages[4].ID != first+"004" {
			t.Fatalf("%s the page before: %d %+v %v", path, c, got.Messages, got.Earlier)
		}
		if c := do("owner", "GET", "/api/tasks/"+id+path+"?before="+first+"203", "", &got); c != http.StatusOK || len(got.Messages) != 200 || !got.Earlier {
			t.Fatalf("%s a full page: %d %d %v", path, c, len(got.Messages), got.Earlier)
		}
		if c := do("owner", "GET", "/api/tasks/"+id+path+"?before=of-another-task", "", nil); c != http.StatusNotFound {
			t.Fatalf("%s an unknown message: %d", path, c)
		}
	}
}
