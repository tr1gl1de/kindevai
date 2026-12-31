package domain

import (
	"regexp"
	"strings"

	"github.com/tr1gl1de/kindevai/internal/platform/plaintext"
)

// Commands of the chat: a message a person types at the panel that begins with "/" and a name is answered by the
// platform itself, never by the CLI. The catalog below is the only place that names them; a name outside it gets a reply
// that says so. What an external agent writes over MCP is never read as a command.

// CommandName is a command of the catalog.
type CommandName string

// The catalog's commands.
const (
	CommandHelp    CommandName = "help"
	CommandTasks   CommandName = "tasks"
	CommandWaiting CommandName = "waiting"
	CommandNew     CommandName = "new"
	CommandReport  CommandName = "report"
	CommandClear   CommandName = "clear"
)

// MaxCommandName bounds a command's name, in bytes: a longer first word is no command.
const MaxCommandName = 32

// MaxCommandTasks bounds the tasks a command lists in its reply.
const MaxCommandTasks = 20

// CommandSpec describes a command to whoever offers it. Description is the platform's English wording: a client that
// knows the name words it in its own language.
type CommandSpec struct {
	Name        CommandName
	Description string
	// Argument: the command needs text after its name.
	Argument bool
	// ProjectOnly: the command acts in one project, so a main chat does not have it.
	ProjectOnly bool
}

var catalog = []CommandSpec{
	{Name: CommandHelp, Description: "Show the commands of this chat"},
	{Name: CommandTasks, Description: "List the latest tasks"},
	{Name: CommandWaiting, Description: "List the tasks that wait for you"},
	{Name: CommandNew, Description: "Create a task from the text; you confirm it on a card", Argument: true, ProjectOnly: true},
	{Name: CommandReport, Description: "Ask for a report on the topic; you confirm it on a card", Argument: true, ProjectOnly: true},
	{Name: CommandClear, Description: "Start the conversation with the orchestrator afresh; the history stays"},
}

// Commands lists the catalog of a project's chat, or of a main chat, in a stable order.
func Commands(main bool) []CommandSpec {
	out := make([]CommandSpec, 0, len(catalog))
	for _, c := range catalog {
		if !main || !c.ProjectOnly {
			out = append(out, c)
		}
	}
	return out
}

// CommandSpecOf finds a command of the catalog by its name as ParseCommand returns it.
func CommandSpecOf(name string) (CommandSpec, bool) {
	for _, c := range catalog {
		if string(c.Name) == name {
			return c, true
		}
	}
	return CommandSpec{}, false
}

// Command is a parsed command: its name in lower case and the text after it.
type Command struct {
	Name string
	Arg  string
}

// Known reports a command of the catalog.
func (c Command) Known() bool {
	_, ok := CommandSpecOf(c.Name)
	return ok
}

var commandName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]*$`)

// ParseCommand reads a typed message as a command: "/" is its first visible character and the word right after it is a
// name of Latin letters, digits, "-" and "_". Anything else (a "/" inside the text, a path, a "/" alone) is an ordinary
// message. The name need not be in the catalog: the caller answers an unknown one.
func ParseCommand(text string) (Command, bool) {
	text = strings.TrimSpace(plaintext.Clean(text)) // as NewUserMessage stores it
	rest, ok := strings.CutPrefix(text, "/")
	if !ok {
		return Command{}, false
	}
	name, arg := rest, ""
	if i := strings.IndexFunc(rest, func(r rune) bool { return r == ' ' || r == '\t' || r == '\n' || r == '\r' }); i >= 0 {
		name, arg = rest[:i], strings.TrimSpace(rest[i:])
	}
	if len(name) > MaxCommandName || !commandName.MatchString(name) {
		return Command{}, false
	}
	return Command{Name: strings.ToLower(name), Arg: arg}, true
}

// CommandTask is a task a command lists. Title is untrusted text; Group is the owner's state of the task (waiting,
// working...), the platform's own word.
type CommandTask struct {
	ID        string `json:"id"`
	Key       string `json:"key,omitempty"`
	Title     string `json:"title"`
	Group     string `json:"group,omitempty"`
	ProjectID string `json:"projectId,omitempty"`
}

// CommandNotice is the reply to a command. name is what was typed (an unknown one is untrusted, but ParseCommand let
// only a plain word through).
func CommandNotice(code NoticeCode, name string) Notice {
	return Notice{Code: code, Params: NoticeParams{Command: name}}
}

// CommandTasksNotice is the reply that lists tasks; more: others were left out.
func CommandTasksNotice(code NoticeCode, tasks []CommandTask, more bool) Notice {
	list := make([]CommandTask, 0, min(len(tasks), MaxCommandTasks))
	for _, t := range tasks {
		if len(list) == MaxCommandTasks {
			more = true
			break
		}
		t.Title, t.Key, t.Group = plainLine(t.Title), plain(line(t.Key), 64), plain(line(t.Group), 32)
		list = append(list, t)
	}
	command := CommandTasks
	if code == NoticeCommandWaiting {
		command = CommandWaiting
	}
	return Notice{Code: code, Params: NoticeParams{Command: string(command), Tasks: list, More: more}}
}

// CommandText is the reply in plain English, for a client that does not know the notice's code.
func CommandText(n Notice, main bool) string {
	name := "/" + n.Params.Command
	switch n.Code {
	case NoticeCommandHelp:
		var b strings.Builder
		b.WriteString("Commands of this chat:")
		for _, c := range Commands(main) {
			b.WriteString("\n/" + string(c.Name))
			if c.Argument {
				b.WriteString(" <text>")
			}
			b.WriteString(" — " + c.Description)
		}
		return b.String()
	case NoticeCommandUnknown:
		return "Unknown command " + name + ". Send /help for the list of commands."
	case NoticeCommandUnavailable:
		return name + " works in a project's chat only."
	case NoticeCommandUsage:
		return name + " needs a text after it, for example: " + name + " <text>."
	case NoticeCommandHeld:
		return name + ": confirm it on the card in this chat."
	case NoticeChatCleared:
		return "The conversation with the orchestrator starts afresh. The history above stays."
	case NoticeCommandTasks, NoticeCommandWaiting:
		var b strings.Builder
		switch {
		case len(n.Params.Tasks) == 0 && n.Code == NoticeCommandWaiting:
			return "Nothing waits for you."
		case len(n.Params.Tasks) == 0:
			return "There are no tasks."
		case n.Code == NoticeCommandWaiting:
			b.WriteString("Waiting for you:")
		default:
			b.WriteString("Latest tasks:")
		}
		for _, t := range n.Params.Tasks {
			b.WriteString("\n- ")
			if t.Key != "" {
				b.WriteString(t.Key + " ")
			}
			b.WriteString(t.Title)
			if t.Group != "" {
				b.WriteString(" (" + t.Group + ")")
			}
		}
		if n.Params.More {
			b.WriteString("\n…")
		}
		return b.String()
	}
	return ""
}
