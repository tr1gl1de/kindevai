package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"
)

const (
	defaultPage = 20
	maxPage     = 50
)

type args struct {
	ProjectID   string   `json:"projectId"`
	TaskID      string   `json:"taskId"`
	QuestionID  string   `json:"questionId"`
	Option      string   `json:"option"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Repository  string   `json:"repository"`
	RequestKey  string   `json:"requestKey"`
	Text        string   `json:"text"`
	Kind        string   `json:"kind"`
	States      []string `json:"states"`
	Cursor      string   `json:"cursor"`
	Limit       int      `json:"limit"`
	raw         json.RawMessage
}

type operation struct {
	Operation
	// takes and needs are the argument names, for the strict check. A needed projectId or taskId is admitted before the
	// gate and the handler run.
	takes, needs []string
	// projectOf names the project to admit when the arguments do not.
	projectOf func(ctx context.Context, args json.RawMessage) (string, error)
	handle    func(ctx context.Context, s *Service, c Subject, a args, call *Call) (any, error)
}

type prop struct {
	name, kind, desc string
	required         bool
	enum             []string
}

func define(name, desc string, right Right, gate string, props []prop,
	handle func(context.Context, *Service, Subject, args, *Call) (any, error)) operation {
	t := operation{handle: handle}
	fields := map[string]any{}
	required := []string{}
	for _, p := range props {
		f := map[string]any{"type": p.kind, "description": p.desc}
		if p.kind == "array" {
			f["items"] = map[string]any{"type": "string"}
		}
		if p.enum != nil {
			f["enum"] = p.enum
		}
		fields[p.name] = f
		t.takes = append(t.takes, p.name)
		if p.required {
			required = append(required, p.name)
		}
	}
	t.needs = required
	schema, err := json.Marshal(map[string]any{"type": "object", "properties": fields, "required": required,
		"additionalProperties": false})
	if err != nil {
		panic(err) // constant input
	}
	t.Operation = Operation{Name: name, Description: desc, InputSchema: schema, Action: gate != "", Right: right, GateAs: gate}
	return t
}

var (
	taskID    = prop{name: "taskId", kind: "string", desc: "Task id, from list_tasks or create_task.", required: true}
	projectID = prop{name: "projectId", kind: "string", desc: "Project id, from list_projects.", required: true}
	limit     = prop{name: "limit", kind: "integer", desc: "Page size, 1-50 (default 20)."}
	requestID = prop{name: "requestKey", kind: "string",
		desc: "Optional idempotency key (a UUID): a retry with the same key does nothing twice."}
)

var builtin = []operation{
	define("list_projects", "List the projects you can see.", RightView, "", nil,
		func(ctx context.Context, s *Service, c Subject, _ args, _ *Call) (any, error) {
			all, err := s.projects(ctx, c)
			return map[string]any{"projects": all}, err
		}),
	define("list_tasks", "List the tasks of a project, newest first.", RightView, "", []prop{projectID,
		{name: "states", kind: "array", desc: "Only these states: CREATED, ANALYZING, READY, AWAITING_APPROVAL, RUNNING, " +
			"VERIFYING, COMPLETED, BLOCKED, FAILED, CANCELLED."},
		limit, {name: "cursor", kind: "string", desc: "nextCursor of the previous page."}},
		func(ctx context.Context, s *Service, c Subject, a args, _ *Call) (any, error) {
			ts, next, err := s.Panel.Tasks(ctx, c.Principal, a.ProjectID, a.States, a.Cursor, page(a.Limit))
			return struct {
				Tasks      []Task `json:"tasks"`
				NextCursor string `json:"nextCursor,omitempty"`
			}{ts, next}, err
		}),
	define("get_task", "Get one task: state, steps, what waits for a person, open questions and pull request links.",
		RightView, "",
		[]prop{taskID}, func(ctx context.Context, s *Service, c Subject, a args, _ *Call) (any, error) {
			return s.Panel.Task(ctx, c.Principal, a.TaskID)
		}),
	define("get_task_messages", "Get the newest messages of a task's chat, oldest first.", RightView, "", []prop{taskID, limit},
		func(ctx context.Context, s *Service, c Subject, a args, _ *Call) (any, error) {
			ms, earlier, err := s.Panel.Messages(ctx, c.Principal, a.TaskID, page(a.Limit))
			return map[string]any{"messages": ms, "hasEarlier": earlier}, err
		}),
	define("create_task", "Create a task in a project. Nothing starts by itself: a person starts and approves it in the panel.",
		RightStart, "create_task", []prop{projectID,
			{name: "title", kind: "string", desc: "Short title.", required: true},
			{name: "description", kind: "string", desc: "What is wanted, Markdown."},
			{name: "repository", kind: "string", desc: "Repository owner/name to start in; default: the project's main one."},
			requestID},
		func(ctx context.Context, s *Service, c Subject, a args, call *Call) (any, error) {
			t, err := s.Panel.CreateTask(ctx, c.Principal, NewTask{ProjectID: a.ProjectID, Title: a.Title,
				Description: strings.TrimSpace(a.Description + "\n\n" + c.Origin.Mark()), Repository: a.Repository, RequestKey: a.RequestKey})
			call.TaskID = t.ID
			return t, err
		}),
	define("send_message", "Write into a task's chat: ask about the task, leave a note the working agent reads, or a message "+
		"about its plan. It never interrupts a running agent; use stop_task for that.", RightAsk, "note_task", []prop{taskID,
		{name: "text", kind: "string", desc: "The message, plain text or Markdown (notes: at most about 900 characters).",
			required: true},
		{name: "kind", kind: "string", desc: "auto (default) picks what the task takes now.",
			enum: []string{"auto", "question", "note", "plan"}},
		requestID},
		func(ctx context.Context, s *Service, c Subject, a args, _ *Call) (any, error) {
			switch a.Kind {
			case "", "auto":
				a.Kind = ""
			case "question", "note", "plan":
			default:
				return nil, Refuse("kind must be auto, question, note or plan")
			}
			if strings.TrimSpace(a.Text) == "" {
				return nil, Refuse("text is empty")
			}
			kind, err := s.Panel.Send(ctx, c.Principal, a.TaskID, a.Kind, c.Origin.Mark()+" "+a.Text, a.RequestKey)
			return map[string]any{"sent": true, "kind": kind}, err
		}),
	define("answer_question", "Answer an agent's open question by picking one of its options (see get_task). Questions of "+
		"risky plans and confirmations of actions are answered in the panel only.", RightWork, "answer", []prop{taskID,
		{name: "questionId", kind: "string", desc: "Question id from get_task.", required: true},
		{name: "option", kind: "string", desc: "Option id.", required: true}},
		func(ctx context.Context, s *Service, c Subject, a args, _ *Call) (any, error) {
			return map[string]any{"answered": true}, s.Panel.Answer(ctx, c.Principal, a.TaskID, a.QuestionID, a.Option)
		}),
	define("stop_task", "Pause a queued or running task. continue_task lifts the pause.", RightStop, "pause_task", []prop{taskID},
		func(ctx context.Context, s *Service, c Subject, a args, _ *Call) (any, error) {
			return map[string]any{"paused": true}, s.Panel.Stop(ctx, c.Principal, a.TaskID)
		}),
	define("continue_task", "Continue a task that is paused.", RightStop, "resume_task", []prop{taskID},
		func(ctx context.Context, s *Service, c Subject, a args, _ *Call) (any, error) {
			return map[string]any{"paused": false}, s.Panel.Continue(ctx, c.Principal, a.TaskID)
		}),
	define("list_running", "Tasks in progress that wait for nobody: new, being planned, queued or worked on.", RightView, "", []prop{
		{name: "projectId", kind: "string", desc: "Only this project; default: every project you see."}, limit},
		func(ctx context.Context, s *Service, c Subject, a args, call *Call) (any, error) {
			return s.grouped(ctx, c, a, call, GroupWorking, GroupPreparing)
		}),
	define("list_waiting", "Tasks that wait for a person: approval, an answer, a merge or a blocker. get_task says which.", RightView, "", []prop{
		{name: "projectId", kind: "string", desc: "Only this project; default: every project you see."}, limit},
		func(ctx context.Context, s *Service, c Subject, a args, call *Call) (any, error) {
			return s.grouped(ctx, c, a, call, GroupWaiting)
		}),
	define("raise_task", "Move a queued task to the front of its priority class.", RightQueue, "reorder", []prop{taskID},
		func(ctx context.Context, s *Service, c Subject, a args, _ *Call) (any, error) {
			return map[string]any{"raised": true}, s.Panel.Raise(ctx, c.Principal, a.TaskID)
		}),
	define("pin_task", "Start a queued task before all others. unpin_task lifts it.", RightQueue, "reorder", []prop{taskID},
		func(ctx context.Context, s *Service, c Subject, a args, _ *Call) (any, error) {
			return map[string]any{"pinned": true}, s.Panel.Pin(ctx, c.Principal, a.TaskID)
		}),
	define("unpin_task", "Lift the pin of a task.", RightQueue, "reorder", []prop{taskID},
		func(ctx context.Context, s *Service, c Subject, a args, _ *Call) (any, error) {
			return map[string]any{"pinned": false}, s.Panel.Unpin(ctx, c.Principal, a.TaskID)
		}),
}

// grouped lists the tasks of one group in the projects the subject sees, the latest changed first.
func (s *Service) grouped(ctx context.Context, c Subject, a args, call *Call, groups ...string) (any, error) {
	var ids []string
	if a.ProjectID != "" {
		if err := s.project(ctx, c, a.ProjectID, call); err != nil {
			return nil, err
		}
		ids = []string{a.ProjectID}
	} else {
		ps, err := s.projects(ctx, c)
		if err != nil {
			return nil, err
		}
		for _, p := range ps {
			ids = append(ids, p.ID)
		}
	}
	out, more := []Task{}, false
	for _, id := range ids {
		for _, group := range groups {
			ts, further, err := s.Panel.Grouped(ctx, c.Principal, id, group, page(a.Limit))
			if err != nil {
				return nil, err
			}
			out, more = append(out, ts...), more || further
		}
	}
	slices.SortStableFunc(out, func(x, y Task) int { return y.UpdatedAt.Compare(x.UpdatedAt) })
	if n := page(a.Limit); len(out) > n {
		out, more = out[:n], true
	}
	return struct {
		Tasks []Task `json:"tasks"`
		More  bool   `json:"more,omitempty"`
	}{out, more}, nil
}

func (s Subject) offers(o Operation) bool {
	if s.Only == nil {
		return !o.Private
	}
	return s.Only(o.Name)
}

// all is the catalogue with the extensions of this service.
func (s *Service) all() []operation {
	out := slices.Clone(builtin)
	for _, x := range s.Extensions {
		var schema struct {
			Properties map[string]json.RawMessage `json:"properties"`
			Required   []string                   `json:"required"`
		}
		// Fails closed: an extension without a schema, without a project, or a write without a gate rule is not offered.
		if json.Unmarshal(x.InputSchema, &schema) != nil || slices.Contains(schema.Required, "projectId") == (x.ProjectOf != nil) ||
			(x.Action && !x.Private) != (x.GateAs != "") || x.Do == nil {
			continue
		}
		do := x.Do
		o := operation{Operation: x.Operation, needs: schema.Required, projectOf: x.ProjectOf,
			handle: func(ctx context.Context, _ *Service, c Subject, a args, call *Call) (any, error) {
				return do(ctx, c, a.raw, call)
			}}
		for name := range schema.Properties {
			o.takes = append(o.takes, name)
		}
		out = append(out, o)
	}
	return out
}

// Operations lists the subject's operations, always in the same order. A read-only subject has no actions.
func (s *Service) Operations(c Subject) []Operation {
	out := []Operation{}
	for _, o := range s.all() {
		if (!o.Action || c.CanAct) && c.offers(o.Operation) {
			out = append(out, o.Operation)
		}
	}
	return out
}

// Run executes an operation. ErrUnknownOperation: not one of this subject; *Refusal: tell the caller; other errors are
// internal. Some operations wait for the tracker's outbox: never call Run inside a database transaction.
func (s *Service) Run(ctx context.Context, c Subject, name string, raw json.RawMessage) (any, error) {
	return s.run(ctx, c, name, raw, nil)
}

// RunRead is Run of a read with do in place of its handler: the same operation, admitted and recorded alike, for a
// transport that sends the answer in another form (KIN-706: a file).
func (s *Service) RunRead(ctx context.Context, c Subject, name string, raw json.RawMessage,
	do func(ctx context.Context, c Subject, call *Call) (any, error)) (any, error) {
	return s.run(ctx, c, name, raw, do)
}

func (s *Service) run(ctx context.Context, c Subject, name string, raw json.RawMessage,
	do func(ctx context.Context, c Subject, call *Call) (any, error)) (any, error) {
	all := s.all()
	i := slices.IndexFunc(all, func(o operation) bool { return o.Name == name && (!o.Action || c.CanAct) && c.offers(o.Operation) })
	call := Call{Subject: c, Operation: name, Outcome: "refused"}
	if i < 0 {
		// The name is the caller's: recorded only when it is one of ours.
		if !slices.ContainsFunc(all, func(o operation) bool { return o.Name == name }) {
			call.Operation = "unknown"
		}
		s.note(ctx, call)
		return nil, ErrUnknownOperation
	}
	o := all[i]
	if do != nil {
		if o.Action {
			return nil, errors.New("operations: RunRead of an action")
		}
		o.handle = func(ctx context.Context, _ *Service, c Subject, _ args, call *Call) (any, error) {
			return do(ctx, c, call)
		}
	}
	var out any
	a, err := parseArgs(o, raw)
	if err == nil && c.Admit != nil {
		err = c.Admit(ctx)
	}
	switch {
	case err != nil:
	case o.Action && !o.Private && s.Paused != nil && s.Paused(): // a run that goes on may still hand over its work
		err = Refuse("the platform is in maintenance mode: changes are paused")
	case o.Action:
		// Recorded before it runs: an action that cannot be audited does not happen.
		start := call
		start.Outcome = "started"
		start.TaskID, start.ProjectID = clip(a.TaskID, 40), clip(a.ProjectID, 40) // as asked, not yet admitted
		if aerr := s.Audit.RecordCall(ctx, start); aerr != nil {
			return nil, aerr
		}
		out, err = s.perform(ctx, c, o, a, &call)
	default:
		out, err = s.perform(ctx, c, o, a, &call)
	}
	if err == nil && !o.Action && c.Shape != nil {
		out, err = c.Shape(o.Operation, out)
	}
	var refused *Refusal
	switch {
	case err == nil:
		call.Outcome = "ok"
	case !errors.As(err, &refused):
		call.Outcome = "error"
	}
	if o.Action {
		s.record(ctx, call)
	} else {
		s.note(ctx, call)
	}
	return out, err
}

// perform admits the target, asks the caller's gate about a write, and runs the handler.
func (s *Service) perform(ctx context.Context, c Subject, o operation, a args, call *Call) (any, error) {
	if slices.Contains(o.needs, "projectId") {
		if err := s.project(ctx, c, a.ProjectID, call); err != nil {
			return nil, err
		}
	}
	if o.projectOf != nil {
		id, err := o.projectOf(ctx, a.raw)
		if err != nil {
			return nil, err
		}
		if err := s.project(ctx, c, id, call); err != nil {
			return nil, err
		}
	}
	if slices.Contains(o.needs, "taskId") {
		if err := s.task(ctx, c, a.TaskID, call); err != nil {
			return nil, err
		}
	}
	if o.Action && c.Gate != nil {
		p := Pending{Operation: o.Operation, ProjectID: call.ProjectID, TaskID: call.TaskID, Args: a.raw}
		if err := c.Gate(ctx, p); err != nil {
			var done *Handled
			if errors.As(err, &done) {
				return done.Result, nil
			}
			return nil, err
		}
	}
	return o.handle(ctx, s, c, a, call)
}

func parseArgs(t operation, raw json.RawMessage) (args, error) {
	var a args
	if len(bytes.TrimSpace(raw)) == 0 {
		raw = []byte("{}")
	}
	a.raw = raw
	var given map[string]json.RawMessage
	if err := json.Unmarshal(raw, &given); err != nil {
		return a, Refuse("arguments must be a JSON object")
	}
	for k := range given {
		if !slices.Contains(t.takes, k) {
			return a, Refuse("unknown argument " + strconv.Quote(clip(k, 40)))
		}
	}
	for _, k := range t.needs {
		if v, ok := given[k]; !ok || string(v) == `""` || string(v) == "null" {
			return a, Refuse(k + " is required")
		}
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(&a); err != nil && !errors.Is(err, io.EOF) {
		return a, Refuse("an argument has the wrong type")
	}
	return a, nil
}

func page(n int) int {
	switch {
	case n <= 0:
		return defaultPage
	case n > maxPage:
		return maxPage
	}
	return n
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// projects are the ones both the person and the scope see.
func (s *Service) projects(ctx context.Context, c Subject) ([]Project, error) {
	all, err := s.Panel.Projects(ctx, c.Principal)
	if err != nil {
		return nil, err
	}
	out := []Project{}
	for _, p := range all {
		if c.Allows(p.ID) {
			out = append(out, p)
		}
	}
	return out, nil
}

func (s *Service) project(ctx context.Context, c Subject, id string, call *Call) error {
	ps, err := s.projects(ctx, c)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(ps, func(p Project) bool { return p.ID == id }) {
		if c.Outside != nil {
			if err := c.Outside(id); err != nil {
				return err
			}
		}
		return ErrNotFound
	}
	call.ProjectID = id
	return nil
}

// task admits a task whose project both the person and the scope see; what they may do with it is the use case's.
func (s *Service) task(ctx context.Context, c Subject, id string, call *Call) error {
	if c.OnlyTask != "" && id != c.OnlyTask {
		return ErrNotFound
	}
	pid, err := s.Panel.ProjectOf(ctx, id)
	if err != nil {
		return err
	}
	if err := s.project(ctx, c, pid, call); err != nil {
		return err
	}
	call.TaskID = id
	return nil
}
