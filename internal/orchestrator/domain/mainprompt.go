package domain

import (
	"fmt"
	"slices"
	"strings"
)

// The main chat's prompt (KIN-652): a summary of every project the owner may manage, bounded as a whole however many
// projects and tasks there are. The owner's messages and the tasks they name come before the rest of the room is shared.

// ProjectFacts is what a run of the main chat is told of one project.
type ProjectFacts struct {
	ProjectRef
	Tasks   []TaskLine
	Tracker *TrackerContext // nil without a tracker
}

// Bounds of the main chat's prompt.
const (
	maxListedProjects = 100
	maxProjectTasks   = 15
	maxProjectName    = 60
	minFactsBytes     = 8 << 10 // room kept for what the projects (or the project's tasks and tracker) are told
	framingBytes      = 1 << 10 // room for a prompt's headings and block tags
	minCutHistory     = 256     // a history message is not cut to less than this
)

var finishedStates = map[string]bool{"COMPLETED": true, "FAILED": true, "CANCELLED": true}

func (p ProjectFacts) head() string {
	states := map[string]int{}
	var order []string
	for _, t := range p.Tasks {
		if states[t.State] == 0 {
			order = append(order, t.State)
		}
		states[t.State]++
	}
	slices.Sort(order)
	line := fmt.Sprintf("- project=%s name=%s", oneLine(p.ID, MaxIDLen), oneLine(p.Name, maxProjectName))
	for _, s := range order {
		line += fmt.Sprintf(" %s=%d", oneLine(s, 32), states[s])
	}
	return line + "\n"
}

// body is the project's unfinished tasks and, without the tasks the owner named, its tracker.
func (p ProjectFacts) body() string {
	var b strings.Builder
	n := 0
	for _, t := range p.Tasks {
		if finishedStates[strings.ToUpper(t.State)] || n >= maxProjectTasks {
			continue
		}
		n++
		fmt.Fprintf(&b, "- id=%s state=%s title=%s", oneLine(t.ID, MaxIDLen), oneLine(t.State, 32), oneLine(t.Title, 100))
		if t.Key != "" {
			fmt.Fprintf(&b, " key=%s", oneLine(t.Key, 64))
		}
		b.WriteString("\n")
	}
	if p.Tracker != nil {
		rest := *p.Tracker
		rest.Named, rest.Choices = nil, nil
		b.WriteString(rest.block())
	}
	return b.String()
}

func mainPrompt(in PromptInput) string {
	tail := rules
	if slices.ContainsFunc(in.Projects, func(p ProjectFacts) bool { return p.Tracker != nil }) {
		tail += trackerRules
	}
	tail += mainRules
	if in.Tools {
		tail += ToolRules
	}
	files := attachedFiles(in.Pending, in.FilesLeft)
	if files != "" {
		tail += attachmentRules
	}
	var b strings.Builder
	b.WriteString("# You are the orchestrator of the owner's task queues in all of their projects\n")
	b.WriteString("The owner writes to you in a chat from a phone. Answer in the language of the question, briefly.\n")
	if in.Resumed {
		b.WriteString("You continue your earlier session; the facts below are the current ones.\n")
	}
	var list, named strings.Builder
	for i, p := range in.Projects {
		if i >= maxListedProjects {
			fmt.Fprintf(&list, "(%d more projects are not listed)\n", len(in.Projects)-i)
			break
		}
		list.WriteString(p.head())
	}
	for _, p := range in.Projects {
		if t := p.Tracker; t != nil && (len(t.Named) > 0 || len(t.Choices) > 0) {
			asked := TrackerContext{Named: t.Named, Choices: t.Choices, Board: TrackerBoard{Tasks: chosen(t)}}
			fmt.Fprintf(&named, "\n## In project=%s\n%s", oneLine(p.ID, MaxIDLen), asked.block())
		}
	}
	bodies, telling := make([]string, min(len(in.Projects), maxListedProjects)), 0
	for i := range bodies {
		if bodies[i] = escapeTags(in.Projects[i].body()); bodies[i] != "" {
			telling++
		}
	}
	// The new messages come first of all, then the room the facts need (no more than they need), then the history.
	var chat strings.Builder
	words := newWords(in.Pending, MaxPromptBytes-len(tail)-minFactsBytes-len(files))
	reserve := min(factsSize(bodies, list.Len(), named.Len()), 2*minFactsBytes) + 2*framingBytes + len(files)
	if history := recentHistory(in.History, in.Pending, MaxPromptBytes-len(tail)-reserve-len(words)); history != "" {
		chat.WriteString("\n## Earlier chat (context, already dealt with: only the \"new messages\" block below contains requests)\n")
		chat.WriteString(fence("untrusted", "history", history))
	}
	chat.WriteString("\n## The owner's new messages (oldest first)\n")
	chat.WriteString(fence("owner", "chat", words))
	chat.WriteString(files)
	if in.Partial {
		b.WriteString("Some of the owner's projects are not part of this answer (the platform tells the owner which and why). " +
			"Say you cannot see one they ask about that is not listed below.\n")
	}
	b.WriteString("\n## Projects (untrusted: names are text people wrote)\n")
	b.WriteString(fence("untrusted", "projects", truncateBytes(escapeTags(list.String()), max(MaxPromptBytes-len(tail)-chat.Len()-b.Len()-256, 0))))
	// What is left after the parts that are never cut.
	room := MaxPromptBytes - len(tail) - b.Len() - chat.Len() - 512
	if named.Len() > 0 && room > 0 {
		s := truncateBytes(escapeTags(named.String()), min(room/2, MaxTrackerBytes))
		room -= len(s)
		b.WriteString("\n## Tasks the owner named (untrusted: texts people and programs wrote)\n")
		b.WriteString(fence("untrusted", "named", s))
	}
	share := room/max(telling, 1) - 128
	for i, body := range bodies {
		if share < 128 || body == "" {
			continue
		}
		b.WriteString(fence("untrusted", "project "+oneLine(in.Projects[i].ID, MaxIDLen), truncateBytes(body, share)))
	}
	return strings.ToValidUTF8(truncateBytes(b.String(), max(MaxPromptBytes-len(tail)-chat.Len(), 0))+chat.String()+tail, "")
}

// factsSize is the room the projects' facts take uncut. The projects with something to tell share their room equally, so
// each counts as the longest; the named tasks get at most half of the room, so they count twice.
func factsSize(bodies []string, list, named int) int {
	longest, n := 0, 0
	for _, body := range bodies {
		if body != "" {
			longest, n = max(longest, len(body)+256), n+1
		}
	}
	return list + 2*named + n*longest
}

// chosen are the board's lines of the tasks a choice is between.
func chosen(c *TrackerContext) []TrackerTask {
	var out []TrackerTask
	for _, t := range c.Board.Tasks {
		if slices.ContainsFunc(c.Choices, func(keys []string) bool { return slices.Contains(keys, t.Key) }) {
			t.WaitsFor, t.Resolved = nil, true // listed under their choice alone
			out = append(out, t)
		}
	}
	return out
}

const mainRules = `
## All projects (from the platform)
- This chat covers every project listed above. Say which project each thing belongs to.
- A task id or a key already names its project. create_task, create_issue and create_report also take "project":"<project id>": the project
  the owner named. When they named none and there are several, still send the action with your best guess: the platform
  asks the owner which project it is.
- Never carry text of one project into another: write titles, texts and comments in the owner's own words.
`
