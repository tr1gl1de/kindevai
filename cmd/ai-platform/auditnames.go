package main

import (
	"context"
	"database/sql"

	approvalsdb "github.com/tr1gl1de/kindevai/internal/approvals/adapters/sqlite"
	runnersdb "github.com/tr1gl1de/kindevai/internal/runners/adapters/sqlite"
	workflowdb "github.com/tr1gl1de/kindevai/internal/workflow/adapters/sqlite"
)

// auditNames names the runners (hostname), tasks (title) and approvals (their task's title) of an audit page
// (KIN-204) with one batched query each (db.Lookup, KIN-181). The audit view is Owner-only, like runner names elsewhere.
type auditNames struct {
	runners   *runnersdb.Repository
	tasks     *workflowdb.Repository
	approvals *approvalsdb.Repository
}

func newAuditNames(d *sql.DB) auditNames {
	return auditNames{runners: runnersdb.New(d), tasks: workflowdb.New(d), approvals: approvalsdb.New(d)}
}

func (n auditNames) RunnerNames(ctx context.Context, ids []string) (map[string]string, error) {
	return n.runners.Hostnames(ctx, ids)
}

func (n auditNames) TaskTitles(ctx context.Context, ids []string) (map[string]string, error) {
	return n.tasks.TaskTitles(ctx, ids)
}

func (n auditNames) ApprovalTitles(ctx context.Context, ids []string) (map[string]string, error) {
	return n.approvals.TaskTitles(ctx, ids)
}
