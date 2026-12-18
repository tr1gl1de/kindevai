package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/workflow/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KIN-480: the agents' decision requests.

var _ app.DecisionRepository = (*Repository)(nil)

const decisionCols = `id, task_id, project_id, execution_id, step_id, step_key, fence, runner_id, agent, session, kind, question,
	options, recommended, state, answer, answered_by, reason, created_at, expires_at, closed_at, resumed_fence, auto`

// CreateDecision stores a new request; created is false when its attempt (step, fence) already has one.
func (r *Repository) CreateDecision(ctx context.Context, d domain.Decision) (bool, error) {
	opts, err := json.Marshal(d.Request.Options)
	if err != nil {
		return false, fmt.Errorf("encoding decision options: %w", err)
	}
	res, err := db.Conn(ctx, r.db).ExecContext(ctx, `INSERT INTO decision_requests(`+decisionCols+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(step_id, fence) DO NOTHING`,
		d.ID, d.TaskID, d.ProjectID, d.ExecutionID, d.StepID, d.StepKey, d.Fence, d.RunnerID, d.Agent, d.Session,
		string(d.Request.Kind), d.Request.Question, string(opts), d.Request.Recommended, string(d.State), answerColumn(d), d.AnsweredBy,
		d.Reason, ts(d.CreatedAt), ts(d.ExpiresAt), nullTS(d.ClosedAt), d.ResumedFence, d.Auto)
	switch {
	case db.IsForeignKeyViolation(err):
		return false, fmt.Errorf("task %s: %w", d.TaskID, domain.ErrNotFound)
	case db.IsUniqueViolation(err):
		return false, nil // the step already has another open request (decision_requests_one_open): nothing is stored
	case err != nil:
		return false, fmt.Errorf("creating decision request: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("creating decision request: %w", err)
	}
	return n == 1, nil
}

// SaveDecision stores the request's state, answer and delivery; domain.ErrNotFound for an unknown id.
func (r *Repository) SaveDecision(ctx context.Context, d domain.Decision) error {
	res, err := db.Conn(ctx, r.db).ExecContext(ctx, `UPDATE decision_requests SET state = ?, answer = ?, answered_by = ?,
		reason = ?, closed_at = ?, resumed_fence = ?, auto = ? WHERE id = ?`, string(d.State), answerColumn(d), d.AnsweredBy, d.Reason,
		nullTS(d.ClosedAt), d.ResumedFence, d.Auto, d.ID)
	if err != nil {
		return fmt.Errorf("saving decision request %s: %w", d.ID, err)
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return fmt.Errorf("decision request %s: %w", d.ID, domain.ErrNotFound)
	}
	return nil
}

// Decision returns the request with id; domain.ErrNotFound.
func (r *Repository) Decision(ctx context.Context, id string) (domain.Decision, error) {
	ds, err := r.decisions(ctx, `WHERE id = ?`, id)
	if err != nil {
		return domain.Decision{}, err
	}
	if len(ds) == 0 {
		return domain.Decision{}, fmt.Errorf("decision request %s: %w", id, domain.ErrNotFound)
	}
	return ds[0], nil
}

// TaskDecisions returns the task's newest limit requests, newest first.
func (r *Repository) TaskDecisions(ctx context.Context, taskID string, limit int) ([]domain.Decision, error) {
	return r.decisions(ctx, `WHERE task_id = ? ORDER BY created_at DESC, fence DESC LIMIT ?`, taskID, limit)
}

// StepDecisions returns the step's newest limit requests, oldest first.
func (r *Repository) StepDecisions(ctx context.Context, stepID string, limit int) ([]domain.Decision, error) {
	ds, err := r.decisions(ctx, `WHERE step_id = ? ORDER BY fence DESC LIMIT ?`, stepID, limit)
	for i, j := 0, len(ds)-1; i < j; i, j = i+1, j-1 {
		ds[i], ds[j] = ds[j], ds[i]
	}
	return ds, err
}

// OpenDecisions returns at most limit open requests, the soonest to expire first.
func (r *Repository) OpenDecisions(ctx context.Context, limit int) ([]domain.Decision, error) {
	return r.decisions(ctx, `WHERE state = 'open' ORDER BY expires_at, id LIMIT ?`, limit)
}

// StepAutoDecisions counts all the step's requests answered with the agent's recommendation (KIN-482).
func (r *Repository) StepAutoDecisions(ctx context.Context, stepID string) (int, error) {
	var n int
	if err := db.Conn(ctx, r.db).QueryRowContext(ctx, `SELECT COUNT(*) FROM decision_requests WHERE step_id = ? AND auto = 1`,
		stepID).Scan(&n); err != nil {
		return 0, fmt.Errorf("counting the step's taken recommendations: %w", err)
	}
	return n, nil
}

func (r *Repository) decisions(ctx context.Context, where string, args ...any) ([]domain.Decision, error) {
	rows, err := db.Conn(ctx, r.db).QueryContext(ctx, `SELECT `+decisionCols+` FROM decision_requests `+where, args...)
	if err != nil {
		return nil, fmt.Errorf("reading decision requests: %w", err)
	}
	defer rows.Close()
	var out []domain.Decision
	for rows.Next() {
		var d domain.Decision
		var kind, state, opts, created, expires string
		var closed sql.NullString
		if err := rows.Scan(&d.ID, &d.TaskID, &d.ProjectID, &d.ExecutionID, &d.StepID, &d.StepKey, &d.Fence, &d.RunnerID, &d.Agent,
			&d.Session, &kind, &d.Request.Question, &opts, &d.Request.Recommended, &state, &d.Choice, &d.AnsweredBy, &d.Reason,
			&created, &expires, &closed, &d.ResumedFence, &d.Auto); err != nil {
			return nil, fmt.Errorf("reading decision request: %w", err)
		}
		d.Request.Kind, d.State = domain.DecisionKind(kind), domain.DecisionState(state)
		d.Choice, d.Text = splitAnswer(d.Choice)
		if err := json.Unmarshal([]byte(opts), &d.Request.Options); err != nil {
			return nil, fmt.Errorf("reading decision request %s options: %w", d.ID, err)
		}
		var err error
		if d.CreatedAt, err = parseTS(created); err == nil {
			if d.ExpiresAt, err = parseTS(expires); err == nil {
				d.ClosedAt, err = parseNullTS(closed)
			}
		}
		if err != nil {
			return nil, fmt.Errorf("reading decision request %s: %w", d.ID, err)
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading decision requests: %w", err)
	}
	return out, nil
}

// textAnswerPrefix marks an answer in the owner's own words (KIN-515) in the answer column. An option id is lowercase
// letters, digits, - or _, so it can never start with it: no migration is needed.
const textAnswerPrefix = "text:"

func answerColumn(d domain.Decision) string {
	if d.Text != "" {
		return textAnswerPrefix + d.Text
	}
	return d.Choice
}

func splitAnswer(col string) (choice, text string) {
	if rest, ok := strings.CutPrefix(col, textAnswerPrefix); ok {
		return "", rest
	}
	return col, ""
}
