package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"time"

	alertstg "github.com/tr1gl1de/kindevai/internal/alerts/adapters/telegram"
	alertsapp "github.com/tr1gl1de/kindevai/internal/alerts/app"
	alerts "github.com/tr1gl1de/kindevai/internal/alerts/domain"
	integrationsapp "github.com/tr1gl1de/kindevai/internal/integrations/app"
	integrations "github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/workflow/adapters/attachfs"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// documentUploadTimeout bounds one Telegram upload of returned files (≤ 50 MiB: about 2.3 Mbit/s at the least).
const documentUploadTimeout = 3 * time.Minute

// topicTimeouts are the outbox's longer delivery timeouts: the Telegram file uploads, and the test of a new GitHub App,
// which asks about every repository and ends by itself at integrations.CheckTimeout (KIN-613).
func topicTimeouts() map[string]time.Duration {
	return map[string]time.Duration{alertsapp.TopicTelegramSendDocument: documentUploadTimeout,
		integrationsapp.TopicGitHubCandidateCheck: integrations.CheckTimeout + 10*time.Second}
}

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
	return art, taskID != "" && art.TaskID == taskID, nil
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
	f, err := a.files.Open(art.Dir(), art.ID)
	if errors.Is(err, fs.ErrNotExist) {
		return alertstg.ArtifactFile{}, alertstg.ErrArtifactGone
	}
	if err != nil {
		return alertstg.ArtifactFile{}, err
	}
	// The upload declares the stored size: a file that changed on disk is skipped rather than retried in vain.
	sf, ok := f.(interface{ Stat() (fs.FileInfo, error) })
	if !ok {
		_ = f.Close()
		return alertstg.ArtifactFile{}, errors.New("artifact file without a size")
	}
	if st, err := sf.Stat(); err != nil || st.Size() != art.Size {
		_ = f.Close()
		return alertstg.ArtifactFile{}, alertstg.ErrArtifactGone
	}
	return alertstg.ArtifactFile{Name: art.Name, Size: art.Size, Body: f}, nil
}
