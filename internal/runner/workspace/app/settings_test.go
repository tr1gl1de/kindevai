package app

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/runner/workspace/domain"
)

// settingsGit reads settings files; its work branch forks elsewhere than the base's head (a continued branch).
type settingsGit struct {
	*fakeGit
	read    []string // the commits read
	files   []domain.SettingsFile
	readErr error
}

func (g *settingsGit) AddWorktree(ctx context.Context, mirror, dir, branch, baseSHA string) (string, string, error) {
	_, admin, err := g.fakeGit.AddWorktree(ctx, mirror, dir, branch, baseSHA)
	return "fork-sha", admin, err
}

func (g *settingsGit) ReadSettings(_ context.Context, mirror, commit string, paths []string, limit int) ([]domain.SettingsFile, error) {
	g.read = append(g.read, commit)
	if !slices.Equal(paths, domain.SettingsPaths) || limit != domain.MaxSettingsFile {
		return nil, errors.New("unexpected paths or limit")
	}
	return g.files, g.readErr
}

// AC (KIN-423): the repository's settings are read from the base branch's head (the fetched commit), not from the
// work branch or its worktree; a read error reports the files unreadable and prepares the workspace anyway.
func TestPrepareReadsSettingsFromTheBaseHead(t *testing.T) {
	t.Parallel()
	m, g, _, _ := newManager()
	sg := &settingsGit{fakeGit: g, files: []domain.SettingsFile{{Path: ".claude/settings.json", Present: true, Data: []byte("{}")}}}
	m.Git = sg
	p, err := m.Prepare(t.Context(), req())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(sg.read, []string{"base-sha"}) || p.BaseSHA != "fork-sha" {
		t.Fatalf("read %v, base %s", sg.read, p.BaseSHA)
	}
	if len(p.Settings) != 1 || string(p.Settings[0].Data) != "{}" {
		t.Fatalf("settings %+v", p.Settings)
	}

	m, g, _, _ = newManager()
	m.Git = &settingsGit{fakeGit: g, readErr: errors.New("git broke")}
	p, err = m.Prepare(t.Context(), req())
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Settings) != len(domain.SettingsPaths) {
		t.Fatalf("settings %+v", p.Settings)
	}
	for i, f := range p.Settings {
		if f.Path != domain.SettingsPaths[i] || !f.Present || f.Problem != domain.SettingsUnreadable {
			t.Fatalf("settings %+v", p.Settings)
		}
	}

	// A Git that cannot read settings: none are reported.
	m, _, _, _ = newManager()
	if p, err = m.Prepare(t.Context(), req()); err != nil || p.Settings != nil {
		t.Fatalf("%+v %v", p.Settings, err)
	}
}
