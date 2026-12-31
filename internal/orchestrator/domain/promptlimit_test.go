package domain_test

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/protocol"
)

// KIN-712: the runner refuses a longer prompt, so the two limits are one number.
func TestPromptLimitIsTheProtocols(t *testing.T) {
	t.Parallel()
	if domain.MaxPromptBytes != protocol.MaxPromptBytes {
		t.Fatalf("orchestrator %d, protocol %d", domain.MaxPromptBytes, protocol.MaxPromptBytes)
	}
}

// longText is n bytes (or one less) of two-byte Cyrillic letters and fence-like tags, which grow when they are escaped.
func longText(mark string, n int) string {
	s := mark + " " + strings.Repeat("ёж <owner ", n)
	for len(s) > n || !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

func fullInput(main bool, newest string) domain.PromptInput {
	in := domain.PromptInput{Tools: true}
	for i := range domain.MaxHistory {
		role := domain.RoleAssistant
		if i%2 == 0 {
			role = domain.RoleUser
		}
		in.History = append(in.History, domain.Message{Role: role, Text: longText(fmt.Sprintf("hist%02d", i), domain.MaxTextLen)})
	}
	for i := range 3 {
		in.Pending = append(in.Pending, domain.Message{Role: domain.RoleUser, Text: longText(fmt.Sprintf("older%d", i), domain.MaxTextLen)})
	}
	in.Pending = append(in.Pending, domain.Message{Role: domain.RoleUser, Origin: domain.OriginMCP, Text: newest})
	tracker := &domain.TrackerContext{Board: domain.TrackerBoard{}}
	for i := range 40 {
		tracker.Board.Tasks = append(tracker.Board.Tasks, domain.TrackerTask{Key: fmt.Sprintf("KIN-%d", i), Title: longText("sum", 400)})
	}
	var tasks []domain.TaskLine
	for i := range domain.MaxTaskLines + 5 {
		tasks = append(tasks, domain.TaskLine{ID: fmt.Sprintf("t%d", i), State: "RUNNING", Title: longText("title", 200), Steps: longText("steps", domain.MaxStepsText)})
	}
	if !main {
		in.Tasks, in.Tracker, in.Repo = tasks, tracker, "acme/app"
		return in
	}
	in.Partial = true
	for i := range 120 {
		in.Projects = append(in.Projects, domain.ProjectFacts{ProjectRef: domain.ProjectRef{ID: fmt.Sprintf("p%d", i), Name: longText("name", 100)}, Tasks: tasks, Tracker: tracker})
	}
	return in
}

// KIN-712: with the most history and facts there are, the prompt fits, stays valid UTF-8 with closed blocks, and the
// newest message is whole: old history and facts give way to it.
func TestPromptAtItsLargestKeepsTheNewMessageWhole(t *testing.T) {
	t.Parallel()
	newest := strings.Repeat("щ", domain.MaxTextLen/2-20) + " конец просьбы"
	for name, main := range map[string]bool{"project": false, "main": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := domain.Prompt(fullInput(main, newest))
			if len(p) > protocol.MaxPromptBytes || !utf8.ValidString(p) {
				t.Fatalf("%d bytes, valid %v", len(p), utf8.ValidString(p))
			}
			if !strings.Contains(p, newest+"\n</owner>") {
				t.Fatal("the newest message is not whole")
			}
			if strings.Contains(p, "hist00") {
				t.Fatal("the oldest history was kept")
			}
			if strings.Count(p, "<untrusted ") != strings.Count(p, "</untrusted>") {
				t.Fatal("a block was cut open")
			}
			if !strings.Contains(p, "## Rules (from the platform") {
				t.Fatal("the rules are missing")
			}
			if !strings.Contains(p, "did not fit") {
				t.Fatal("dropped new messages are not said")
			}
		})
	}
}

// A short new message leaves room for the newest history.
func TestPromptKeepsTheNewestHistory(t *testing.T) {
	t.Parallel()
	in := fullInput(false, "что дальше?")
	in.Pending = in.Pending[len(in.Pending)-1:]
	p := domain.Prompt(in)
	if len(p) > protocol.MaxPromptBytes || !strings.Contains(p, "hist19") || !strings.Contains(p, "id=t0 ") ||
		!strings.Contains(p, "KIN-0") || strings.Contains(p, "did not fit") {
		t.Fatal(len(p))
	}
}

// KIN-712 review: a previous answer of many short lines, which indenting makes much longer, is still in the main chat's
// prompt when the projects have little to tell.
func TestMainPromptGivesSmallFactsRoomToHistory(t *testing.T) {
	t.Parallel()
	answer := "ANSWER-START\n" + strings.Repeat("a\n", 3900)
	p := domain.Prompt(domain.PromptInput{
		Projects: []domain.ProjectFacts{{ProjectRef: domain.ProjectRef{ID: "p1", Name: "A"}}},
		History:  []domain.Message{{Role: domain.RoleAssistant, Text: answer}},
		Pending:  []domain.Message{{Role: domain.RoleUser, Text: "go on now"}},
	})
	if len(p) > protocol.MaxPromptBytes || !strings.Contains(p, "ANSWER-START") || !strings.Contains(p, strings.Repeat("a\n  ", 3800)) {
		t.Fatalf("history missing or cut: %d bytes", len(p))
	}
}

// Room given to history is not taken from the facts: a project with much to tell among quiet ones is told as before.
func TestMainPromptKeepsTheFactsUnderALongHistory(t *testing.T) {
	t.Parallel()
	in := fullInput(true, "что дальше?")
	in.Pending = in.Pending[len(in.Pending)-1:]
	in.Projects = []domain.ProjectFacts{{ProjectRef: domain.ProjectRef{ID: "busy", Name: "B"}}}
	for i := range 15 {
		in.Projects[0].Tasks = append(in.Projects[0].Tasks, domain.TaskLine{ID: fmt.Sprintf("t%d", i), State: "RUNNING", Title: strings.Repeat("x", 100)})
	}
	for i := range 9 {
		in.Projects = append(in.Projects, domain.ProjectFacts{ProjectRef: domain.ProjectRef{ID: fmt.Sprintf("quiet%d", i), Name: "Q"}})
	}
	p := domain.Prompt(in)
	if len(p) > protocol.MaxPromptBytes || !strings.Contains(p, "id=t14 ") || !strings.Contains(p, "hist19") {
		t.Fatal(len(p))
	}
}

// The newest history message is cut, not left out, when it alone does not fit.
func TestPromptCutsTheNewestHistoryMessage(t *testing.T) {
	t.Parallel()
	for name, main := range map[string]bool{"project": false, "main": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			in := fullInput(main, "что дальше?")
			in.Pending = in.Pending[len(in.Pending)-1:]
			in.History = []domain.Message{{Role: domain.RoleAssistant, Text: "ANSWER-START\n" + strings.Repeat("ж\n", 20000)}}
			p := domain.Prompt(in)
			if len(p) > protocol.MaxPromptBytes || !utf8.ValidString(p) || !strings.Contains(p, "ANSWER-START") || !strings.Contains(p, "[…]") ||
				strings.Count(p, "<untrusted ") != strings.Count(p, "</untrusted>") {
				t.Fatal(len(p))
			}
		})
	}
}

// A cut never splits a character. CutReply shows truncateBytes without the prompt's own repair of invalid UTF-8.
func TestCutNeverSplitsACharacter(t *testing.T) {
	t.Parallel()
	for _, char := range []string{"ж", "€", "𝄞"} {
		s := "a" + strings.Repeat(char, 100)
		for n := 20; n < 60; n++ {
			if got := domain.CutReply(s, n); !utf8.ValidString(got) || len(got) > n || len(got) <= n-len(char) {
				t.Fatalf("%s cut to %d: %d bytes %q", char, n, len(got), got)
			}
		}
	}
}
