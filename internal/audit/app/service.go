// Package app holds the audit use cases: recording events (called by every other bounded context inside its own
// transaction) and the Owner's audit view. There is deliberately no use case that changes or deletes events.
package app

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/audit/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/redact"
)

// Repository appends and reads events. Append must run on the caller's transaction (db.Conn), so an event is
// stored exactly when the action it records commits.
type Repository interface {
	Append(ctx context.Context, e domain.Event) (int64, error)
	// Query returns at most f.Limit events matching f, newest first.
	Query(ctx context.Context, f domain.Filter) ([]domain.Event, error)
	// Kinds returns every kind recorded so far, sorted.
	Kinds(ctx context.Context) ([]string, error)
}

// Actor is who performed an action (see domain.Actor).
type Actor = domain.Actor

// UserActor is the signed-in user p.
func UserActor(p auth.Principal) Actor { return User(p.UserID, p.Login) }

// User is an account acting by id, labelled with its login.
func User(id, login string) Actor { return Actor{Type: domain.ActorUser, ID: id, Label: login} }

// Anonymous is an unauthenticated caller, such as a failed sign-in attempt.
func Anonymous() Actor { return Actor{Type: domain.ActorSystem, ID: "anonymous", Label: "anonymous"} }

// Runner is an enrolled runner machine acting by id, labelled with its hostname.
func Runner(id, hostname string) Actor {
	return Actor{Type: domain.ActorRunner, ID: id, Label: hostname}
}

// System is the Control Plane acting on its own.
func System() Actor { return Actor{Type: domain.ActorSystem, Label: "system"} }

// Entry is what a bounded context records. Kind is "<namespace>.<action>"; Subject is "<type>:<id>" of what was
// acted on; Details is a small projection (ids, names, roles). Secrets must not be passed; values that look like
// credentials are redacted anyway.
type Entry struct {
	Actor     Actor
	Kind      string
	ProjectID string
	Subject   string
	Details   map[string]string
}

// Check is the error Record would answer an entry with, without a log: a test's fake that takes everything hides that the
// real one refuses the entry and, with it, the whole transaction (KIN-367).
func (e Entry) Check() error {
	_, err := e.event(time.Unix(0, 0))
	return err
}

// event is the entry as it is stored, without secrets.
func (e Entry) event(at time.Time) (domain.Event, error) {
	subject := e.Subject
	if redact.SecretValue(subject) {
		subject = redact.Placeholder
	} else {
		subject = redact.Text(subject)
	}
	return domain.NewEvent(at, e.Actor, e.Kind, e.ProjectID, subject, redact.Fields(e.Details))
}

// maxListKeys leaves room for other details next to a list (domain.MaxDetails).
const maxListKeys = 12

// AddList puts the items of a list of any length into d as key, key2, key3 …, as many to each as a value holds. Names of
// repositories, branches and the like belong into values: a key with a space or a slash is refused.
func AddList(d map[string]string, key string, items []string) {
	const sep = "; "
	n, at := 1, key
	for _, item := range items {
		v, has := d[at]
		if has && len(v)+len(sep)+len(item) > domain.MaxDetailLen && n < maxListKeys {
			n++
			at = key + strconv.Itoa(n)
			has = false
		}
		if has {
			item = v + sep + item
		}
		d[at] = item
	}
}

// ListValue is a list as the value of one detail: as many whole items as fit, and how many more there are.
func ListValue(items []string) string {
	const sep = "; "
	more := func(n int) string { return " (+" + strconv.Itoa(n) + " more)" }
	all := strings.Join(items, sep)
	if len(all) <= domain.MaxDetailLen {
		return all
	}
	room := domain.MaxDetailLen - len(more(len(items)))
	out, n := "", 0
	for _, item := range items {
		if n > 0 {
			item = sep + item
		}
		if len(out)+len(item) > room {
			break
		}
		out += item
		n++
	}
	if n == 0 { // one item longer than a detail: its beginning
		const mark = "…"
		out, n = strings.ToValidUTF8(items[0][:room-len(mark)], "")+mark, 1
	}
	if n == len(items) {
		return out
	}
	return out + more(len(items)-n)
}

// Page is one page of events, newest first. Next is the cursor for the following page (0 when there is none).
// Names maps "<type>:<id>" (domain.RefKey) of the runners, tasks and approvals the events refer to onto their current
// name or title (KIN-204); an object that is gone is left out.
type Page struct {
	Events []domain.Event
	Next   int64
	Names  map[string]string
}

// Names looks up the current names of objects other contexts own, each with one batched query (db.Lookup, KIN-181).
// Unknown ids are left out of the maps. The audit view is Owner-only, so runner names are never shown to others.
type Names interface {
	RunnerNames(ctx context.Context, ids []string) (map[string]string, error)
	TaskTitles(ctx context.Context, ids []string) (map[string]string, error)
	ApprovalTitles(ctx context.Context, ids []string) (map[string]string, error)
}

// Service implements the audit log.
type Service struct {
	Repo Repository
	Now  func() time.Time
	// Names, when set, names the objects of a queried page (KIN-204); without it the view shows their ids.
	Names Names
}

// Record appends an event. Call it with the ctx of the transaction that performs the action (db.Transactor.InTx),
// so the action and its audit event commit or roll back together; an error must fail the action.
func (s *Service) Record(ctx context.Context, e Entry) error {
	ev, err := e.event(s.Now())
	if err != nil {
		return err
	}
	if _, err := s.Repo.Append(ctx, ev); err != nil {
		return fmt.Errorf("recording audit event %s: %w", ev.Kind, err)
	}
	return nil
}

// Query returns a page of events matching f (Owner only: the log spans every project).
func (s *Service) Query(ctx context.Context, actor auth.Principal, f domain.Filter) (Page, error) {
	if !actor.Owner {
		return Page{}, domain.ErrForbidden
	}
	f, err := domain.NewFilter(f)
	if err != nil {
		return Page{}, err
	}
	limit := f.Limit
	f.Limit++ // one extra row tells whether another page exists
	events, err := s.Repo.Query(ctx, f)
	if err != nil {
		return Page{}, fmt.Errorf("querying audit events: %w", err)
	}
	p := Page{Events: events}
	if len(events) > limit {
		p.Events = events[:limit]
		p.Next = p.Events[limit-1].ID
	}
	if p.Names, err = s.names(ctx, p.Events); err != nil {
		return Page{}, err
	}
	return p, nil
}

// names looks up the page's runners, tasks and approvals: one query per kind, never one per event.
func (s *Service) names(ctx context.Context, events []domain.Event) (map[string]string, error) {
	out := map[string]string{}
	if s.Names == nil {
		return out, nil
	}
	lookups := map[domain.RefType]func(context.Context, []string) (map[string]string, error){
		domain.RefRunner: s.Names.RunnerNames, domain.RefTask: s.Names.TaskTitles, domain.RefApproval: s.Names.ApprovalTitles,
	}
	for typ, ids := range domain.Refs(events) {
		found, err := lookups[typ](ctx, ids)
		if err != nil {
			return nil, fmt.Errorf("naming audit %ss: %w", typ, err)
		}
		for id, name := range found {
			if name != "" {
				out[domain.RefKey(typ, id)] = name
			}
		}
	}
	return out, nil
}

// Kinds lists the recorded event kinds, for the Owner's filter (Owner only).
func (s *Service) Kinds(ctx context.Context, actor auth.Principal) ([]string, error) {
	if !actor.Owner {
		return nil, domain.ErrForbidden
	}
	k, err := s.Repo.Kinds(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing audit kinds: %w", err)
	}
	return k, nil
}
