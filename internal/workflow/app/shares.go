package app

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// Artifact share links (KIN-133, KB KIN-A-29 §1): the Owner or a project admin or member with write rights hands one
// artifact to someone without an account through /s/{token}. Only the token's SHA-256 is stored; a link expires
// (24 h by default, at most 7 days), a one-time link (the default) is consumed atomically by its first download, the
// creator or the Owner revokes it, and it dies with its artifact or task and when its creator can no longer share in
// the project. Every dead link looks the same (ErrShareGone), so it never reveals which of these happened.

// ArtifactShareRepository stores share links on the caller's transaction.
type ArtifactShareRepository interface {
	CreateShare(ctx context.Context, s *domain.ArtifactShare) error // domain.ErrNotFound: the artifact is gone
	ShareByHash(ctx context.Context, hash []byte) (domain.ArtifactShare, error)
	Share(ctx context.Context, id string) (domain.ArtifactShare, error)
	ActiveShares(ctx context.Context, artifactID string, now time.Time) ([]domain.ArtifactShare, error) // newest first
	// ConsumeShare counts one use at now; false when the link no longer serves (atomic: one use of a one-time link).
	ConsumeShare(ctx context.Context, id string, now time.Time) (bool, error)
	DeleteShare(ctx context.Context, id string) error
	DeleteDeadShares(ctx context.Context, now time.Time) (int64, error)
}

// ShareAccounts resolves a link's creator into the principal they act as now (domain.ErrNotFound: the account is
// gone or disabled).
type ShareAccounts interface {
	SharePrincipal(ctx context.Context, userID string) (auth.Principal, error)
}

// Share link errors.
var (
	ErrSharesDisabled    = errors.New("workflow: artifact share links are turned off")
	ErrPublicURLRequired = errors.New("workflow: share links need the public URL of the Control Plane")
	ErrShareGone         = errors.New("workflow: the share link is no longer available")
)

// Audit event kinds of share links.
const (
	KindArtifactShareCreated = "artifact.share_created"
	KindArtifactShareUsed    = "artifact.share_used"
	KindArtifactShareRevoked = "artifact.share_revoked"
)

// SharePath is where a link is served, below the public origin.
const SharePath = "/s/"

// shareAuditEvery: repeated uses of a multi-use link within it are counted but not audited again.
const shareAuditEvery = time.Minute

// maxAuditUserAgent bounds the user agent recorded with a link's use.
const maxAuditUserAgent = 200

// mayShare: the Owner and the project's admins and members (write rights); a read-only role may not.
func mayShare(p auth.Principal, role string) bool {
	return p.Owner || role == RoleOwner || role == RoleProjectAdmin || role == RoleMember
}

// RoleMember is the project member role as the projects context reports it.
const RoleMember = "member"

// shareTarget resolves the task and artifact p shares and p's role in the task's project (domain.ErrNotFound when p
// does not see them).
func (s *Service) shareTarget(ctx context.Context, p auth.Principal, taskID, artID string) (domain.Task, domain.Artifact, string, error) {
	if err := s.artifactsOn(); err != nil {
		return domain.Task{}, domain.Artifact{}, "", err
	}
	t, err := s.Repo.Task(ctx, taskID)
	if err != nil {
		return t, domain.Artifact{}, "", err
	}
	v, err := s.visible(ctx, p)
	if err != nil {
		return t, domain.Artifact{}, "", err
	}
	role, ok := v[t.ProjectID]
	if !ok {
		return t, domain.Artifact{}, "", domain.ErrNotFound
	}
	a, err := s.Artifacts.AgentArtifact(ctx, artID)
	if err != nil {
		return t, a, "", err
	}
	if a.TaskID != t.ID {
		return t, a, "", domain.ErrNotFound
	}
	return t, a, role, nil
}

// ShareAvailability is why p may not create links to the task's artifacts ("" when p may): shares_disabled,
// public_url_required or forbidden.
func (s *Service) ShareAvailability(ctx context.Context, p auth.Principal, taskID string) (string, error) {
	t, err := s.artifactTask(ctx, p, taskID)
	if err != nil {
		return "", err
	}
	v, err := s.visible(ctx, p)
	if err != nil {
		return "", err
	}
	switch {
	case s.Shares == nil:
		return "shares_disabled", nil
	case s.ShareLinkBase == "":
		return "public_url_required", nil
	case !mayShare(p, v[t.ProjectID]):
		return "forbidden", nil
	}
	return "", nil
}

// CreateShare creates an external link to an artifact for p (the Owner or a project admin or member: ErrForbidden
// otherwise; domain.ErrNotFound for what p does not see). ttlSeconds 0 is 24 h; the URL carries the token, which is
// returned only here.
func (s *Service) CreateShare(ctx context.Context, p auth.Principal, taskID, artID string, ttlSeconds int64, oneTime bool) (domain.ArtifactShare, string, error) {
	if s.Shares == nil {
		return domain.ArtifactShare{}, "", ErrSharesDisabled
	}
	src := s.ShareTokens
	if src == nil {
		src = rand.Reader
	}
	raw := make([]byte, domain.ShareTokenBytes)
	if _, err := io.ReadFull(src, raw); err != nil {
		return domain.ArtifactShare{}, "", fmt.Errorf("share token: %w", err)
	}
	token := domain.EncodeShareToken(raw)
	hash, _ := domain.HashShareToken(token)
	var sh domain.ArtifactShare
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		t, a, role, err := s.shareTarget(ctx, p, taskID, artID)
		if err != nil {
			return err
		}
		if !mayShare(p, role) {
			return ErrForbidden
		}
		if s.ShareLinkBase == "" {
			return ErrPublicURLRequired
		}
		ttl, err := domain.ShareTTL(ttlSeconds) // after the access checks: an outsider learns nothing
		if err != nil {
			return err
		}
		now := s.now()
		sh = domain.ArtifactShare{ID: s.NewID(), ArtifactID: a.ID, TaskID: t.ID, TokenHash: hash, CreatedBy: p.UserID,
			CreatedByLogin: p.Login, OneTime: oneTime, CreatedAt: now, ExpiresAt: now.Add(ttl)}
		if err := s.Shares.CreateShare(ctx, &sh); err != nil {
			return err
		}
		return s.record(ctx, auditapp.Entry{Actor: auditapp.UserActor(p), Kind: KindArtifactShareCreated,
			ProjectID: t.ProjectID, Subject: "task:" + t.ID, Details: shareDetails(sh, a)})
	})
	if err != nil {
		return domain.ArtifactShare{}, "", err
	}
	return sh, s.ShareLinkBase + SharePath + token, nil
}

func shareDetails(sh domain.ArtifactShare, a domain.Artifact) map[string]string {
	return map[string]string{"share": sh.ID, "artifact": a.ID, "name": a.Name, "oneTime": strconv.FormatBool(sh.OneTime),
		"expiresAt": sh.ExpiresAt.Format(time.RFC3339), "createdBy": sh.CreatedByLogin}
}

// ArtifactShares lists the artifact's live links to whoever may share it (ErrForbidden otherwise; none when links
// are off). Links whose creator can no longer share are left out: they are dead.
func (s *Service) ArtifactShares(ctx context.Context, p auth.Principal, taskID, artID string) ([]domain.ArtifactShare, error) {
	t, a, role, err := s.shareTarget(ctx, p, taskID, artID)
	if err != nil {
		return nil, err
	}
	if !mayShare(p, role) {
		return nil, ErrForbidden
	}
	if s.Shares == nil {
		return nil, nil
	}
	list, err := s.Shares.ActiveShares(ctx, a.ID, s.now())
	if err != nil {
		return nil, err
	}
	out := list[:0]
	for _, sh := range list {
		ok, err := s.creatorMayShare(ctx, sh, t)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, sh)
		}
	}
	return out, nil
}

// MayRevokeShare reports whether p may revoke the link: its creator or the platform Owner.
func MayRevokeShare(p auth.Principal, sh domain.ArtifactShare) bool {
	return p.Owner || sh.CreatedBy == p.UserID
}

// RevokeShare revokes a link: its creator or the platform Owner (ErrForbidden; domain.ErrNotFound for what p does
// not see or a link of another artifact).
func (s *Service) RevokeShare(ctx context.Context, p auth.Principal, taskID, artID, shareID string) error {
	if s.Shares == nil {
		return ErrSharesDisabled
	}
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		t, a, role, err := s.shareTarget(ctx, p, taskID, artID)
		if err != nil {
			return err
		}
		sh, err := s.Shares.Share(ctx, shareID)
		if err != nil {
			return err
		}
		if sh.ArtifactID != a.ID {
			return domain.ErrNotFound
		}
		if !mayShare(p, role) || !MayRevokeShare(p, sh) {
			return ErrForbidden
		}
		if err := s.Shares.DeleteShare(ctx, sh.ID); err != nil {
			return err
		}
		return s.record(ctx, auditapp.Entry{Actor: auditapp.UserActor(p), Kind: KindArtifactShareRevoked,
			ProjectID: t.ProjectID, Subject: "task:" + t.ID, Details: shareDetails(sh, a)})
	})
}

// ShareForReview returns a link and whether it still serves, for the platform Owner's security review (KIN-199;
// ErrForbidden for anyone else, ErrSharesDisabled when links are off, domain.ErrNotFound once revoked or swept).
func (s *Service) ShareForReview(ctx context.Context, p auth.Principal, shareID string) (domain.ArtifactShare, bool, error) {
	if !p.Owner {
		return domain.ArtifactShare{}, false, ErrForbidden
	}
	if s.Shares == nil {
		return domain.ArtifactShare{}, false, ErrSharesDisabled
	}
	sh, err := s.Shares.Share(ctx, shareID)
	if err != nil {
		return domain.ArtifactShare{}, false, err
	}
	return sh, sh.Active(s.now()), nil
}

// creatorMayShare: the link's creator still has an active account with write rights in the task's project.
func (s *Service) creatorMayShare(ctx context.Context, sh domain.ArtifactShare, t domain.Task) (bool, error) {
	if s.ShareAccounts == nil {
		return false, nil
	}
	p, err := s.ShareAccounts.SharePrincipal(ctx, sh.CreatedBy)
	if errors.Is(err, domain.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	v, err := s.visible(ctx, p)
	if err != nil {
		return false, err
	}
	role, ok := v[t.ProjectID]
	return ok && mayShare(p, role), nil
}

// sharedArtifact resolves a token into its live link and artifact (ErrShareGone for anything that does not serve).
func (s *Service) sharedArtifact(ctx context.Context, token string) (domain.ArtifactShare, domain.Artifact, domain.Task, error) {
	var sh domain.ArtifactShare
	var a domain.Artifact
	var t domain.Task
	if s.Shares == nil || s.artifactsOn() != nil {
		return sh, a, t, ErrShareGone
	}
	hash, ok := domain.HashShareToken(token)
	if !ok {
		return sh, a, t, ErrShareGone
	}
	sh, err := s.Shares.ShareByHash(ctx, hash)
	if errors.Is(err, domain.ErrNotFound) {
		return sh, a, t, ErrShareGone
	}
	if err != nil {
		return sh, a, t, err
	}
	if !sh.Active(s.now()) {
		return sh, a, t, ErrShareGone
	}
	if a, err = s.Artifacts.AgentArtifact(ctx, sh.ArtifactID); errors.Is(err, domain.ErrNotFound) {
		return sh, a, t, ErrShareGone
	} else if err != nil {
		return sh, a, t, err
	}
	if t, err = s.Repo.Task(ctx, a.TaskID); errors.Is(err, domain.ErrNotFound) {
		return sh, a, t, ErrShareGone
	} else if err != nil {
		return sh, a, t, err
	}
	ok, err = s.creatorMayShare(ctx, sh, t)
	if err != nil {
		return sh, a, t, err
	}
	if !ok {
		return sh, a, t, ErrShareGone
	}
	return sh, a, t, nil
}

// SharedFile is what a live link's landing page shows: the file's name and size, nothing about its project or task.
type SharedFile struct {
	Name string
	Size int64
}

// PeekShare reports the file behind a live link without using it (ErrShareGone).
func (s *Service) PeekShare(ctx context.Context, token string) (SharedFile, error) {
	_, a, _, err := s.sharedArtifact(ctx, token)
	if err != nil {
		return SharedFile{}, err
	}
	return SharedFile{Name: a.Name, Size: a.Size}, nil
}

// ShareClient is who uses a link, as recorded in the audit log.
type ShareClient struct {
	IP        string
	UserAgent string
}

// UseShare opens the file behind a live link and counts the use (ErrShareGone). A one-time link is consumed
// atomically once its file is open: of two concurrent uses exactly one gets the file.
func (s *Service) UseShare(ctx context.Context, token string, c ShareClient) (domain.Artifact, AttachmentReader, error) {
	sh, a, t, err := s.sharedArtifact(ctx, token)
	if err != nil {
		return a, nil, err
	}
	f, err := s.ArtifactFiles.Open(a.TaskID, a.ID)
	if errors.Is(err, domain.ErrNotFound) {
		return a, nil, ErrShareGone
	}
	if err != nil {
		return a, nil, err
	}
	err = s.Tx.InTx(ctx, func(ctx context.Context) error {
		// Read again: a concurrent use may have counted itself since sharedArtifact, and UsedAt decides the audit.
		sh, err := s.Shares.Share(ctx, sh.ID)
		if errors.Is(err, domain.ErrNotFound) {
			return ErrShareGone
		}
		if err != nil {
			return err
		}
		ok, err := s.Shares.ConsumeShare(ctx, sh.ID, s.now())
		if err != nil {
			return err
		}
		if !ok {
			return ErrShareGone
		}
		if !sh.OneTime && !sh.UsedAt.IsZero() && s.now().Sub(sh.UsedAt) < shareAuditEvery {
			return nil // a multi-use link is audited at most once a minute: its holder cannot flood the log
		}
		d := shareDetails(sh, a)
		d["ip"], d["userAgent"] = c.IP, truncateUTF8(c.UserAgent, maxAuditUserAgent)
		return s.record(ctx, auditapp.Entry{Actor: auditapp.Anonymous(), Kind: KindArtifactShareUsed,
			ProjectID: t.ProjectID, Subject: "task:" + t.ID, Details: d})
	})
	if err != nil {
		_ = f.Close()
		return a, nil, err
	}
	return a, f, nil
}

// truncateUTF8 cuts s to at most n bytes of valid UTF-8 on a rune boundary.
func truncateUTF8(s string, n int) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// SweepShares deletes the links that no longer serve (expired or consumed); part of the artifact sweep.
func (s *Service) SweepShares(ctx context.Context) (int64, error) {
	if s.Shares == nil {
		return 0, nil
	}
	return s.Shares.DeleteDeadShares(ctx, s.now())
}
