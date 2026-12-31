package domain

import (
	"strings"
	"testing"
)

// A command is a "/" at the very start followed by a name; the rest of the message is its argument.
func TestParseCommand(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		text, name, arg string
		known           bool
	}{
		{"/help", "help", "", true},
		{"/HELP", "help", "", true},
		{"/Tasks", "tasks", "", true},
		{"  /waiting  ", "waiting", "", true},
		{"/new Fix the login page", "new", "Fix the login page", true},
		{"/new   Fix it\nand the footer", "new", "Fix it\nand the footer", true},
		{"/new\nFix it", "new", "Fix it", true},
		{"/report how billing works", "report", "how billing works", true},
		{"/clear", "clear", "", true},
		{"/clear\u200b", "clear", "", true}, // what cannot be seen is not part of the name
		{"/foo", "foo", "", false},
		{"/Foo bar", "foo", "bar", false},
		{"/etc is broken", "etc", "is broken", false},
	} {
		got, ok := ParseCommand(c.text)
		if !ok || got.Name != c.name || got.Arg != c.arg || got.Known() != c.known {
			t.Errorf("ParseCommand(%q) = %+v, %v; want %s %q known=%v", c.text, got, ok, c.name, c.arg, c.known)
		}
	}
}

// A "/" anywhere else, a path and a "/" with nothing to name are a message like any other.
func TestParseCommandLeavesOrdinaryTextAlone(t *testing.T) {
	t.Parallel()
	for _, text := range []string{
		"", "hello", "see /help", "run it and/or wait", "what does /clear do?", "/", "/ help", "//help", "/usr/bin/git fails",
		"/help/me", "/1", "/-x", "/новая задача", "/" + strings.Repeat("a", MaxCommandName+1), "/help: what is it",
	} {
		if got, ok := ParseCommand(text); ok {
			t.Errorf("ParseCommand(%q) = %+v, want no command", text, got)
		}
	}
}

// The catalog is one list: a project's chat has every command, a main chat only those that need no project.
func TestCommandCatalog(t *testing.T) {
	t.Parallel()
	names := func(main bool) string {
		var out []string
		for _, c := range Commands(main) {
			if c.Description == "" {
				t.Errorf("%s has no description", c.Name)
			}
			out = append(out, string(c.Name))
		}
		return strings.Join(out, " ")
	}
	if got := names(false); got != "help tasks waiting new report clear" {
		t.Errorf("project chat: %s", got)
	}
	if got := names(true); got != "help tasks waiting clear" {
		t.Errorf("main chat: %s", got)
	}
	if spec, ok := CommandSpecOf("new"); !ok || !spec.Argument || !spec.ProjectOnly {
		t.Errorf("new: %+v %v", spec, ok)
	}
	if _, ok := CommandSpecOf("New"); ok {
		t.Error("a name is looked up as it was parsed: in lower case")
	}
}

// The replies of commands are notices of the closed set, and they survive the stored form.
func TestCommandNotices(t *testing.T) {
	t.Parallel()
	list := CommandTasksNotice(NoticeCommandTasks, []CommandTask{{ID: "t1", Key: "KIN-1", Title: "Fix\u202e it\nnow", Group: "waiting", ProjectID: "p1"}}, true)
	for _, n := range []Notice{
		CommandNotice(NoticeCommandHelp, ""), CommandNotice(NoticeCommandUnknown, "foo"), CommandNotice(NoticeCommandUnavailable, "new"),
		CommandNotice(NoticeCommandUsage, "new"), CommandNotice(NoticeCommandHeld, "report"), CommandNotice(NoticeChatCleared, "clear"), list,
		CommandTasksNotice(NoticeCommandWaiting, nil, false),
	} {
		code, params, err := n.Encode()
		if err != nil {
			t.Fatalf("%s: %v", n.Code, err)
		}
		if back := DecodeNotice(code, params); back.Code != n.Code || back.Params.Command != n.Params.Command || len(back.Params.Tasks) != len(n.Params.Tasks) {
			t.Errorf("%s came back as %+v", n.Code, back)
		}
		if !n.Code.Command() {
			t.Errorf("%s is a command's reply", n.Code)
		}
	}
	if got := list.Params.Tasks[0].Title; got != "Fix it now" {
		t.Errorf("a title is one clean line, got %q", got)
	}
	if !list.Params.More {
		t.Error("the notice says that tasks were left out")
	}
	if NoticeRunFailed.Command() || NoticeCode("").Command() {
		t.Error("other notices are not a command's reply")
	}
}
