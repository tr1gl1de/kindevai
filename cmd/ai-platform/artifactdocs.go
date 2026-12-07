package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"

	alertstg "github.com/tr1gl1de/kindevai/internal/alerts/adapters/telegram"
	alerts "github.com/tr1gl1de/kindevai/internal/alerts/domain"
	"github.com/tr1gl1de/kindevai/internal/workflow/adapters/attachfs"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// artifactDocs gives the Alert Center and its Telegram document sender the workflow's stored artifacts (KIN-134):
// their names and sizes, and their files opened read-only.
type artifactDocs struct {
	repo  workflowapp.ArtifactRepository
	files attachfs.Store
}

// artifact is the stored artifact when it belongs to the task (ok false when gone or another task's).
func (a artifactDocs) artifact(ctx context.Context, taskID, id string) (workflow.Artifact, bool, error) {
	art, err := a.repo.AgentArtifact(ctx, id)
	if errors.Is(err, workflow.ErrNotFound) {
		return art, false, nil
	}
	if err != nil {
		return art, false, err
	}
	return art, art.TaskID == taskID, nil
}

// TaskArtifacts implements alertsapp.ArtifactCatalog.
func (a artifactDocs) TaskArtifacts(ctx context.Context, taskID string, ids []string) ([]alerts.DocumentFile, error) {
	var out []alerts.DocumentFile
	for _, id := range ids {
		art, ok, err := a.artifact(ctx, taskID, id)
		if err != nil {
			return nil, fmt.Errorf("loading artifact: %w", err)
		}
		if ok {
			out = append(out, alerts.DocumentFile{ID: art.ID, Name: art.Name, Size: art.Size})
		}
	}
	return out, nil
}

// OpenArtifact implements alertstg.Files.
func (a artifactDocs) OpenArtifact(ctx context.Context, taskID, id string) (alertstg.ArtifactFile, error) {
	art, ok, err := a.artifact(ctx, taskID, id)
	if err != nil {
		return alertstg.ArtifactFile{}, fmt.Errorf("loading artifact: %w", err)
	}
	if !ok {
		return alertstg.ArtifactFile{}, alertstg.ErrArtifactGone
	}
	f, err := a.files.Open(art.TaskID, art.ID)
	if errors.Is(err, fs.ErrNotExist) {
		return alertstg.ArtifactFile{}, alertstg.ErrArtifactGone
	}
	if err != nil {
		return alertstg.ArtifactFile{}, err
	}
	return alertstg.ArtifactFile{Name: art.Name, Size: art.Size, Body: f}, nil
}
