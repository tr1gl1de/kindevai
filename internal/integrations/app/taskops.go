package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"

	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
)

// Operation is one thing an agent may do with the tracker, as the tool lists want it (KIN-644, KIN-649).
type Operation struct {
	Name        string
	Description string
	Schema      json.RawMessage // JSON Schema of the arguments
	Action      bool            // false: it only reads
	Permission  string          // what the actor needs in the project; Handle checks it on every call
	// Handle takes the arguments as the model sent them and checks the actor's own rights alone: a caller with a narrower
	// reach (a token, a chat) goes through Call.
	Handle func(ctx context.Context, actor auth.Principal, args json.RawMessage) (any, error)
}

// Scope says whether the caller's token or chat reaches the project.
type Scope func(projectID string) bool

// Call runs the operation within the caller's scope: a project outside it is as unknown as one the actor cannot see.
// A nil scope reaches nothing.
func (o Operation) Call(ctx context.Context, actor auth.Principal, scope Scope, args json.RawMessage) (any, error) {
	var a struct {
		ProjectID string `json:"projectId"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, &domain.ValidationError{Field: "arguments", Code: "invalid"}
	}
	if a.ProjectID == "" {
		return nil, &domain.ValidationError{Field: "projectId", Code: "required"}
	}
	if scope == nil || !scope(a.ProjectID) {
		return nil, domain.ErrNotFound
	}
	return o.Handle(ctx, actor, args)
}

// PermissionViewTracker: see the project, and its tracker as the screens show it to this person.
const PermissionViewTracker = "project.view"

type taskArgs struct {
	ProjectID string `json:"projectId"`
	Key       string `json:"key"`
}

type listArgs struct {
	ProjectID string `json:"projectId"`
	TaskQuery
}

type articleArgs struct {
	ProjectID string `json:"projectId"`
	ID        string `json:"id"`
}

// decode reads the arguments strictly: an unknown name is a mistake the model should hear about.
func decode(args json.RawMessage, into any) error {
	d := json.NewDecoder(bytes.NewReader(args))
	d.DisallowUnknownFields()
	if err := d.Decode(into); err != nil {
		return &domain.ValidationError{Field: "arguments", Code: "invalid"}
	}
	if _, err := d.Token(); err != io.EOF {
		return &domain.ValidationError{Field: "arguments", Code: "invalid"}
	}
	return nil
}

func operation[A any](name, description, schema string, project func(A) string, run func(context.Context, auth.Principal, A) (any, error)) Operation {
	return Operation{Name: name, Description: description, Schema: json.RawMessage(schema), Permission: PermissionViewTracker,
		Handle: func(ctx context.Context, actor auth.Principal, args json.RawMessage) (any, error) {
			var a A
			if err := decode(args, &a); err != nil {
				return nil, err
			}
			if project(a) == "" {
				return nil, &domain.ValidationError{Field: "projectId", Code: "required"}
			}
			return run(ctx, actor, a)
		}}
}

const (
	schemaHead = `{"type":"object","additionalProperties":false,"properties":{"projectId":{"type":"string","description":"the panel project's id"},`
	offsetProp = `"offset":{"type":"integer","minimum":0}`
)

// Operations are the tracker's operations: the reads, and with Writes the changes.
func (r *TaskReads) Operations() []Operation {
	list := func(ctx context.Context, actor auth.Principal, a listArgs) (any, error) {
		return r.List(ctx, actor, a.ProjectID, a.TaskQuery)
	}
	listProject := func(a listArgs) string { return a.ProjectID }
	ops := []Operation{
		operation("tracker_task", "Read one task of the project by its key: fields, description, comments, links.",
			schemaHead+`"key":{"type":"string","description":"the task key, e.g. SHOP-12"}},"required":["projectId","key"]}`,
			func(a taskArgs) string { return a.ProjectID },
			func(ctx context.Context, actor auth.Principal, a taskArgs) (any, error) {
				return r.Task(ctx, actor, a.ProjectID, a.Key)
			}),
		operation("tracker_search", "Search the project's tasks by key, number or a part of the title; newest change first.",
			schemaHead+`"query":{"type":"string","maxLength":200},"stage":{"type":"string"},`+offsetProp+`},"required":["projectId","query"]}`,
			listProject, list),
		operation("tracker_list", "List the project's tasks, optionally of one stage; the answer names the stages there are.",
			schemaHead+`"stage":{"type":"string"},`+offsetProp+`},"required":["projectId"]}`,
			listProject, list),
		operation("tracker_article", "Read a Knowledge Base article of the project's YouTrack project by its id.",
			schemaHead+`"id":{"type":"string","description":"the article id, e.g. SHOP-A-3"}},"required":["projectId","id"]}`,
			func(a articleArgs) string { return a.ProjectID },
			func(ctx context.Context, actor auth.Principal, a articleArgs) (any, error) {
				return r.Article(ctx, actor, a.ProjectID, a.ID)
			}),
	}
	if r.Writes != nil {
		ops = append(ops, r.Writes.operations()...)
	}
	return ops
}

type createArgs struct {
	ProjectID   string `json:"projectId"`
	Title       string `json:"title"`
	Description string `json:"description"`
	RequestKey  string `json:"requestKey"`
}

type commentArgs struct {
	ProjectID  string `json:"projectId"`
	Key        string `json:"key"`
	Text       string `json:"text"`
	RequestKey string `json:"requestKey"`
}

type stageArgs struct {
	ProjectID string `json:"projectId"`
	Key       string `json:"key"`
	Stage     string `json:"stage"`
}

func action[A any](name, description, schema string, project func(A) string, run func(context.Context, auth.Principal, A) (any, error)) Operation {
	op := operation(name, description, schema, project, run)
	op.Action, op.Permission = true, PermissionEditTasks
	return op
}

const requestKeyProp = `"requestKey":{"type":"string","maxLength":64,"description":"set a new one only to repeat a write on purpose"}`

// operations are the changes. The answer's status says whether the tracker has taken the change (applied), has not
// answered yet (queued: the same call later tells) or will not (refused).
func (w *TaskWrites) operations() []Operation {
	return []Operation{
		action("tracker_create", "Add a task to the project's tracker.",
			schemaHead+`"title":{"type":"string","maxLength":300},"description":{"type":"string"},`+requestKeyProp+`},"required":["projectId","title"]}`,
			func(a createArgs) string { return a.ProjectID },
			func(ctx context.Context, actor auth.Principal, a createArgs) (any, error) {
				return w.Create(ctx, actor, a.ProjectID, a.Title, a.Description, a.RequestKey)
			}),
		action("tracker_comment", "Add a comment to a task of the project.",
			schemaHead+`"key":{"type":"string"},"text":{"type":"string"},`+requestKeyProp+`},"required":["projectId","key","text"]}`,
			func(a commentArgs) string { return a.ProjectID },
			func(ctx context.Context, actor auth.Principal, a commentArgs) (any, error) {
				return w.Comment(ctx, actor, a.ProjectID, a.Key, a.Text, a.RequestKey)
			}),
		action("tracker_set_stage", "Move a task of the project to another stage. Stages that close a task are refused.",
			schemaHead+`"key":{"type":"string"},"stage":{"type":"string","description":"a stage as tracker_list names them"}},"required":["projectId","key","stage"]}`,
			func(a stageArgs) string { return a.ProjectID },
			func(ctx context.Context, actor auth.Principal, a stageArgs) (any, error) {
				return w.SetStage(ctx, actor, a.ProjectID, a.Key, a.Stage)
			}),
	}
}
