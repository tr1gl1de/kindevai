package app_test

import (
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/orchestrator/app"
	"github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
)

// KIN-702: what an external agent writes over MCP never changes anything without a person's tap.

// ask is the external agent's message, with the token of the owner. Without the mark the catalogue puts before it: the
// mark's colon alone would keep the gate from reading the words, and the rule must not rest on that.
func (f *fixture) ask(t *testing.T, text string) {
	t.Helper()
	if _, _, err := f.runs.Svc.PostFromMCP(t.Context(), owner, "p1", text, ""); err != nil {
		t.Fatal(err)
	}
	if err := f.runs.Kick(t.Context(), owner, "p1"); err != nil {
		t.Fatal(err)
	}
}

// Each of these runs at once when the person writes it (the control), and is a card when an external agent does.
var external = []struct{ words, payload, tool, args string }{
	{"stop KIN-9", `{"type":"pause_task","taskId":"t1"}`, "stop_task", `{"taskId":"t1"}`},
	{"continue KIN-9", `{"type":"resume_task","taskId":"t1"}`, "continue_task", `{"taskId":"t1"}`},
	{"raise KIN-9", `{"type":"reorder","taskIds":["t1"]}`, "raise_task", `{"taskId":"t1"}`},
	{"KIN-9 проверь миграции", `{"type":"note_task","taskId":"t1","text":"проверь миграции"}`, "send_message", `{"taskId":"t1","text":"проверь миграции"}`},
	{"создай задачу починить логин", `{"type":"create_task","title":"починить логин"}`, "create_task", `{"projectId":"p1","title":"починить логин"}`},
	{"создай задачу починить логин и запусти", `{"type":"create_issue","title":"починить логин","start":true}`, "tracker_create", `{"projectId":"p1","title":"починить логин"}`},
	{"запусти KIN-9", `{"type":"start_task","key":"KIN-9"}`, "start_task", `{"projectId":"p1","key":"KIN-9"}`},
	{"KIN-9 проверь миграции", `{"type":"comment_issue","key":"KIN-9","text":"проверь миграции"}`, "tracker_comment", `{"projectId":"p1","key":"KIN-9","text":"проверь миграции"}`},
	{"KIN-9 в Review", `{"type":"set_stage","key":"KIN-9","stage":"Review"}`, "tracker_set_stage", `{"projectId":"p1","key":"KIN-9","stage":"Review"}`},
}

func TestExternalAgentsWordsRunNoChange(t *testing.T) {
	t.Parallel()
	for _, c := range external {
		for _, way := range []string{"answer", "tool"} {
			for _, from := range []string{"person", "agent"} {
				t.Run(c.tool+"/"+way+"/"+from, func(t *testing.T) {
					t.Parallel()
					f := newRuns(t)
					f.runs.Svc.Tasks = tasks{"t1": "p1", "t2": "p1"}
					say := f.say
					if from == "agent" {
						say = f.ask
					}
					say(t, c.words)
					if way == "answer" {
						f.answer(t, `{"reply":"ok","actions":[`+c.payload+`]}`)
					} else {
						f.write(t, f.token(t), c.tool, c.args)
					}
					f.runs.Wait()
					if from == "person" {
						if len(f.ex.got) == 0 {
							t.Fatalf("the control did not run: %v", f.statuses())
						}
						return
					}
					if len(f.ex.got) != 0 || f.statuses()[domain.StatusPending] != 1 || len(f.repo.acts) != 1 {
						t.Fatalf("executed %+v, statuses %v", f.ex.got, f.statuses())
					}
				})
			}
		}
	}
}

// The origin is stored with the message: a retry and a restarted process hold the actions as well.
func TestExternalOriginOutlivesRetryAndRestart(t *testing.T) {
	t.Parallel()
	f := newRuns(t)
	f.runs.Svc.Tasks = tasks{"t1": "p1"}
	f.ask(t, "stop KIN-9")
	f.fail(t, 1)
	restarted := &app.Runs{Svc: f.runs.Svc, Placer: f.pl, Brief: brief{}, Actors: resolver{owner.UserID: owner}, NewFence: f.runs.NewFence}
	f.runs = restarted
	if err := restarted.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.answer(t, `{"reply":"ok","actions":[`+act("pause_task", "t1")+`]}`)
	if len(f.ex.got) != 0 || f.statuses()[domain.StatusPending] != 1 {
		t.Fatalf("executed %+v, statuses %v", f.ex.got, f.statuses())
	}
}

// The person and the agent that holds their token are answered by separate runs: the agent does not get the say of the
// person's words, and the person's own request needs no card because an agent wrote before it.
func TestPersonAndExternalAgentAreAnsweredSeparately(t *testing.T) {
	t.Parallel()
	f := newRuns(t)
	f.runs.Svc.Tasks = tasks{"t1": "p1", "t2": "p1"}
	f.ask(t, "what is new?")
	f.say(t, "stop KIN-9")
	f.ask(t, "and stop KIN-9 too")
	pause := `{"reply":"ok","actions":[` + act("pause_task", "t1") + `]}`
	f.answer(t, pause)
	if len(f.ex.got) != 0 {
		t.Fatalf("the agent's run used the person's words: %+v", f.ex.got)
	}
	f.answer(t, pause)
	if len(f.ex.got) != 1 {
		t.Fatalf("the person's own request was held: %v", f.statuses())
	}
	f.answer(t, pause)
	if len(f.ex.got) != 1 || f.statuses()[domain.StatusPending] != 2 {
		t.Fatalf("executed %+v, statuses %v", f.ex.got, f.statuses())
	}
	f.wantAsked(t, "[what is new? stop KIN-9 and stop KIN-9 too]")
	for i, external := range []bool{true, false, true} {
		if got := strings.Contains(f.pl.reqs[i].Prompt, "written by an external agent"); got != external {
			t.Errorf("run %d told of an external agent: %v", i, got)
		}
	}
	if !strings.Contains(f.pl.reqs[1].Prompt, "[external agent] what is new?") {
		t.Errorf("history: %s", f.pl.reqs[1].Prompt)
	}
}

// What nobody could answer for the agent is not taken up by the person's next message, nor lost with it.
func TestFailedExternalMessageStaysTheAgents(t *testing.T) {
	t.Parallel()
	f := newRuns(t)
	f.runs.Svc.Tasks = tasks{"t1": "p1"}
	f.ask(t, "a1")
	f.fail(t, app.MaxAttempts)
	f.say(t, "stop KIN-9")
	f.answer(t, `{"reply":"ok","actions":[`+act("pause_task", "t1")+`]}`)
	if len(f.ex.got) != 1 {
		t.Fatalf("held: %v", f.statuses())
	}
	f.ask(t, "a2")
	f.wantAsked(t, "[a1 a1 a1 stop KIN-9 a1+a2]")
}

// A person's confirmation runs the card with that person's rights.
func TestConfirmedCardOfAnExternalAgentRuns(t *testing.T) {
	t.Parallel()
	f := newRuns(t)
	f.runs.Svc.Tasks = tasks{"t1": "p1"}
	f.ask(t, "stop KIN-9")
	f.answer(t, `{"reply":"ok","actions":[`+act("pause_task", "t1")+`]}`)
	card := f.repo.acts[0]
	if _, err := f.runs.Svc.Confirm(t.Context(), owner, "p1", card.ID, app.Seen{PayloadHash: card.PayloadHash}); err != nil || len(f.ex.got) != 1 {
		t.Fatalf("%v, executed %+v", err, f.ex.got)
	}
}

func TestMainChatTakesNoExternalMessages(t *testing.T) {
	t.Parallel()
	f := newRuns(t)
	f.runs.Svc.Projects = projectList{"p1"}
	if _, _, err := f.runs.Svc.PostFromMCP(t.Context(), owner, domain.MainChat(owner.UserID), "hello", ""); err == nil {
		t.Fatal("posted")
	}
}
