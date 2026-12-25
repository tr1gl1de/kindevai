package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode"

	orchhttp "github.com/tr1gl1de/kindevai/internal/orchestrator/adapters/httpapi"
	orchdb "github.com/tr1gl1de/kindevai/internal/orchestrator/adapters/sqlite"
	orchapp "github.com/tr1gl1de/kindevai/internal/orchestrator/app"
	orchdomain "github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	projectsapp "github.com/tr1gl1de/kindevai/internal/projects/app"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflowdomain "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// newOrchestrator wires the project orchestrator core (KIN-531): the project chat, the allowlisted actions and their
// audited decisions. Executors are not wired yet: an accepted action stays accepted until a later task runs it.
func newOrchestrator(d *sql.DB, projects *projectsapp.Service, audit *auditModule, logger *slog.Logger) (*orchhttp.Handler, *orchapp.Service) {
	svc := &orchapp.Service{
		Repo:   orchdb.New(d),
		Audit:  audit.Service,
		Tx:     db.Transactor{DB: d},
		Access: orchestratorAccess{projects},
		// KIN-652: the main chat over all the projects the person may manage.
		Projects: orchestratorAccess{projects},
		Tasks:    orchestratorTasks{d},
		Now:      time.Now,
		NewID:    rand.Text,
		Logger:   logger,
	}
	return &orchhttp.Handler{Service: svc, Logger: logger}, svc
}

// orchestratorAccess lets the Owner and the project's admin use the orchestrator (the projects context's CanManageAI).
type orchestratorAccess struct{ projects *projectsapp.Service }

func (a orchestratorAccess) CanManage(ctx context.Context, projectID, userID string) (bool, error) {
	return a.projects.CanManageAI(ctx, projectID, userID)
}

// orchestratorTasks answers which project a task belongs to.
type orchestratorTasks struct{ d *sql.DB }

func (t orchestratorTasks) ProjectOf(ctx context.Context, taskID string) (string, error) {
	var pid string
	err := db.Conn(ctx, t.d).QueryRowContext(ctx, `SELECT project_id FROM tasks WHERE id = ?`, taskID).Scan(&pid)
	if errors.Is(err, sql.ErrNoRows) {
		return "", orchdomain.ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("reading the task's project: %w", err)
	}
	return pid, nil
}

// InProject reads the project's tasks with one of these ids or request keys in one query (each list is one JSON parameter).
func (t orchestratorTasks) InProject(ctx context.Context, projectID string, ids, requestKeys []string) ([]orchdomain.TaskRef, error) {
	idList, err := json.Marshal(ids)
	if err != nil {
		return nil, fmt.Errorf("encoding task ids: %w", err)
	}
	keyList, err := json.Marshal(requestKeys)
	if err != nil {
		return nil, fmt.Errorf("encoding request keys: %w", err)
	}
	rows, err := db.Conn(ctx, t.d).QueryContext(ctx,
		`SELECT id, title, state, COALESCE(request_key, '') FROM tasks WHERE project_id = ?
		 AND (id IN (SELECT value FROM json_each(?)) OR request_key IN (SELECT value FROM json_each(?))) ORDER BY created_at, id`,
		projectID, string(idList), string(keyList))
	if err != nil {
		return nil, fmt.Errorf("reading the project's tasks: %w", err)
	}
	defer rows.Close() //nolint:errcheck // read-only
	var out []orchdomain.TaskRef
	for rows.Next() {
		var r orchdomain.TaskRef
		if err := rows.Scan(&r.ID, &r.Title, &r.State, &r.RequestKey); err != nil {
			return nil, fmt.Errorf("reading a task: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// orchestratorFinishPoster posts a task's finish summary into its project's chat (KIN-541 workflow.ChatPoster). It
// writes on the transaction in ctx and is idempotent on task/<id>/<kind>/<seq>.
type orchestratorFinishPoster struct{ svc *orchapp.Service }

func (p orchestratorFinishPoster) PostFinish(ctx context.Context, t workflowdomain.Task, n workflowapp.FinishNote) error {
	key := fmt.Sprintf("task/%s/%s/%s", t.ID, n.Kind, n.Seq)
	return p.svc.PostSystem(ctx, t.ProjectID, key, finishText(t, n), finishNotice(t, n))
}

// finishNotice is the summary as a code with parameters (KIN-572); an event without a code is its text only.
func finishNotice(t workflowdomain.Task, n workflowapp.FinishNote) orchdomain.Notice {
	var code orchdomain.NoticeCode
	switch n.Kind {
	case workflowapp.EventMerged:
		code = orchdomain.NoticeTaskMerged
	case workflowapp.EventCompleted:
		code = orchdomain.NoticeTaskCompleted
	case workflowapp.EventFailed:
		code = orchdomain.NoticeTaskFailed
	case workflowapp.EventPROpened:
		code = orchdomain.NoticePROpened
	default:
		return orchdomain.Notice{}
	}
	return orchdomain.TaskNotice(code, t.ID, n.PullRequest, t.Title, n.Summary)
}

// finishText is the same in English, for clients that do not know the code. It is plain text: the agent's summary is untrusted, so control characters go and the length is bounded.
func finishText(t workflowdomain.Task, n workflowapp.FinishNote) string {
	clean := func(s string) string {
		return strings.Map(func(r rune) rune {
			if unicode.IsControl(r) && r != '\n' {
				return ' '
			}
			return r
		}, s)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s: %s", clean(t.Title), n.Kind)
	if n.PullRequest > 0 {
		fmt.Fprintf(&b, " (PR #%d)", n.PullRequest)
	}
	if s := strings.TrimSpace(clean(n.Summary)); s != "" {
		r := []rune(s)
		if len(r) > workflowdomain.MaxSummary {
			r = r[:workflowdomain.MaxSummary]
		}
		b.WriteString("\n" + string(r))
	}
	return b.String()
}
