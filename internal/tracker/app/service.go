package app

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	projects "github.com/tr1gl1de/kindevai/internal/projects/domain"
	"github.com/tr1gl1de/kindevai/internal/tracker/domain"
)

// Service implements the local tracker's use cases (KIN-241, RFC KB KIN-A-34 §3.4, §7, §11): boards, cards,
// columns, labels, links, comments and history, with access checks per owner decision §12-7. Every change runs in
// one transaction with its history events and audit record. Workflow is optional: without it cards show no task.
type Service struct {
	Repo     Repository
	Access   Access
	Projects ProjectCatalog
	People   People
	Workflow Workflow
	Runs     AutoRunner     // optional (KIN-242)
	Blockers *Blockers      // optional (KIN-244): what holds the cards, on the board
	Linked   LinkedProjects // optional (KIN-261): the YouTrack project an archived board points to
	Notifier Notifier       // optional (KIN-249): tells people about a card's new blocker
	// Repositories: what a card may name as the repository to start in (KIN-325); nil: none.
	Repositories Repositories
	// AttachmentRows, Files and Intake keep card attachments (KIN-250); any of them nil: attachments are off.
	AttachmentRows AttachmentRepository
	Files          FileStore
	Intake         FileIntake
	Tx             TxRunner
	Audit          AuditLog
	Now            func() time.Time
	NewID          func() string
}

var errNotWired = errors.New("tracker: transactions or audit log not configured")

// project is an actor's view of one project's tracker.
type project struct {
	access   projects.Access
	settings domain.Settings
}

// archived reports that the project's tasks come from another tracker: its built-in board is a read-only archive
// (KIN-261, RFC §9).
func (p project) archived() bool { return p.settings.Provider != domain.ProviderLocal }

// change is the check in front of every write to a project's cards, columns and labels: allowed is the actor's right
// to make it (domain.ErrForbidden), and an archive takes no writes from anybody (domain.ErrNotLocalTracker).
// TestArchiveRefusesEveryWrite goes through all write routes.
func (p project) change(allowed bool) error {
	switch {
	case !allowed:
		return domain.ErrForbidden
	case p.archived():
		return domain.ErrNotLocalTracker
	}
	return nil
}

func actorRef(a projects.Actor) string { return "user:" + a.UserID }

// open checks that the actor sees the project and loads (or creates) its tracker settings; an invisible project is
// domain.ErrNotFound.
func (s *Service) open(ctx context.Context, a projects.Actor, projectID string) (project, error) {
	acc, err := s.Access.Access(ctx, a, projectID)
	if err != nil {
		return project{}, err
	}
	if !acc.CanView() {
		return project{}, domain.ErrNotFound
	}
	st, err := s.ensureSettings(ctx, projectID)
	if err != nil {
		return project{}, err
	}
	return project{access: acc, settings: st}, nil
}

// inTx runs fn in a transaction.
func (s *Service) inTx(ctx context.Context, fn func(ctx context.Context) error) error {
	if s.Tx == nil || s.Audit == nil {
		return errNotWired
	}
	return s.Tx.InTx(ctx, fn)
}

// audit records the actor's change. A card's key is taken from the URL in any case: the record has it as the card shows it.
func (s *Service) audit(ctx context.Context, a projects.Actor, kind, projectID, subject string, details map[string]string) error {
	if key, ok := strings.CutPrefix(subject, "issue:"); ok {
		subject = "issue:" + cardKey(key)
	}
	return s.Audit.Record(ctx, auditapp.Entry{Actor: auditapp.User(a.UserID, a.Login), Kind: kind,
		ProjectID: projectID, Subject: subject, Details: details})
}

// ensureSettings returns the project's tracker settings, creating them with the default board the first time a
// project created after the tracker migration is opened (KIN-240 hand-off): provider local (youtrack when the
// project is bound to YouTrack), the key from the slug made unique with a number suffix.
func (s *Service) ensureSettings(ctx context.Context, projectID string) (domain.Settings, error) {
	st, err := s.Repo.Settings(ctx, projectID)
	if !errors.Is(err, domain.ErrNotFound) {
		return st, err
	}
	err = s.inTx(ctx, func(ctx context.Context) error {
		st, err = s.Repo.Settings(ctx, projectID) // a concurrent first use won
		if !errors.Is(err, domain.ErrNotFound) {
			return err
		}
		info, err := s.Projects.Project(ctx, projectID)
		if err != nil {
			return err
		}
		provider := domain.ProviderLocal
		if info.YouTrack {
			provider = domain.ProviderYouTrack
		}
		now := s.Now()
		for _, key := range candidateKeys(info.Slug, s.NewID) {
			st = domain.Settings{ProjectID: projectID, Provider: provider, Key: key, NextSeq: 1,
				StateMap: map[string]domain.Category{}, UpdatedAt: now}
			if _, err := s.Repo.SettingsByKey(ctx, key); err == nil {
				continue
			} else if !errors.Is(err, domain.ErrNotFound) {
				return err
			}
			if err := s.Repo.SaveSettings(ctx, &st); err != nil {
				return err
			}
			return s.Repo.SaveColumns(ctx, projectID, domain.DefaultColumns(projectID, s.NewID, now))
		}
		return domain.ErrKeyTaken
	})
	if err != nil {
		return domain.Settings{}, fmt.Errorf("setting up the tracker: %w", err)
	}
	return s.Repo.Settings(ctx, projectID)
}

// candidateKeys lists the keys tried for a new project: the slug's key, then with suffixes 2..99, then random.
func candidateKeys(slug string, newID func() string) []domain.Key {
	base := string(domain.KeyFromSlug(slug))
	if _, err := domain.ParseKey(base); err != nil { // a one-letter slug
		base = string(domain.KeyFromSlug("p" + strings.ToLower(base)))
	}
	if _, err := domain.ParseKey(base); err != nil {
		base = "P"
	}
	out := []domain.Key{}
	if _, err := domain.ParseKey(base); err == nil {
		out = append(out, domain.Key(base))
	}
	for n := 2; n < 100; n++ {
		suffix := strconv.Itoa(n)
		k := base
		if len(k)+len(suffix) > 10 {
			k = k[:10-len(suffix)]
		}
		out = append(out, domain.Key(k+suffix))
	}
	for range 5 {
		var b strings.Builder
		b.WriteByte('K')
		for _, r := range strings.ToUpper(newID()) {
			if b.Len() == 10 {
				break
			}
			if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
				b.WriteRune(r)
			}
		}
		if _, err := domain.ParseKey(b.String()); err == nil {
			out = append(out, domain.Key(b.String()))
		}
	}
	return out
}

// cardKey is a card key from a URL as ParseIssueKey takes it.
func cardKey(key string) string { return strings.ToUpper(strings.TrimSpace(key)) }

// issueByKey resolves "<KEY>-<n>" for the actor; an unknown key or an invisible project is domain.ErrNotFound.
func (s *Service) issueByKey(ctx context.Context, a projects.Actor, key string) (project, domain.Issue, error) {
	k, err := domain.ParseIssueKey(cardKey(key))
	if err != nil {
		return project{}, domain.Issue{}, domain.ErrNotFound
	}
	st, err := s.Repo.SettingsByKey(ctx, k.Key)
	if err != nil {
		return project{}, domain.Issue{}, err
	}
	p, err := s.open(ctx, a, st.ProjectID)
	if err != nil {
		return project{}, domain.Issue{}, err
	}
	i, err := s.Repo.IssueByNumber(ctx, st.ProjectID, k.Number)
	if err != nil {
		return project{}, domain.Issue{}, err
	}
	return p, i, nil
}

// columnsByID indexes a project's columns.
func (s *Service) columnsByID(ctx context.Context, projectID string) ([]domain.Column, map[string]domain.Column, error) {
	cols, err := s.Repo.Columns(ctx, projectID)
	if err != nil {
		return nil, nil, err
	}
	m := make(map[string]domain.Column, len(cols))
	for _, c := range cols {
		m[c.ID] = c
	}
	return cols, m, nil
}

// tasks returns the workflow tasks of the cards (none without a workflow).
func (s *Service) tasks(ctx context.Context, ids []string) (map[string]TaskSummary, error) {
	if s.Workflow == nil || len(ids) == 0 {
		return map[string]TaskSummary{}, nil
	}
	return s.Workflow.Tasks(ctx, ids)
}

// activeTask reports whether the card's workflow task is not in a terminal state.
func (s *Service) activeTask(ctx context.Context, issueID string) (bool, error) {
	ts, err := s.tasks(ctx, []string{issueID})
	if err != nil {
		return false, err
	}
	t, ok := ts[issueID]
	return ok && !terminalState(t.State), nil
}

func terminalState(state string) bool {
	return state == "COMPLETED" || state == "FAILED" || state == "CANCELLED"
}

// BoardChanged advances a project's board version so polling clients reload it. Trusted: for the workflow
// adapter (KIN-242) after a card's task changed state.
func (s *Service) BoardChanged(ctx context.Context, projectID string) error {
	return s.Repo.BumpBoard(ctx, projectID)
}
