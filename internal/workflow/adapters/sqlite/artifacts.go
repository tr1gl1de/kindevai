package sqlite

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/workflow/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// Agent artifacts (KIN-131): rows of the files under <data>/artifacts/outputs.

var _ app.ArtifactRepository = (*Repository)(nil)

const artifactRowCols = `id, project_id, COALESCE(task_id, ''), step_id, fence, runner_id, COALESCE(message_id, ''), name, size, sha256, kind,
	content_type, created_at`

func scanAgentArtifact(row scanner) (domain.Artifact, error) {
	var a domain.Artifact
	var created string
	if err := row.Scan(&a.ID, &a.ProjectID, &a.TaskID, &a.StepID, &a.Fence, &a.RunnerID, &a.MessageID, &a.Name, &a.Size, &a.SHA256,
		&a.Kind, &a.ContentType, &created); err != nil {
		return a, err
	}
	var err error
	if a.CreatedAt, err = parseTS(created); err != nil {
		return a, fmt.Errorf("artifact %s: %w", a.ID, err)
	}
	return a, nil
}

func (r *Repository) agentArtifacts(ctx context.Context, q string, args ...any) ([]domain.Artifact, error) {
	rows, err := db.Conn(ctx, r.db).QueryContext(ctx, `SELECT `+artifactRowCols+` FROM agent_artifacts `+q, args...)
	if err != nil {
		return nil, fmt.Errorf("reading artifacts: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []domain.Artifact
	for rows.Next() {
		a, err := scanAgentArtifact(rows)
		if err != nil {
			return nil, fmt.Errorf("reading artifacts: %w", err)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// CreateArtifact inserts an artifact: domain.ErrNotFound when its task or project is gone, domain.ErrConflict when its attempt
// already holds the name.
func (r *Repository) CreateArtifact(ctx context.Context, a *domain.Artifact) error {
	_, err := db.Conn(ctx, r.db).ExecContext(ctx, `INSERT INTO agent_artifacts(id, project_id, task_id, step_id, fence,
		runner_id, message_id, name, size, sha256, kind, content_type, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		a.ID, a.ProjectID, nullStr(a.TaskID), a.StepID, a.Fence, a.RunnerID, nullStr(a.MessageID), a.Name, a.Size, a.SHA256,
		string(a.Kind), a.ContentType, ts(a.CreatedAt))
	switch {
	case db.IsForeignKeyViolation(err):
		return fmt.Errorf("task or project %s: %w", a.Dir(), domain.ErrNotFound)
	case db.IsUniqueViolation(err):
		return fmt.Errorf("artifact %q: %w", a.Name, domain.ErrConflict)
	case err != nil:
		return fmt.Errorf("creating artifact: %w", err)
	}
	return nil
}

// AgentArtifact returns one artifact (domain.ErrNotFound).
func (r *Repository) AgentArtifact(ctx context.Context, id string) (domain.Artifact, error) {
	out, err := r.agentArtifacts(ctx, `WHERE id = ?`, id)
	if err != nil {
		return domain.Artifact{}, err
	}
	if len(out) == 0 {
		return domain.Artifact{}, domain.ErrNotFound
	}
	return out[0], nil
}

// TaskAgentArtifacts returns the task's artifacts, newest first.
func (r *Repository) TaskAgentArtifacts(ctx context.Context, taskID string) ([]domain.Artifact, error) {
	return r.agentArtifacts(ctx, `WHERE task_id = ? ORDER BY created_at DESC, id DESC`, taskID)
}

// ProjectFiles returns the project's artifacts without a task, newest first.
func (r *Repository) ProjectFiles(ctx context.Context, projectID string) ([]domain.Artifact, error) {
	return r.agentArtifacts(ctx, `WHERE project_id = ? AND task_id IS NULL ORDER BY created_at DESC, id DESC`, projectID)
}

// AttemptArtifacts returns the artifacts of one attempt, oldest first.
func (r *Repository) AttemptArtifacts(ctx context.Context, stepID string, fence int64) ([]domain.Artifact, error) {
	return r.agentArtifacts(ctx, `WHERE step_id = ? AND fence = ? ORDER BY created_at, id`, stepID, fence)
}

// DeleteArtifact deletes an artifact's row (missing: nothing happens).
func (r *Repository) DeleteArtifact(ctx context.Context, id string) error {
	if _, err := db.Conn(ctx, r.db).ExecContext(ctx, `DELETE FROM agent_artifacts WHERE id = ?`, id); err != nil {
		return fmt.Errorf("deleting artifact: %w", err)
	}
	return nil
}

// ArtifactUsage is the size and count of every stored artifact.
func (r *Repository) ArtifactUsage(ctx context.Context) (int64, int64, error) {
	var n, files int64
	if err := db.Conn(ctx, r.db).QueryRowContext(ctx, `SELECT COALESCE(SUM(size), 0), COUNT(*) FROM agent_artifacts`).
		Scan(&n, &files); err != nil {
		return 0, 0, fmt.Errorf("summing artifacts: %w", err)
	}
	return n, files, nil
}

// ArtifactsBefore returns at most limit artifacts stored before `before`, oldest first.
func (r *Repository) ArtifactsBefore(ctx context.Context, before time.Time, limit int) ([]domain.Artifact, error) {
	return r.agentArtifacts(ctx, `WHERE created_at < ? ORDER BY created_at, id LIMIT ?`, ts(before), limit)
}

// ArtifactIDs reports which of ids still have a row.
func (r *Repository) ArtifactIDs(ctx context.Context, ids []string) (map[string]bool, error) {
	out := map[string]bool{}
	for len(ids) > 0 {
		n := min(len(ids), 500)
		if err := r.knownArtifactIDs(ctx, ids[:n], out); err != nil {
			return nil, err
		}
		ids = ids[n:]
	}
	return out, nil
}

func (r *Repository) knownArtifactIDs(ctx context.Context, ids []string, out map[string]bool) error {
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := db.Conn(ctx, r.db).QueryContext(ctx, `SELECT id FROM agent_artifacts WHERE id IN (?`+
		strings.Repeat(", ?", len(ids)-1)+`)`, args...)
	if err != nil {
		return fmt.Errorf("reading artifact ids: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return fmt.Errorf("reading artifact ids: %w", err)
		}
		out[id] = true
	}
	return rows.Err()
}
