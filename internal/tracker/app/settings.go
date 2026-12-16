package app

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"maps"
	"slices"
	"strconv"
	"strings"

	projects "github.com/tr1gl1de/kindevai/internal/projects/domain"
	"github.com/tr1gl1de/kindevai/internal/tracker/domain"
)

// TrackerSettings is a project's tracker configuration with its columns.
type TrackerSettings struct {
	Settings  domain.Settings
	Columns   []domain.Column
	Counts    map[string]int
	KeyLocked bool
	// Version is the optimistic token of PUT: a hash of the settings and the columns, so card changes on a busy
	// board do not make an open settings form stale.
	Version int64
}

// ColumnInput is one column of a settings update; ID "" adds a column.
type ColumnInput struct {
	ID       string
	Name     string
	Category domain.Category
	WIPLimit int
}

// SettingsUpdate is PUT /api/projects/{id}/tracker; Version is TrackerSettings.Version as read (required).
type SettingsUpdate struct {
	Version         int64
	Provider        domain.Provider
	Key             string
	AutoRunColumnID string
	StateMap        map[string]domain.Category
	Columns         []ColumnInput
}

// Settings is GET /api/projects/{id}/tracker (any project member).
func (s *Service) Settings(ctx context.Context, a projects.Actor, projectID string) (TrackerSettings, error) {
	p, err := s.open(ctx, a, projectID)
	if err != nil {
		return TrackerSettings{}, err
	}
	return s.trackerSettings(ctx, p.settings)
}

func (s *Service) trackerSettings(ctx context.Context, st domain.Settings) (TrackerSettings, error) {
	cols, err := s.Repo.Columns(ctx, st.ProjectID)
	if err != nil {
		return TrackerSettings{}, err
	}
	counts, err := s.Repo.ColumnCounts(ctx, st.ProjectID)
	if err != nil {
		return TrackerSettings{}, err
	}
	total := 0
	for _, n := range counts {
		total += n
	}
	return TrackerSettings{Settings: st, Columns: cols, Counts: counts, KeyLocked: total > 0,
		Version: settingsToken(st, cols)}, nil
}

// settingsToken hashes what PUT replaces; it fits a JavaScript number (53 bits) and is never 0.
func settingsToken(st domain.Settings, cols []domain.Column) int64 {
	h := fnv.New64a()
	fmt.Fprintf(h, "%s|%s|%s|", st.Provider, st.Key, st.AutoRunColumnID)
	for _, k := range slices.Sorted(maps.Keys(st.StateMap)) {
		fmt.Fprintf(h, "%s=%s;", k, st.StateMap[k])
	}
	for _, c := range cols {
		fmt.Fprintf(h, "|%s:%q:%d:%s:%d", c.ID, c.Name, c.Position, c.Category, c.WIPLimit)
	}
	return int64(h.Sum64()&(1<<53-1)) | 1
}

// UpdateSettings is PUT /api/projects/{id}/tracker: the Owner and the project admin change the key (only while the
// project has no cards), the columns (left-out columns are deleted, only empty ones), the auto-run column, the
// state map and the provider (only while the project has no active agent tasks, owner decision §12-3). While the
// provider is and stays YouTrack the rest cannot change (domain.ErrNotLocalTracker).
func (s *Service) UpdateSettings(ctx context.Context, a projects.Actor, projectID string, in SettingsUpdate) (TrackerSettings, error) {
	var out TrackerSettings
	err := s.inTx(ctx, func(ctx context.Context) error {
		p, err := s.open(ctx, a, projectID)
		if err != nil {
			return err
		}
		if !p.access.CanManageTracker() {
			return domain.ErrForbidden
		}
		cur, err := s.trackerSettings(ctx, p.settings)
		if err != nil {
			return err
		}
		if in.Version == 0 {
			return &domain.ValidationError{Field: "version", Code: "version_required"}
		}
		if in.Version != cur.Version {
			return domain.ErrConflict
		}
		cols, colsChanged, err := s.nextColumns(projectID, cur, in.Columns)
		// An archive keeps its board as it is, whatever else is wrong with the change (KIN-261); only the switch back
		// to the board gets through.
		if p.archived() && (in.Provider == "" || in.Provider == p.settings.Provider) && (err != nil || colsChanged ||
			settingsChanged(p.settings, domain.Settings{Key: domain.Key(strings.TrimSpace(in.Key)),
				AutoRunColumnID: in.AutoRunColumnID, StateMap: in.StateMap})) {
			return domain.ErrNotLocalTracker
		}
		if err != nil {
			return err
		}
		next := p.settings
		key, err := domain.ParseKey(strings.TrimSpace(in.Key))
		if err != nil {
			return err
		}
		if key != next.Key {
			if cur.KeyLocked {
				return domain.ErrKeyLocked
			}
			if _, err := s.Repo.SettingsByKey(ctx, key); err == nil {
				return domain.ErrKeyTaken
			} else if !errors.Is(err, domain.ErrNotFound) {
				return err
			}
		}
		next.Key = key
		if in.Provider != "" {
			next.Provider = in.Provider
		}
		switched := next.Provider != p.settings.Provider
		if switched {
			if err := s.checkNoActiveTasks(ctx, projectID); err != nil {
				return err
			}
		}
		next.AutoRunColumnID = in.AutoRunColumnID
		if next.AutoRunColumnID != "" && !containsColumn(cols, next.AutoRunColumnID) {
			return &domain.ValidationError{Field: "autoRunColumnId", Code: "column_unknown"}
		}
		next.StateMap = in.StateMap
		if next.StateMap == nil {
			next.StateMap = map[string]domain.Category{}
		}
		next.UpdatedAt = s.Now()
		if err := next.Validate(); err != nil {
			return err
		}
		if colsChanged {
			// the auto-run column may be a new one: save the columns first, without the old auto-run reference
			// if that column goes.
			if err := s.Repo.SaveColumns(ctx, projectID, cols); err != nil {
				return err
			}
			if err := s.audit(ctx, a, KindColumnChanged, projectID, "project:"+projectID,
				map[string]string{"columns": columnNames(cols)}); err != nil {
				return err
			}
		}
		if err := s.Repo.SaveSettings(ctx, &next); err != nil {
			return err
		}
		if switched {
			if err := s.audit(ctx, a, KindProviderSwitched, projectID, "project:"+projectID,
				map[string]string{"from": string(p.settings.Provider), "to": string(next.Provider)}); err != nil {
				return err
			}
		}
		if settingsChanged(p.settings, next) {
			if err := s.audit(ctx, a, KindSettingsChanged, projectID, "project:"+projectID,
				map[string]string{"key": string(next.Key), "autoRunColumnId": next.AutoRunColumnID}); err != nil {
				return err
			}
		}
		out, err = s.trackerSettings(ctx, next)
		return err
	})
	return out, err
}

// UsesYouTrack reports whether the project's tracker is YouTrack; a project without tracker settings yet counts as
// YouTrack (ensureSettings picks it for a linked project).
func (s *Service) UsesYouTrack(ctx context.Context, projectID string) (bool, error) {
	st, err := s.Repo.Settings(ctx, projectID)
	if errors.Is(err, domain.ErrNotFound) {
		return true, nil
	}
	return st.Provider != domain.ProviderLocal, err
}

// UseYouTrack makes YouTrack the project's tracker because a YouTrack project is being linked to it (RFC §3.3), under
// the rules of a provider switch: Owner or project admin, no active agent tasks (domain.ErrActiveTasks).
func (s *Service) UseYouTrack(ctx context.Context, a projects.Actor, projectID string) error {
	return s.inTx(ctx, func(ctx context.Context) error {
		p, err := s.open(ctx, a, projectID)
		if err != nil {
			return err
		}
		if !p.access.CanManageTracker() {
			return domain.ErrForbidden
		}
		if p.settings.Provider == domain.ProviderYouTrack {
			return nil
		}
		if err := s.checkNoActiveTasks(ctx, projectID); err != nil {
			return err
		}
		from := p.settings.Provider
		p.settings.Provider, p.settings.UpdatedAt = domain.ProviderYouTrack, s.Now()
		if err := s.Repo.SaveSettings(ctx, &p.settings); err != nil {
			return err
		}
		return s.audit(ctx, a, KindProviderSwitched, projectID, "project:"+projectID,
			map[string]string{"from": string(from), "to": string(domain.ProviderYouTrack)})
	})
}

// CheckUseYouTrack answers UseYouTrack's refusals (not allowed, active agent tasks) without switching the tracker
// (KIN-452: linking a project asks for a step-up only after them).
func (s *Service) CheckUseYouTrack(ctx context.Context, a projects.Actor, projectID string) error {
	return s.inTx(ctx, func(ctx context.Context) error {
		p, err := s.open(ctx, a, projectID)
		if err != nil {
			return err
		}
		if !p.access.CanManageTracker() {
			return domain.ErrForbidden
		}
		if p.settings.Provider == domain.ProviderYouTrack {
			return nil
		}
		return s.checkNoActiveTasks(ctx, projectID)
	})
}

func (s *Service) checkNoActiveTasks(ctx context.Context, projectID string) error {
	if s.Workflow == nil {
		return domain.ErrWorkflowUnavailable
	}
	active, err := s.Workflow.ActiveTasks(ctx, projectID)
	if err != nil {
		return err
	}
	if len(active) > 0 {
		return domain.ErrActiveTasks
	}
	return nil
}

func settingsChanged(a, b domain.Settings) bool {
	if a.Key != b.Key || a.AutoRunColumnID != b.AutoRunColumnID || len(a.StateMap) != len(b.StateMap) {
		return true
	}
	for k, v := range a.StateMap {
		if b.StateMap[k] != v {
			return true
		}
	}
	return false
}

func containsColumn(cols []domain.Column, id string) bool {
	for _, c := range cols {
		if c.ID == id {
			return true
		}
	}
	return false
}

func columnNames(cols []domain.Column) string {
	names := make([]string, len(cols))
	for i, c := range cols {
		names[i] = c.Name + " (" + string(c.Category) + ", wip " + strconv.Itoa(c.WIPLimit) + ")"
	}
	return strings.Join(names, "; ")
}

// nextColumns builds the new board from the request: positions follow the list; unknown ids are refused; a
// left-out column must be empty.
func (s *Service) nextColumns(projectID string, cur TrackerSettings, in []ColumnInput) ([]domain.Column, bool, error) {
	byID := make(map[string]domain.Column, len(cur.Columns))
	for _, c := range cur.Columns {
		byID[c.ID] = c
	}
	out := make([]domain.Column, 0, len(in))
	kept := map[string]bool{}
	for n, c := range in {
		col := domain.Column{ID: c.ID, ProjectID: projectID, Name: strings.TrimSpace(c.Name), Position: n,
			Category: c.Category, WIPLimit: c.WIPLimit, CreatedAt: s.Now()}
		if c.ID == "" {
			col.ID = s.NewID()
		} else {
			old, ok := byID[c.ID]
			if !ok || kept[c.ID] {
				return nil, false, &domain.ValidationError{Field: "columns", Code: "column_unknown"}
			}
			kept[c.ID] = true
			col.CreatedAt = old.CreatedAt
		}
		out = append(out, col)
	}
	if err := domain.ValidateColumns(out); err != nil {
		return nil, false, err
	}
	for _, c := range cur.Columns {
		if !kept[c.ID] && cur.Counts[c.ID] > 0 {
			return nil, false, domain.ErrColumnNotEmpty
		}
	}
	changed := len(out) != len(cur.Columns)
	for i, c := range out {
		if !changed {
			o := cur.Columns[i]
			changed = o.ID != c.ID || o.Name != c.Name || o.Category != c.Category || o.WIPLimit != c.WIPLimit
		}
	}
	return out, changed, nil
}
