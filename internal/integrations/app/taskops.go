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
	// Handle takes the arguments as the model sent them. The caller has to check that "projectId" is within the scope
	// of its token or chat before calling; Handle checks the actor's own rights.
	Handle func(ctx context.Context, actor auth.Principal, args json.RawMessage) (any, error)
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

// Operations are the tracker's read operations.
func (r *TaskReads) Operations() []Operation {
	list := func(ctx context.Context, actor auth.Principal, a listArgs) (any, error) {
		return r.List(ctx, actor, a.ProjectID, a.TaskQuery)
	}
	listProject := func(a listArgs) string { return a.ProjectID }
	return []Operation{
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
}
