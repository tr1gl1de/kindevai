package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// Project files (KIN-699, KB KIN-A-29): files the project's chat returned, artifacts that belong to the project and to
// no task. Whoever may use that chat (the Owner and the project's admins) lists and downloads them; for everyone else
// they do not exist. There are no share links to them. They go with their project, or with the retention.

// ProjectFile is a file to store for a project. Attempt is the run that wrote it: the limits per attempt and the
// uniqueness of names count over it.
type ProjectFile struct {
	ProjectID string
	Attempt   ArtifactAttempt
	Name      string // untrusted; stored as a base name, made unique in the attempt
	Data      []byte
	// Current fails (domain.ErrStaleFence) once the attempt may no longer store files. Required: the run belongs to the
	// calling context, which alone knows. It is asked first and again in the transaction that stores the row.
	Current func(context.Context) error
}

// StoreProjectFile stores a file for a project, under the limits, quota and typing of every artifact
// (*domain.ArtifactError refuses it; domain.ErrNotFound: no such project). Storing the same file of an attempt again
// returns the stored one. Trusted: the caller authorised the run.
func (s *Service) StoreProjectFile(ctx context.Context, f ProjectFile) (domain.Artifact, error) {
	if f.ProjectID == "" || f.Attempt.Step == "" || f.Current == nil {
		return domain.Artifact{}, errors.New("workflow: a project file needs its project, attempt and check")
	}
	if len(f.Data) == 0 {
		return domain.Artifact{}, &domain.ArtifactError{Code: domain.ArtifactEmpty}
	}
	sum := sha256.Sum256(f.Data)
	m := ArtifactManifest{Name: f.Name, Size: int64(len(f.Data)), SHA256: hex.EncodeToString(sum[:])}
	return s.storeArtifact(ctx, f.Attempt, m, bytes.NewReader(f.Data), func(ctx context.Context) (artifactPlace, error) {
		return artifactPlace{project: f.ProjectID}, f.Current(ctx)
	})
}

// mayReadProjectFiles: domain.ErrNotFound unless p is the Owner or the project's admin (CanManageAI).
func (s *Service) mayReadProjectFiles(ctx context.Context, p auth.Principal, projectID string) error {
	err := s.mayManage(ctx, p, projectID)
	if errors.Is(err, ErrForbidden) {
		return domain.ErrNotFound
	}
	return err
}

// ProjectFiles lists the project's files, newest first (none when artifacts are off).
func (s *Service) ProjectFiles(ctx context.Context, p auth.Principal, projectID string) ([]domain.Artifact, error) {
	if err := s.mayReadProjectFiles(ctx, p, projectID); err != nil {
		return nil, err
	}
	if s.artifactsOn() != nil {
		return nil, nil
	}
	return s.Artifacts.ProjectFiles(ctx, projectID)
}

// OpenProjectFile opens a project's file like OpenArtifact opens a task's: the caller records the download and closes
// File. A task's artifact is not a project file (domain.ErrNotFound).
func (s *Service) OpenProjectFile(ctx context.Context, p auth.Principal, projectID, id string) (ArtifactDownload, error) {
	if err := s.mayReadProjectFiles(ctx, p, projectID); err != nil {
		return ArtifactDownload{}, err
	}
	if err := s.artifactsOn(); err != nil {
		return ArtifactDownload{}, err
	}
	a, err := s.Artifacts.AgentArtifact(ctx, id)
	if err != nil {
		return ArtifactDownload{}, err
	}
	if a.TaskID != "" || a.ProjectID != projectID {
		return ArtifactDownload{}, domain.ErrNotFound
	}
	return s.openArtifact(p, a)
}
