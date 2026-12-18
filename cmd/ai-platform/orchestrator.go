package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	orchhttp "github.com/tr1gl1de/kindevai/internal/orchestrator/adapters/httpapi"
	orchdb "github.com/tr1gl1de/kindevai/internal/orchestrator/adapters/sqlite"
	orchapp "github.com/tr1gl1de/kindevai/internal/orchestrator/app"
	orchdomain "github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	projectsapp "github.com/tr1gl1de/kindevai/internal/projects/app"
)

// newOrchestrator wires the project orchestrator core (KIN-531): the project chat, the allowlisted actions and their
// audited decisions. Executors are not wired yet: an accepted action stays accepted until a later task runs it.
func newOrchestrator(d *sql.DB, projects *projectsapp.Service, audit *auditModule, logger *slog.Logger) *orchhttp.Handler {
	svc := &orchapp.Service{
		Repo:   orchdb.New(d),
		Audit:  audit.Service,
		Tx:     db.Transactor{DB: d},
		Access: orchestratorAccess{projects},
		Tasks:  orchestratorTasks{d},
		Now:    time.Now,
		NewID:  rand.Text,
	}
	return &orchhttp.Handler{Service: svc, Logger: logger}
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
