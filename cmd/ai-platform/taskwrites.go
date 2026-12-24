package main

import (
	"context"
	"errors"
	"strings"
	"time"

	integrationsdb "github.com/tr1gl1de/kindevai/internal/integrations/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/youtrack"
	integrationsapp "github.com/tr1gl1de/kindevai/internal/integrations/app"
	integrations "github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	"github.com/tr1gl1de/kindevai/internal/platform/ratelimit"
	projects "github.com/tr1gl1de/kindevai/internal/projects/domain"
	trackerapp "github.com/tr1gl1de/kindevai/internal/tracker/app"
	tracker "github.com/tr1gl1de/kindevai/internal/tracker/domain"
)

// wireTaskWrites lets agents add tasks and comments and move tasks (KIN-649): YouTrack through the outbox and the
// write-back (nil sync: it is off), the built-in board through the tracker's own use cases. The tools join
// trk.TaskReads.Operations. Call it after newTaskReads, before msg.start.
func wireTaskWrites(inst *bootstrap.Installation, msg *messagingModule, integ *integrationsModule, trk *trackerModule,
	boards *integrationsapp.Boards, moves *integrationsapp.IssueMoves, sync *integrationsapp.IssueSync) {
	var articles *integrationsapp.ArticleReads
	if y, ok := trk.TaskReads.YouTrack.(*integrationsapp.YouTrackTasks); ok {
		articles = y.Articles
	}
	limit := ratelimit.New(ratelimit.Config{Burst: 10, Every: 6 * time.Second, MaxKeys: 10_000}, time.Now)
	w := &integrationsapp.TaskWrites{Boards: boards, Movers: trk.Projects.svc, Store: integrationsdb.New(inst.DB),
		Local: builtInTasks{trk.Service}, Articles: articles, Moves: moves, Sync: sync, Allow: limit.Allow}
	if sync != nil {
		client := &youtrack.Client{}
		w.Issues = &integrationsapp.IssueWriter{Connection: integ.Service, Client: client, Outbox: msg.Outbox,
			Topic: integrationsapp.TopicAgentCreateIssue, OnCreated: w.OnCreated, OnFailed: w.OnFailed}
		sync.Issues, sync.OnAgentRefused = client, w.OnRefusedComment
		msg.Outbox.Handle(integrationsapp.TopicAgentCreateIssue, w.HandleCreate)
		msg.Outbox.OnDead(integrationsapp.TopicAgentCreateIssue, w.HandleDead)
		msg.Outbox.OnRetry(integrationsapp.TopicAgentCreateIssue, w.HandleRetried)
	}
	trk.TaskReads.Writes = w
}

var _ integrationsapp.TaskWriter = builtInTasks{}

// writeError words the tracker's refusals as the port does.
func writeError(err error) error {
	var invalid *tracker.ValidationError
	switch {
	case errors.As(err, &invalid):
		return &integrations.ValidationError{Field: invalid.Field, Code: invalid.Code}
	case errors.Is(err, tracker.ErrNotFound):
		return integrations.ErrIssueNotFound
	case errors.Is(err, tracker.ErrForbidden):
		return integrations.ErrForbidden
	case errors.Is(err, tracker.ErrActiveTask):
		return &integrations.ValidationError{Field: "stage", Code: "task_active"}
	case errors.Is(err, tracker.ErrConflict):
		return &integrations.ValidationError{Field: "key", Code: "changed_meanwhile"}
	}
	return err
}

// Prepare gives a project nobody has opened its default board, as opening it would.
func (b builtInTasks) Prepare(ctx context.Context, p auth.Principal, projectID string) error {
	_, err := b.svc.Settings(ctx, trackerActor(p), projectID)
	if errors.Is(err, tracker.ErrNotFound) {
		return integrations.ErrNotFound
	}
	return err
}

// Create implements integrationsapp.TaskWriter: a card in the first column.
func (b builtInTasks) Create(ctx context.Context, p auth.Principal, projectID, title, description, requestKey string) (string, error) {
	d, err := b.svc.CreateIssue(ctx, trackerActor(p), trackerapp.CreateIssue{ProjectID: projectID,
		Input: tracker.IssueInput{Title: title, Description: description}, RequestKey: requestKey})
	if errors.Is(err, tracker.ErrNotFound) {
		return "", integrations.ErrNotFound
	}
	if err != nil {
		return "", writeError(err)
	}
	return d.Key, nil
}

// card finds a card of the project by its key; a key of another project is refused before the lookup.
func (b builtInTasks) card(ctx context.Context, a projects.Actor, projectID, key string) (trackerapp.IssueDetails, []tracker.Column, tracker.Settings, error) {
	var d trackerapp.IssueDetails
	st, err := b.svc.Settings(ctx, a, projectID)
	if errors.Is(err, tracker.ErrNotFound) {
		return d, nil, tracker.Settings{}, integrations.ErrNotFound
	}
	if err != nil {
		return d, nil, tracker.Settings{}, err
	}
	k, err := tracker.ParseIssueKey(strings.ToUpper(strings.TrimSpace(key)))
	if err != nil {
		return d, nil, st.Settings, integrations.ErrIssueNotFound
	}
	if k.Key != st.Settings.Key {
		return d, nil, st.Settings, integrations.ErrOtherProject
	}
	if d, err = b.svc.Issue(ctx, a, k.String()); err != nil {
		return d, nil, st.Settings, writeError(err)
	}
	if d.Issue.ProjectID != projectID {
		return d, nil, st.Settings, integrations.ErrOtherProject
	}
	return d, st.Columns, st.Settings, nil
}

// Comment implements integrationsapp.TaskWriter.
func (b builtInTasks) Comment(ctx context.Context, p auth.Principal, projectID, key, text string) (string, error) {
	a := trackerActor(p)
	d, _, _, err := b.card(ctx, a, projectID, key)
	if err != nil {
		return "", err
	}
	if _, err := b.svc.AddComment(ctx, a, d.Key, text); err != nil {
		return "", writeError(err)
	}
	return d.Key, nil
}

// SetStage implements integrationsapp.TaskWriter: the card goes to the end of the column. It never closes a card,
// never cancels its agent's task and never starts one.
func (b builtInTasks) SetStage(ctx context.Context, p auth.Principal, projectID, key, stage string) (string, bool, error) {
	a := trackerActor(p)
	d, cols, settings, err := b.card(ctx, a, projectID, key)
	if err != nil {
		return "", false, err
	}
	var to tracker.Column
	for _, c := range cols {
		if strings.EqualFold(c.Name, stage) {
			to = c
			break
		}
	}
	switch {
	case to.ID == "":
		return "", false, &integrations.ValidationError{Field: "stage", Code: "state_unknown"}
	case to.ID == d.Issue.ColumnID:
		return to.Name, false, nil
	case to.Category == tracker.CategoryDone:
		return "", false, &integrations.ValidationError{Field: "stage", Code: "closes_task"}
	case to.ID == settings.AutoRunColumnID:
		return "", false, &integrations.ValidationError{Field: "stage", Code: "starts_run"}
	}
	if _, err := b.svc.MoveIssue(ctx, a, d.Key, trackerapp.Move{ColumnID: to.ID, Version: d.Issue.Version}); err != nil {
		return "", false, writeError(err)
	}
	return to.Name, true, nil
}
