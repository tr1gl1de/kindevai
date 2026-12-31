package app

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
)

// Commands of the chat (domain/command.go). A message a person types at the panel that is a command is answered here,
// by the platform: it is stored with the command's name, its reply is a platform message with a notice code next to it
// in the same transaction, and no run of the CLI is started for it. A command gives nobody a right: what it reads is
// read as the person who typed it, and what it would change (/new, /report) becomes an action that waits for that
// person's tap, through SubmitIn like the model's own, with the same checks and audit. Text from an external agent
// (PostFromMCP) is never parsed.

// Board lists tasks for the commands, as p may see them. Optional: without one the lists are empty.
type Board interface {
	// Tasks returns the newest tasks of the projects, only those that wait for a person when waiting, at most limit of
	// them, and whether others were left out. Titles are untrusted text.
	Tasks(ctx context.Context, p auth.Principal, projectIDs []string, waiting bool, limit int) ([]domain.CommandTask, bool, error)
}

// commandReply is what the platform answers a command with, worked out before the message is stored.
type commandReply struct {
	name     string
	notice   domain.Notice
	projects []string // a main chat: the projects the reply tells of
	action   []byte   // the action to hold for the person's tap; nil: none
}

// Commands lists the commands of the chat for whoever may use it.
func (s *Service) Commands(ctx context.Context, p auth.Principal, chat string) ([]domain.CommandSpec, error) {
	if err := s.authorize(ctx, p, chat); err != nil {
		return nil, err
	}
	_, main := domain.MainOwner(chat)
	return domain.Commands(main), nil
}

// command works out the reply to c, typed by p in the chat whose reach is refs. It writes nothing: what it reads may be
// slow, so it runs before the transaction that stores the message.
func (s *Service) command(ctx context.Context, p auth.Principal, chat string, refs []domain.ProjectRef, c domain.Command) (*commandReply, error) {
	_, main := domain.MainOwner(chat)
	out := &commandReply{name: c.Name}
	spec, ok := domain.CommandSpecOf(c.Name)
	switch {
	case !ok:
		out.notice = domain.CommandNotice(domain.NoticeCommandUnknown, c.Name)
		return out, nil
	case main && spec.ProjectOnly:
		out.notice = domain.CommandNotice(domain.NoticeCommandUnavailable, c.Name)
		return out, nil
	case spec.Argument && c.Arg == "":
		out.notice = domain.CommandNotice(domain.NoticeCommandUsage, c.Name)
		return out, nil
	}
	switch spec.Name {
	case domain.CommandHelp:
		out.notice = domain.CommandNotice(domain.NoticeCommandHelp, c.Name)
	case domain.CommandClear:
		out.notice = domain.CommandNotice(domain.NoticeChatCleared, c.Name)
	case domain.CommandTasks, domain.CommandWaiting:
		code, waiting := domain.NoticeCommandTasks, false
		if spec.Name == domain.CommandWaiting {
			code, waiting = domain.NoticeCommandWaiting, true
		}
		var tasks []domain.CommandTask
		var more bool
		if s.Board != nil {
			var err error
			if tasks, more, err = s.Board.Tasks(ctx, p, ids(refs), waiting, domain.MaxCommandTasks); err != nil {
				return nil, fmt.Errorf("listing the tasks for /%s: %w", c.Name, err)
			}
		}
		// Only what the chat reaches is listed, whatever the board answered.
		tasks = slices.DeleteFunc(tasks, func(t domain.CommandTask) bool { return !within([]string{t.ProjectID}, refs) })
		for i := range tasks {
			if !main {
				tasks[i].ProjectID = "" // the chat's own
			} else if !slices.Contains(out.projects, tasks[i].ProjectID) {
				out.projects = append(out.projects, tasks[i].ProjectID)
			}
		}
		out.notice = domain.CommandTasksNotice(code, tasks, more)
	case domain.CommandNew, domain.CommandReport:
		first, _, _ := strings.Cut(c.Arg, "\n")
		act := domain.Action{Type: domain.ActionCreateTask, Title: cleanTitle(first)}
		if spec.Name == domain.CommandReport {
			act.Type, act.Text = domain.ActionCreateReport, c.Arg
		} else if domain.Line(c.Arg) != act.Title {
			act.Text = c.Arg // the whole text is the task's body when the title does not say all of it
		}
		if act.Title == "" {
			out.notice = domain.CommandNotice(domain.NoticeCommandUsage, c.Name)
			return out, nil
		}
		out.action, out.notice = act.Encode(), domain.CommandNotice(domain.NoticeCommandHeld, c.Name)
	}
	return out, nil
}

// answerCommand stores the reply to the command message m, in the transaction that stored m: a held action first, when
// the command asks for one, then the platform's message.
func (s *Service) answerCommand(ctx context.Context, p auth.Principal, chat string, m domain.Message, c *commandReply) error {
	_, main := domain.MainOwner(chat)
	notice := c.notice
	if c.action != nil {
		rec, err := s.SubmitIn(ctx, p, chat, chat, m.ID, c.action, holdAlways)
		if err != nil {
			return err
		}
		if rec.Status != domain.StatusPending { // refused as malformed: nothing waits
			notice = domain.CommandNotice(domain.NoticeCommandUsage, c.name)
		}
	}
	return s.PostSystem(ctx, chat, "command:"+m.ID, domain.CommandText(notice, main), notice, c.projects...)
}

// holdAlways is the policy of a command's action: it runs only once the person confirmed it on its card.
func holdAlways(*domain.Action) (Verdict, string) { return VerdictHold, "" }
