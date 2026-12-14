package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// The pull requests of a task over several repositories name each other (KIN-326): whoever reads one on GitHub sees that it is
// a part, and in which order the parts are merged. The list is a section of the body between two marks; what people write
// around it stays. It is written again whenever another pull request of the task opens. A missing link harms nothing, so a
// failure is only recorded.

// TopicPullRequestLinks writes the section of one pull request.
const TopicPullRequestLinks = "workflow.pull_request_links"

// KindPullRequestLinksFailed: the links between a task's pull requests could not be written.
const KindPullRequestLinksFailed = "workflow.pull_request_links_failed"

// PullRequestSection is the text of the platform's section in a pull request's body.
type PullRequestSection struct {
	ProjectID  string
	Repository string
	Number     int
	Text       string
}

// PullRequestSections is the integrations context's GitHub App as the links need it.
type PullRequestSections interface {
	// SetPullRequestSection puts the text between the platform's marks, replacing the one there before. An error marked
	// messaging.Permanent cannot be fixed by retrying.
	SetPullRequestSection(ctx context.Context, s PullRequestSection) error
}

// queueLinks has every open pull request of the execution updated after one of them opened. Call it in the transaction that
// recorded it.
func (s *Service) queueLinks(ctx context.Context, executionID string) error {
	if s.PullSections == nil || s.Outbox == nil {
		return nil
	}
	_, _, arts, err := s.mergeScope(ctx, executionID)
	if err != nil || !domain.SeveralRepositories(arts) {
		return err
	}
	var open []string
	for _, a := range arts {
		if a.State == domain.ArtifactOpen {
			open = append(open, a.Repository+"#"+strconv.Itoa(a.PRNumber))
		}
	}
	if len(open) < 2 {
		return nil
	}
	for _, a := range arts {
		if a.State != domain.ArtifactOpen {
			continue
		}
		// The set of open pull requests is in the key: a pull request opened again after a CI fix round changes nothing.
		key := hashKey("pull-request-links/", append([]string{executionID, a.Repository, a.Branch}, open...)...)
		if err := s.enqueue(ctx, TopicPullRequestLinks, key, "pull-request-links/"+executionID,
			pullRequestPayload{ExecutionID: executionID, Repository: a.Repository, Branch: a.Branch}); err != nil {
			return err
		}
	}
	return nil
}

// HandlePullRequestLinks is the outbox handler of TopicPullRequestLinks. The text comes from the change set as it is now, so a
// late delivery writes nothing old.
func (s *Service) HandlePullRequestLinks(ctx context.Context, d messaging.Delivery) error {
	var p pullRequestPayload
	if err := json.Unmarshal(d.Payload, &p); err != nil || p.ExecutionID == "" {
		return messaging.Permanent(errors.New("malformed pull request links payload"))
	}
	if s.PullSections == nil {
		return errors.New("pull request links are not configured")
	}
	var sec PullRequestSection
	var taskID string
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		_, t, arts, err := s.mergeScope(ctx, p.ExecutionID)
		if err != nil {
			return err
		}
		i := indexArtifact(arts, domain.GitArtifact{Repository: p.Repository, Branch: p.Branch})
		if i < 0 || arts[i].State != domain.ArtifactOpen {
			return nil
		}
		repos, err := s.repositories(ctx, t.ProjectID)
		if err != nil {
			return err
		}
		taskID = t.ID
		sec = PullRequestSection{ProjectID: t.ProjectID, Repository: arts[i].Repository, Number: arts[i].PRNumber,
			Text: pullRequestLinks(arts, i, repos)}
		return nil
	})
	if errors.Is(err, domain.ErrNotFound) || err == nil && sec.Number == 0 {
		return nil // deleted meanwhile, or closed
	}
	if err != nil {
		return err
	}
	if err := s.PullSections.SetPullRequestSection(ctx, sec); err != nil {
		if !messaging.IsPermanent(err) && d.Attempt < maxLinkAttempts {
			return err
		}
		return s.Tx.InTx(ctx, func(ctx context.Context) error {
			return s.record(ctx, auditapp.Entry{Actor: auditapp.System(), Kind: KindPullRequestLinksFailed, ProjectID: sec.ProjectID,
				Subject: auditSubjectTaskPrefix + taskID, Details: map[string]string{"repository": sec.Repository,
					"pullRequest": strconv.Itoa(sec.Number), "error": cutRunes(err.Error(), maxLinkError)}})
		})
	}
	return nil
}

// maxLinkAttempts: then the links are given up, without a dead message for the Owner to look at.
const maxLinkAttempts = 5

// maxLinkError bounds the recorded reason (characters).
const maxLinkError = 300

// pullRequestLinks lists the task's pull requests in merge order for the one at self. A repository that is not known to be
// private shows only those of public repositories: the name of a private one must not get out through it.
func pullRequestLinks(arts []domain.GitArtifact, self int, repos []domain.RepositoryInfo) string {
	public := map[string]*bool{}
	for _, r := range repos {
		public[strings.ToLower(r.Name)] = r.Public
	}
	visibility := func(a domain.GitArtifact) *bool { return public[strings.ToLower(a.Repository)] }
	here := visibility(arts[self])
	private := here != nil && !*here
	var b strings.Builder
	b.WriteString("This task changes several repositories. Kindevai merges its pull requests in this order, once CI is green on all of them:\n\n")
	hidden := 0
	for i, a := range arts {
		v := visibility(a)
		switch {
		case i == self:
			fmt.Fprintf(&b, "%d. **this pull request**\n", i+1)
		case !private && (v == nil || !*v):
			hidden++
			fmt.Fprintf(&b, "%d. a pull request in another repository\n", i+1)
		case a.State == domain.ArtifactOpen:
			fmt.Fprintf(&b, "%d. %s#%d\n", i+1, a.Repository, a.PRNumber)
		default:
			fmt.Fprintf(&b, "%d. %s (not open yet)\n", i+1, a.Repository)
		}
	}
	if hidden > 0 {
		b.WriteString("\nRepositories that are not public are not named here.\n")
	}
	return b.String()
}
