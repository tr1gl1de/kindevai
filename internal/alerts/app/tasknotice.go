package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/alerts/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
)

// Task lifecycle notifications (KIN-62, KIN-144). The workflow announces a task's events through the outbox; the
// Alert Center stores one notice per event and recipient (NotifyTaskEvent) and a flusher turns a user's notices of
// one task into one grouped Telegram message once their window ended, under a per-user rate cap
// (FlushTaskNotices). The notice rows make the grouping durable: a restart loses nothing and sends nothing twice.

// NoticeState is where a stored notice is.
type NoticeState string

const (
	NoticePending NoticeState = "pending" // waits for its group's window
	NoticeFolded  NoticeState = "folded"  // over the rate cap: waits for the next digest
	NoticeSent    NoticeState = "sent"    // in a message (MessageKey) enqueued at SentAt
	NoticeDropped NoticeState = "dropped" // the recipient no longer wants or may see it
)

// Notice housekeeping.
const (
	NoticeFlushInterval = 5 * time.Second
	NoticeRetention     = 24 * time.Hour // sent and dropped notices are kept this long (≥ domain.RateWindow)
	noticeFlushBatch    = 2000
	noticePurgeBatch    = 512
)

// TaskNotices stores the task notices on the caller's transaction.
type TaskNotices interface {
	// AddTaskNotice inserts a pending notice; an existing key is a no-op.
	AddTaskNotice(ctx context.Context, n domain.TaskNotice) error
	PendingTaskNotices(ctx context.Context, limit int) ([]domain.TaskNotice, error) // id order
	// FoldedTaskNotices returns the folded notices per user, in id order.
	FoldedTaskNotices(ctx context.Context) (map[string][]domain.TaskNotice, error)
	// TaskMessagesSince counts the messages (distinct message keys) sent to the user since `since`.
	TaskMessagesSince(ctx context.Context, userID string, since time.Time) (int, error)
	MarkTaskNotices(ctx context.Context, ids []int64, state NoticeState, messageKey string, at time.Time) error
	// DeleteTaskNotices deletes up to limit sent or dropped notices last changed before `before`.
	DeleteTaskNotices(ctx context.Context, before time.Time, limit int) (int64, error)
}

// Final task states announced by the workflow (KIN-62).
const (
	TaskCompleted = "COMPLETED"
	TaskFailed    = "FAILED"
)

// TaskFinished is a task that entered COMPLETED or FAILED, as the workflow announced it before KIN-144.
type TaskFinished struct {
	TaskID, ProjectID, State, Title, CreatedBy string
}

// NotifyTask handles a KIN-62 event still queued from before KIN-144: it becomes a completed/failed task event.
func (s *Service) NotifyTask(ctx context.Context, e TaskFinished) error {
	kind := domain.TaskEventCompleted
	switch e.State {
	case TaskCompleted:
	case TaskFailed:
		kind = domain.TaskEventFailed
	default:
		return &domain.ValidationError{Field: "state", Code: "invalid"}
	}
	return s.NotifyTaskEvent(ctx, TaskEventRequest{Key: "task/" + e.TaskID + "/" + e.State, TaskID: e.TaskID,
		ProjectID: e.ProjectID, Title: e.Title, CreatedBy: e.CreatedBy, Event: domain.TaskEvent{Kind: kind}})
}

// TaskEventRequest is a task's event as the workflow announces it.
type TaskEventRequest struct {
	Key                                 string // the event's idempotency key, e.g. task/<id>/<event>/<seq>
	TaskID, ProjectID, Title, CreatedBy string
	Event                               domain.TaskEvent
	// Participants are the event's only recipients: the plan discussion's participants who were not on its page
	// (plan_answer), or the people a card's blocker concerns (card events, where CreatedBy is who caused it).
	Participants []string
}

// MaxParticipants bounds the recipients of a plan chat answer.
const MaxParticipants = 100

// CardBlocked is a card of the built-in tracker that got a new blocker (KIN-249).
type CardBlocked struct {
	Key                    string // the event's idempotency key
	CardID, CardKey, Title string
	ProjectID              string
	// BlockedBy and BlockedByID are the open card it waits for; empty when the card sits in a blocked column.
	BlockedBy, BlockedByID string
	// People are the users it waits for and the card's assignee; none of them in the project means the Owners.
	People []string
	// Actor is the user who caused it: they know already.
	Actor string
}

// CardBlockers tells whether a card's blocker still holds it (the tracker context); blockedByID is empty for a card
// in a blocked column.
type CardBlockers interface {
	StillBlocked(ctx context.Context, cardID, blockedByID string) (bool, error)
}

// NotifyCardBlocked stores a notice of the blocker for each person it concerns. Like a blocked task it follows the
// task_blocked preference and the project's mute, and joins the grouping and the rate cap of the task notices.
func (s *Service) NotifyCardBlocked(ctx context.Context, e CardBlocked) error {
	ev := domain.TaskEvent{Kind: domain.TaskEventCardBlocked, Card: e.CardKey}
	if !domain.ValidCardKey(e.CardKey) {
		return &domain.ValidationError{Field: "cardKey", Code: "invalid"}
	}
	if e.BlockedBy != "" || e.BlockedByID != "" {
		if !domain.ValidCardKey(e.BlockedBy) || e.BlockedByID == "" {
			return &domain.ValidationError{Field: "blockedBy", Code: "invalid"}
		}
		ev.Kind, ev.BlockedBy, ev.BlockedByID = domain.TaskEventCardBlockedBy, e.BlockedBy, e.BlockedByID
	}
	return s.NotifyTaskEvent(ctx, TaskEventRequest{Key: e.Key, TaskID: e.CardID, ProjectID: e.ProjectID,
		Title: e.CardKey + " " + e.Title, CreatedBy: e.Actor, Participants: e.People, Event: ev})
}

// NotifyTaskEvent stores a notice of the event for each of its recipients: the Owners, the project's admins and
// the task's author while still a member (KIN-62), or the plan discussion's participants who still see the project
// for an AI answer. Recipients without Telegram, with the type turned off or with the project muted get nothing.
func (s *Service) NotifyTaskEvent(ctx context.Context, e TaskEventRequest) error {
	typ, ok := e.Event.Kind.Type()
	switch {
	case e.Key == "":
		return &domain.ValidationError{Field: "key", Code: "required"}
	case e.TaskID == "":
		return &domain.ValidationError{Field: "taskId", Code: "required"}
	case e.ProjectID == "":
		return &domain.ValidationError{Field: "projectId", Code: "required"}
	case !ok:
		return &domain.ValidationError{Field: "kind", Code: "invalid"}
	case len(e.Participants) > MaxParticipants:
		return &domain.ValidationError{Field: "participants", Code: "too_many"}
	case len(e.Event.Artifacts) > domain.MaxDocumentsPerMessage:
		return &domain.ValidationError{Field: "artifacts", Code: "too_many"}
	case len(e.Event.Options) > domain.MaxDecisionButtons: // KIN-498
		return &domain.ValidationError{Field: "options", Code: "too_many"}
	case s.Notices == nil:
		return errors.New("task notices are not configured")
	}
	if _, err := s.Projects.Name(ctx, e.ProjectID); errors.Is(err, domain.ErrNotFound) {
		return nil // the project is gone: nobody may see the task any more
	} else if err != nil {
		return fmt.Errorf("loading project: %w", err)
	}
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		aud, err := s.taskAudience(ctx, e.ProjectID)
		if err != nil {
			return err
		}
		var users []string
		if e.Event.Kind == domain.TaskEventPlanAnswer || e.Event.Kind.Card() {
			for _, u := range e.Participants {
				if aud.sees(u) {
					users = append(users, u)
				}
			}
			if e.Event.Kind.Card() {
				if len(users) == 0 { // nobody in particular, or only people who left the project
					users = slices.Clone(aud.owners)
				}
				// A card that waits only for who blocked it waits for nobody else: the Owners are not told instead.
				users = slices.DeleteFunc(users, func(u string) bool { return u == e.CreatedBy })
			}
		} else {
			users = append(append(users, aud.owners...), aud.admins...)
			switch {
			case e.Event.Kind == domain.TaskEventDecision:
				// KIN-482: only who may answer it: the managers, and the member the workflow names (who started the task
				// while they may start agents), not every creator.
				for _, u := range e.Participants {
					if aud.sees(u) {
						users = append(users, u)
					}
				}
			case e.CreatedBy != "" && aud.sees(e.CreatedBy):
				users = append(users, e.CreatedBy)
			}
		}
		slices.Sort(users)
		now := s.Now()
		for _, u := range slices.Compact(users) {
			if _, linked, err := s.People.TelegramChat(ctx, u); err != nil {
				return fmt.Errorf("loading Telegram link: %w", err)
			} else if !linked {
				continue
			}
			prefs, err := s.Repo.Preferences(ctx, u)
			if err != nil {
				return fmt.Errorf("loading preferences: %w", err)
			}
			if !prefs.Wants(typ) || prefs.Muted(e.ProjectID) {
				continue
			}
			n := domain.TaskNotice{Key: e.Key + "/" + u, UserID: u, TaskID: e.TaskID, ProjectID: e.ProjectID,
				Title: e.Title, Event: e.Event, CreatedAt: now}
			if err := s.Notices.AddTaskNotice(ctx, n); err != nil {
				return fmt.Errorf("storing task notice: %w", err)
			}
		}
		return nil
	})
}

// audience is who may hear about a project's tasks: the Owners and the project's members (admins among them).
type audience struct {
	owners, admins, members []string
}

func (a audience) sees(u string) bool {
	return slices.Contains(a.owners, u) || slices.Contains(a.members, u)
}

func (s *Service) taskAudience(ctx context.Context, projectID string) (audience, error) {
	var a audience
	var err error
	if a.owners, err = s.People.Owners(ctx); err != nil {
		return a, fmt.Errorf("listing owners: %w", err)
	}
	if a.admins, err = s.Projects.Admins(ctx, projectID); err != nil {
		return a, fmt.Errorf("listing admins: %w", err)
	}
	if a.members, err = s.Projects.Members(ctx, projectID); err != nil {
		return a, fmt.Errorf("listing members: %w", err)
	}
	return a, nil
}

// Mini App start parameters and web paths of the task notifications.
const (
	startTaskPrefix = "task_" // the task page at its plan chat
	startWorkPrefix = "work_" // the task page (KIN-575)
	startTaskList   = "tasks_all"
	startCardPrefix = "issue_" // KIN-249
	// taskChatFragment opens the task page at its plan chat, like the Mini App link (KIN-145).
	taskChatFragment = "#chat"
)

// noticeTarget is where a task's message leads (KIN-575), as the Mini App start parameter and the web path: an answer
// in the plan chat opens the chat, anything else the task page. The last event of a group decides, but a decision
// that waits comes first.
func noticeTarget(taskID string, events []domain.TaskEvent) (param, path string) {
	decision := slices.ContainsFunc(events, func(e domain.TaskEvent) bool { return e.Kind == domain.TaskEventDecision })
	if !decision && events[len(events)-1].Kind == domain.TaskEventPlanAnswer {
		return startTaskPrefix + taskID, "/tasks/" + taskID + taskChatFragment
	}
	return startWorkPrefix + taskID, "/tasks/" + taskID
}

// webURL is path on the public URL when it is HTTPS (Telegram opens only https links), else "".
func (s *Service) webURL(path string) string {
	base := strings.TrimRight(s.PublicURL, "/")
	if !strings.HasPrefix(base, "https://") {
		return ""
	}
	return base + path
}

// FlushTaskNotices sends the due groups of task notices in one transaction and returns how many messages it
// enqueued. Every recipient is checked again: Telegram still linked, the type still wanted, the project not muted
// and still visible (an Owner or a member); otherwise the notices are dropped.
func (s *Service) FlushTaskNotices(ctx context.Context) (int, error) {
	if s.Notices == nil {
		return 0, nil
	}
	sent, tracked := 0, false
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		sent, tracked = 0, false
		now := s.Now()
		pending, err := s.Notices.PendingTaskNotices(ctx, noticeFlushBatch)
		if err != nil {
			return fmt.Errorf("loading task notices: %w", err)
		}
		folded, err := s.Notices.FoldedTaskNotices(ctx)
		if err != nil {
			return fmt.Errorf("loading folded task notices: %w", err)
		}
		if len(pending) == noticeFlushBatch { // the batch may end inside a group: leave that group whole for the next pass
			last := pending[len(pending)-1]
			pending = slices.DeleteFunc(pending, func(n domain.TaskNotice) bool {
				return n.UserID == last.UserID && n.TaskID == last.TaskID
			})
		}
		due := map[string][]domain.NoticeGroup{}
		for _, g := range domain.GroupNotices(pending) {
			if g.Due(now) {
				due[g.UserID] = append(due[g.UserID], g)
			}
		}
		users := make([]string, 0, len(due)+len(folded))
		for u := range due {
			users = append(users, u)
		}
		for u := range folded {
			users = append(users, u)
		}
		slices.Sort(users)
		f := flush{s: s, now: now, projects: map[string]projectInfo{}}
		for _, u := range slices.Compact(users) {
			n, err := f.user(ctx, u, due[u], folded[u])
			if err != nil {
				return err
			}
			sent += n
		}
		tracked = f.tracked
		return nil
	})
	if err == nil && tracked && s.DecisionTracked != nil {
		s.DecisionTracked() // KIN-498: the presses of the new buttons are read promptly
	}
	return sent, err
}

type projectInfo struct {
	name string
	gone bool
	aud  audience
}

// flush is one FlushTaskNotices pass; it caches projects for the pass.
type flush struct {
	s        *Service
	now      time.Time
	projects map[string]projectInfo
	tracked  bool // a decision message was remembered (KIN-498)
}

func (f *flush) project(ctx context.Context, id string) (projectInfo, error) {
	if p, ok := f.projects[id]; ok {
		return p, nil
	}
	var p projectInfo
	name, err := f.s.Projects.Name(ctx, id)
	switch {
	case errors.Is(err, domain.ErrNotFound):
		p.gone = true
	case err != nil:
		return p, fmt.Errorf("loading project: %w", err)
	default:
		p.name = name
		if p.aud, err = f.s.taskAudience(ctx, id); err != nil {
			return p, err
		}
	}
	f.projects[id] = p
	return p, nil
}

func (f *flush) user(ctx context.Context, u string, due []domain.NoticeGroup, foldedNotices []domain.TaskNotice) (int, error) {
	s := f.s
	chat, linked, err := s.People.TelegramChat(ctx, u)
	if err != nil {
		return 0, fmt.Errorf("loading Telegram link: %w", err)
	}
	prefs, err := s.Repo.Preferences(ctx, u)
	if err != nil {
		return 0, fmt.Errorf("loading preferences: %w", err)
	}
	if !linked {
		ids := noticeIDs(foldedNotices)
		for _, g := range due {
			ids = append(ids, noticeIDs(g.Notices)...)
		}
		return 0, s.Notices.MarkTaskNotices(ctx, ids, NoticeDropped, "", f.now)
	}
	var kept []domain.NoticeGroup
	var dropped []int64
	// still is the notices the user may still get: the project exists and is visible, the type wanted, not muted, a
	// card still blocked.
	still := func(ns []domain.TaskNotice) ([]domain.TaskNotice, error) {
		var keep []domain.TaskNotice
		for _, n := range ns {
			typ, _ := n.Event.Kind.Type()
			p, err := f.project(ctx, n.ProjectID)
			if err != nil {
				return nil, err
			}
			if p.gone || !p.aud.sees(u) || !prefs.Wants(typ) || prefs.Muted(n.ProjectID) {
				dropped = append(dropped, n.ID)
				continue
			}
			if open, err := s.stillOpen(ctx, n); err != nil { // KIN-498: a request answered or closed meanwhile
				return nil, err
			} else if !open {
				dropped = append(dropped, n.ID)
				continue
			}
			if n.Event.Kind.Card() && s.Cards != nil { // a card dragged back or finished in the meantime waits for nobody
				held, err := s.Cards.StillBlocked(ctx, n.TaskID, n.Event.BlockedByID)
				if err != nil {
					return nil, fmt.Errorf("checking a card's blocker: %w", err)
				}
				if !held {
					dropped = append(dropped, n.ID)
					continue
				}
			}
			keep = append(keep, n)
		}
		return keep, nil
	}
	for _, g := range due {
		keep, err := still(g.Notices)
		if err != nil {
			return 0, err
		}
		if len(keep) > 0 {
			kept = append(kept, domain.NoticeGroup{UserID: g.UserID, TaskID: g.TaskID, Notices: keep})
		}
	}
	foldedKept, err := still(foldedNotices)
	if err != nil {
		return 0, err
	}
	folded := noticeIDs(foldedKept)
	if err := s.Notices.MarkTaskNotices(ctx, dropped, NoticeDropped, "", f.now); err != nil {
		return 0, err
	}
	recent, err := s.Notices.TaskMessagesSince(ctx, u, f.now.Add(-domain.RateWindow))
	if err != nil {
		return 0, fmt.Errorf("counting sent task messages: %w", err)
	}
	plan := domain.PlanUserFlush(kept, recent, len(folded))
	n := 0
	if plan.Digest {
		key := fmt.Sprintf("taskdigest/%s/%d", u, folded[0])
		p := SendPayload{ChatID: chat, Text: domain.RenderDigest(prefs.Language, len(folded)),
			Button: domain.DigestButtonLabel(prefs.Language), StartParam: startTaskList}
		if web := s.webURL("/tasks"); web != "" {
			p.WebURL, p.WebButton = web, domain.WebButtonLabel(prefs.Language)
		}
		if err := f.enqueue(ctx, key, "", &p, folded); err != nil {
			return 0, err
		}
		n++
	}
	for _, g := range plan.Send {
		last := g.Notices[len(g.Notices)-1]
		proj, err := f.project(ctx, last.ProjectID)
		if err != nil {
			return 0, err
		}
		key := fmt.Sprintf("tasknotice/%s/%d", u, g.Notices[0].ID)
		typ, _ := last.Event.Kind.Type()
		p := SendPayload{ChatID: chat, Text: domain.RenderTaskEvents(prefs.Language, last.Title, proj.name, g.Events()),
			Button: domain.ButtonLabel(prefs.Language, typ)}
		var page string
		p.StartParam, page = noticeTarget(g.TaskID, g.Events())
		if last.Event.Kind.Card() {
			card := last.Event.CardKey()
			p.Button, p.StartParam, page = domain.CardButtonLabel(prefs.Language, card), startCardPrefix+card, "/issues/"+card
		}
		if web := s.webURL(page); web != "" {
			p.WebURL, p.WebButton = web, domain.WebButtonLabel(prefs.Language)
		}
		ordering := ""
		if s.Artifacts != nil && len(groupArtifacts(g)) > 0 {
			ordering = chatOrderingKey(chat) // KIN-134: the files follow this message
		}
		dec := groupDecision(g)
		if dec != nil && s.DecisionMessages != nil { // KIN-498: options as buttons; edited after the request closes
			p.Actions, p.Stacked, p.Track = s.decisionButtons(dec, chat, u), true, true
			ordering = chatOrderingKey(chat)
		}
		if err := f.enqueue(ctx, key, ordering, &p, noticeIDs(g.Notices)); err != nil {
			return 0, err
		}
		if dec != nil && s.DecisionMessages != nil {
			if err := s.DecisionMessages.TrackDecisionMessage(ctx, DecisionMessage{Key: key, DecisionID: dec.DecisionID,
				UserID: u, Chat: chat, Lang: prefs.Language, Payload: p, CreatedAt: f.now}); err != nil {
				return 0, fmt.Errorf("remembering a decision message: %w", err)
			}
			f.tracked = true
		}
		if err := f.documents(ctx, u, chat, prefs, g, last.Title); err != nil {
			return 0, err
		}
		n++
	}
	for _, g := range plan.Fold {
		if err := s.Notices.MarkTaskNotices(ctx, noticeIDs(g.Notices), NoticeFolded, "", f.now); err != nil {
			return 0, err
		}
	}
	return n, nil
}

// enqueue sends one message (ordering: its outbox ordering key, "" for none) and marks its notices sent with its
// key (the rate cap counts the keys). It masks p in place, so a tracked copy of p is the message as queued.
func (f *flush) enqueue(ctx context.Context, key, ordering string, p *SendPayload, ids []int64) error {
	p.mask()
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	if err := f.s.Outbox.Enqueue(ctx, messaging.Message{Adapter: AdapterTelegram, Topic: TopicTelegramSend, Key: key,
		Payload: b, OrderingKey: ordering}); err != nil {
		return fmt.Errorf("enqueueing notification: %w", err)
	}
	return f.s.Notices.MarkTaskNotices(ctx, ids, NoticeSent, key, f.now)
}

func noticeIDs(ns []domain.TaskNotice) []int64 {
	out := make([]int64, 0, len(ns))
	for _, n := range ns {
		out = append(out, n.ID)
	}
	return out
}

// NoticeFlusher sends the due task notices every NoticeFlushInterval and purges old ones hourly.
type NoticeFlusher struct {
	Svc      *Service
	Interval time.Duration // NoticeFlushInterval when zero
	Logger   *slog.Logger
}

// Run flushes until ctx ends; a failed pass is retried at the next tick.
func (f *NoticeFlusher) Run(ctx context.Context) {
	iv := f.Interval
	if iv <= 0 {
		iv = NoticeFlushInterval
	}
	log := f.Logger
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	tick := time.NewTicker(iv)
	defer tick.Stop()
	var purged time.Time
	for {
		if _, err := f.Svc.FlushTaskNotices(ctx); err != nil && ctx.Err() == nil {
			log.Warn("task notifications", "err", err)
		}
		if now := f.Svc.Now(); now.Sub(purged) >= time.Hour {
			if _, err := f.Svc.PurgeTaskNotices(ctx); err != nil && ctx.Err() == nil {
				log.Warn("task notification retention", "err", err)
			} else {
				purged = now
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// PurgeTaskNotices deletes sent and dropped notices older than NoticeRetention, in short batches.
func (s *Service) PurgeTaskNotices(ctx context.Context) (int64, error) {
	if s.Notices == nil {
		return 0, nil
	}
	if s.DecisionMessages != nil { // KIN-498
		if err := s.purgeDecisionMessages(ctx); err != nil {
			return 0, err
		}
	}
	cutoff := s.Now().Add(-NoticeRetention)
	var total int64
	for {
		n, err := s.Notices.DeleteTaskNotices(ctx, cutoff, noticePurgeBatch)
		total += n
		if err != nil || n < noticePurgeBatch {
			return total, err
		}
		if err := pause(ctx, alertPurgePause); err != nil {
			return total, err
		}
	}
}

const alertPurgePause = 10 * time.Millisecond

// purgeDecisionMessages deletes the decision messages older than DecisionMessageRetention, in short batches.
func (s *Service) purgeDecisionMessages(ctx context.Context) error {
	cutoff := s.Now().Add(-DecisionMessageRetention)
	for {
		n, err := s.DecisionMessages.DeleteDecisionMessages(ctx, cutoff, noticePurgeBatch)
		if err != nil || n < noticePurgeBatch {
			return err
		}
		if err := pause(ctx, alertPurgePause); err != nil {
			return err
		}
	}
}
