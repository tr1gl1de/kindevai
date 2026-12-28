package app

import (
	"context"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// Artifacts by their id alone (KIN-706), for a caller that names neither the task nor the project.

// ArtifactProject names the project of an artifact, without any check of who asks.
func (s *Service) ArtifactProject(ctx context.Context, id string) (string, error) {
	if err := s.artifactsOn(); err != nil {
		return "", err
	}
	a, err := s.Artifacts.AgentArtifact(ctx, id)
	return a.ProjectID, err
}

// OpenArtifactByID opens a task's artifact as OpenArtifact does and a project's file as OpenProjectFile does, each with
// its own rights (domain.ErrNotFound otherwise). Client names the program the download is for; it is audited.
func (s *Service) OpenArtifactByID(ctx context.Context, p auth.Principal, id string, client ArtifactClient) (ArtifactDownload, error) {
	if err := s.artifactsOn(); err != nil {
		return ArtifactDownload{}, err
	}
	a, err := s.Artifacts.AgentArtifact(ctx, id)
	if err != nil {
		return ArtifactDownload{}, err
	}
	var d ArtifactDownload
	if a.TaskID == "" {
		d, err = s.OpenProjectFile(ctx, p, a.ProjectID, a.ID)
	} else {
		d, err = s.OpenArtifact(ctx, p, a.TaskID, a.ID)
	}
	d.Client = client
	return d, err
}

// ProjectTaskArtifacts is TaskArtifacts for a task of this very project; any other task is domain.ErrNotFound.
func (s *Service) ProjectTaskArtifacts(ctx context.Context, p auth.Principal, projectID, taskID string) ([]domain.Artifact, error) {
	t, err := s.artifactTask(ctx, p, taskID)
	if err != nil {
		return nil, err
	}
	if t.ProjectID != projectID {
		return nil, domain.ErrNotFound
	}
	return s.taskArtifacts(ctx, t.ID)
}
