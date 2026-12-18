package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"time"

	"github.com/tr1gl1de/kindevai/internal/audit/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/stepupscope"
)

// KindReviewRevoked records a bulk revocation from the security review (KIN-199). Each object's own revocation is
// audited by its context as well (user.disabled, invitation.revoked, …).
const KindReviewRevoked = "audit.review_revoked"

// ScopeReviewRevokeAll is the step-up scope of a revocation of more than one item.
const ScopeReviewRevokeAll = "review:revoke_all"

// RevokeOneScope is the step-up scope of revoking ref alone: the scope its own endpoint asks for (KIN-441/451), so
// the review is no way around that step-up (KIN-445); "" for a share link, whose own revocation needs none. A type
// not listed here fails closed: it asks for ScopeReviewRevokeAll.
func RevokeOneScope(ref domain.ReviewRef) string {
	var action string
	switch ref.Type {
	case domain.ReviewShareLink:
		return ""
	case domain.ReviewAccount:
		action = "user_disable"
	case domain.ReviewInvitation:
		action = "invitation_revoke"
	case domain.ReviewEnrollmentToken:
		action = "enrollment_token_revoke"
	case domain.ReviewRunner:
		action = "runner_revoke"
	default:
		return ScopeReviewRevokeAll
	}
	return action + ":" + stepupscope.Target(ref.ID)
}

// ReviewTarget is one reviewable type's owning context, behind its own app API: the state of an object now and its
// revocation through the context's existing use case (which checks the actor's rights and audits it).
type ReviewTarget interface {
	// ReviewState reports the object's state; a missing object is domain.ReviewInactive.
	ReviewState(ctx context.Context, actor auth.Principal, id string) (domain.ReviewState, error)
	Revoke(ctx context.Context, actor auth.Principal, id string) error
}

// Review is the Owner's security review: objects created since Since with their state now, and other
// security-relevant changes (read-only), oldest first. Truncated is set when the window held more events than
// the review reads; the audit log then has the rest.
type Review struct {
	Since     time.Time
	Items     []domain.ReviewItem
	Changes   []domain.Event
	Truncated bool
}

// RevokeStatus is the outcome for one item.
type RevokeStatus string

const (
	RevokeDone    RevokeStatus = "revoked"
	RevokeAlready RevokeStatus = "inactive"  // nothing to do: already revoked, used, expired or gone
	RevokeSkipped RevokeStatus = "protected" // cannot be revoked from here
	RevokeFailed  RevokeStatus = "failed"
)

// RevokeResult is the outcome of revoking one item.
type RevokeResult struct {
	domain.ReviewRef
	Status RevokeStatus
}

// reviewEventCap bounds the events read per kind; the audit log is paged through until the window is exhausted
// or the cap is reached (Truncated then says that the oldest events of that kind were not read).
const reviewEventCap = 500

// ReviewService builds the review from the audit log and revokes through the owning contexts.
type ReviewService struct {
	Audit   *Service
	Targets map[domain.ReviewType]ReviewTarget
	Now     func() time.Time
	Logger  *slog.Logger
}

func (s *ReviewService) logger() *slog.Logger {
	if s.Logger == nil {
		return slog.New(slog.DiscardHandler)
	}
	return s.Logger
}

// events reads up to reviewEventCap events of each kind since the start of the window, a page at a time.
func (s *ReviewService) events(ctx context.Context, since time.Time, kinds []string) ([]domain.Event, bool, error) {
	var out []domain.Event
	truncated := false
	for _, k := range kinds {
		var before int64
		read := 0
		for {
			room := reviewEventCap - read
			// One event past the cap tells whether the window holds more than the review reads.
			evs, err := s.Audit.Repo.Query(ctx, domain.Filter{Kind: k, From: since, Before: before, Limit: min(domain.MaxPageSize, room+1)})
			if err != nil {
				return nil, false, fmt.Errorf("reading %s events: %w", k, err)
			}
			full := len(evs) == min(domain.MaxPageSize, room+1)
			if len(evs) > room {
				evs, truncated = evs[:room], true
			}
			out = append(out, evs...)
			read += len(evs)
			if !full || read >= reviewEventCap || len(evs) == 0 {
				break
			}
			before = evs[len(evs)-1].ID
		}
	}
	return out, truncated, nil
}

// Review lists what was created since since (zero: the last 7 days) and the other security changes (Owner only).
func (s *ReviewService) Review(ctx context.Context, actor auth.Principal, since time.Time) (Review, error) {
	if !actor.Owner {
		return Review{}, domain.ErrForbidden
	}
	since, err := domain.NewReviewWindow(since, s.Now())
	if err != nil {
		return Review{}, err
	}
	created, t1, err := s.events(ctx, since, domain.ReviewCreationKinds)
	if err != nil {
		return Review{}, err
	}
	changes, t2, err := s.events(ctx, since, domain.ReviewChangeKinds)
	if err != nil {
		return Review{}, err
	}
	items := domain.ReviewItems(created)
	for i := range items {
		target, ok := s.Targets[items[i].Type]
		if !ok { // the context is off (e.g. share links disabled): nothing to revoke
			items[i].State = domain.ReviewInactive
			continue
		}
		if items[i].State, err = target.ReviewState(ctx, actor, items[i].ID); err != nil {
			return Review{}, fmt.Errorf("state of %s %s: %w", items[i].Type, items[i].ID, err)
		}
	}
	sortOldestFirst(changes)
	return Review{Since: since, Items: items, Changes: changes, Truncated: t1 || t2}, nil
}

func sortOldestFirst(evs []domain.Event) {
	slices.SortFunc(evs, func(a, b domain.Event) int { return cmp.Compare(a.ID, b.ID) })
}

// ValidateRevoke checks a revoke request before any step-up is consumed (Owner only, known items, bounded).
func (s *ReviewService) ValidateRevoke(actor auth.Principal, refs []domain.ReviewRef) error {
	if !actor.Owner {
		return domain.ErrForbidden
	}
	if len(refs) == 0 || len(refs) > domain.MaxRevokeItems {
		return fmt.Errorf("%w: 1 to %d items", domain.ErrInvalidReview, domain.MaxRevokeItems)
	}
	return nil
}

// Revoke revokes each item through its context; one failure does not stop the others. A revocation of more than
// one item (the caller has checked the step-up) is recorded as audit.review_revoked with the counts.
func (s *ReviewService) Revoke(ctx context.Context, actor auth.Principal, refs []domain.ReviewRef) ([]RevokeResult, error) {
	if err := s.ValidateRevoke(actor, refs); err != nil {
		return nil, err
	}
	out := make([]RevokeResult, 0, len(refs))
	counts := map[RevokeStatus]int{}
	for _, ref := range refs {
		st := s.revokeOne(ctx, actor, ref)
		counts[st]++
		out = append(out, RevokeResult{ReviewRef: ref, Status: st})
	}
	if len(refs) > 1 {
		err := s.Audit.Record(ctx, Entry{Actor: UserActor(actor), Kind: KindReviewRevoked, Subject: "user:" + actor.UserID,
			Details: map[string]string{"items": strconv.Itoa(len(refs)), "revoked": strconv.Itoa(counts[RevokeDone]),
				"inactive": strconv.Itoa(counts[RevokeAlready]), "failed": strconv.Itoa(counts[RevokeFailed])}})
		if err != nil { // the revocations are committed and audited by their contexts: report them anyway
			s.logger().Error("security review: recording the bulk revocation", "err", err)
		}
	}
	return out, nil
}

func (s *ReviewService) revokeOne(ctx context.Context, actor auth.Principal, ref domain.ReviewRef) RevokeStatus {
	target, ok := s.Targets[ref.Type]
	if !ok {
		return RevokeAlready
	}
	st, err := target.ReviewState(ctx, actor, ref.ID)
	switch {
	case err != nil:
		s.logger().Error("security review: reading state", "type", ref.Type, "id", ref.ID, "err", err)
		return RevokeFailed
	case st == domain.ReviewInactive:
		return RevokeAlready
	case st == domain.ReviewProtected:
		return RevokeSkipped
	}
	if err := target.Revoke(ctx, actor, ref.ID); err != nil {
		// A race (used or revoked meanwhile) leaves it inactive, which is what the Owner wanted.
		if st, serr := target.ReviewState(ctx, actor, ref.ID); serr == nil && st == domain.ReviewInactive {
			return RevokeAlready
		}
		if !errors.Is(err, context.Canceled) {
			s.logger().Error("security review: revoking", "type", ref.Type, "id", ref.ID, "err", err)
		}
		return RevokeFailed
	}
	return RevokeDone
}
