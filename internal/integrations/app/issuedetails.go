package app

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
)

// TopicYouTrackDetails reads an issue's page (KIN-378): description, comments, the names of its files, its links.
const TopicYouTrackDetails = "youtrack.issue_details"

const (
	detailsFresh    = time.Minute      // a page opened again within it is not read again
	detailsKept     = 10 * time.Minute // shown while a new reading is under way
	detailsPatience = 30 * time.Second // a reading that takes longer counts as failed
	detailsMax      = 40               // pages in memory
	detailsUnderWay = 10               // readings at once, over all projects
)

// IssueDetailSource reads an issue's page; domain.ErrIssueNotFound when it is gone.
type IssueDetailSource interface {
	IssueDetail(ctx context.Context, baseURL string, token domain.Secret, issueID string) (domain.IssueDetail, error)
}

// DetailReading is what is known of an issue's page.
type DetailReading struct {
	Detail  *domain.IssueDetail
	ReadAt  *time.Time
	Loading bool
	Problem domain.BoardProblem
	Moved   bool // the last reading found the issue under another id (KIN-647)
}

type detailEntry struct {
	DetailReading
	asked time.Time // when the last reading was asked for; its UnixNano names it
	used  time.Time
	conn  time.Time // the connection it was read with: another token may see less
}

// IssueDetails keeps the pages people opened in memory only. A page is read by an outbox delivery, so no HTTP handler
// calls YouTrack; the message names the issue and nothing else.
type IssueDetails struct {
	Integrations *Service
	Store        interface {
		// ForgetBoardIssue removes an issue from the copy.
		ForgetBoardIssue(ctx context.Context, projectID, issueID string) error
	}
	Source IssueDetailSource
	// Allow bounds how many readings a person may cause; nil: no bound.
	Allow func(userID string) bool

	mu      sync.Mutex
	entries map[string]*detailEntry
}

type detailPayload struct {
	ProjectID string `json:"projectId"`
	IssueID   string `json:"issueId"`
	Asked     int64  `json:"asked"`
}

func detailKey(projectID, issueID string) string { return projectID + "/" + issueID }

// Get returns the page and has it read when it is not there or old, or failed a while ago. fresh: the reader asked for it to
// be read again. Who asks for too many pages gets domain.ProblemRateLimited instead of another reading.
func (d *IssueDetails) Get(ctx context.Context, userID, projectID, issueID string, fresh bool) (DetailReading, error) {
	conn, err := d.Integrations.Store.YouTrack(ctx)
	if err != nil {
		return DetailReading{}, err
	}
	now := d.Integrations.Now().UTC()
	key := detailKey(projectID, issueID)
	d.mu.Lock()
	e := d.entries[key]
	if e == nil || !e.conn.Equal(conn.UpdatedAt) || e.ReadAt != nil && now.Sub(*e.ReadAt) > detailsKept {
		e = &detailEntry{conn: conn.UpdatedAt, used: now}
		if d.entries == nil {
			d.entries = map[string]*detailEntry{}
		}
		d.entries[key] = e
		d.evict()
	}
	e.used = now
	if e.Loading && now.Sub(e.asked) > detailsPatience {
		e.Loading, e.Problem = false, domain.ProblemUnreachable
	}
	old := e.ReadAt == nil || now.Sub(*e.ReadAt) > detailsFresh
	ask := !e.Loading && (fresh || old && (e.Problem == "" || now.Sub(e.asked) > detailsFresh))
	if ask && (d.underWay() >= detailsUnderWay || d.Allow != nil && !d.Allow(userID)) {
		out := e.DetailReading
		d.mu.Unlock()
		out.Problem = domain.ProblemRateLimited
		return out, nil
	}
	if ask {
		e.Loading, e.Problem, e.Moved, e.asked = true, "", false, now
	}
	out := e.DetailReading
	d.mu.Unlock()
	if !ask {
		return out, nil
	}
	body, err := json.Marshal(detailPayload{ProjectID: projectID, IssueID: issueID, Asked: now.UnixNano()})
	if err == nil {
		err = d.Integrations.inTx(ctx, func(ctx context.Context) error {
			return d.Integrations.Outbox.Enqueue(ctx, messaging.Message{Adapter: AdapterYouTrack, Topic: TopicYouTrackDetails,
				Key: "issue-details/" + d.Integrations.NewID(), Payload: body})
		})
	}
	if err != nil {
		d.settle(key, conn.UpdatedAt, now.UnixNano(), func(e *detailEntry) { e.Problem = domain.ProblemUnreachable })
	}
	return out, err
}

// underWay counts the readings that have not been answered. d.mu is held.
func (d *IssueDetails) underWay() int {
	n := 0
	for _, e := range d.entries {
		if e.Loading && d.Integrations.Now().Sub(e.asked) <= detailsPatience {
			n++
		}
	}
	return n
}

// evict drops the pages nobody has looked at for the longest time, but none that is being read (at most detailsUnderWay):
// they count against the bound. d.mu is held.
func (d *IssueDetails) evict() {
	for len(d.entries) > detailsMax {
		oldest := ""
		for k, e := range d.entries {
			if e.Loading && d.Integrations.Now().Sub(e.asked) <= detailsPatience {
				continue
			}
			if oldest == "" || e.used.Before(d.entries[oldest].used) {
				oldest = k
			}
		}
		if oldest == "" {
			return
		}
		delete(d.entries, oldest)
	}
}

// settle ends the reading asked for at asked with the connection conn; an answer to an older question, or one read with
// another connection, is dropped.
func (d *IssueDetails) settle(key string, conn time.Time, asked int64, fn func(e *detailEntry)) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if e := d.entries[key]; e != nil && e.conn.Equal(conn) && e.asked.UnixNano() == asked {
		e.Loading = false
		fn(e)
	}
}

// HandleDetails is the outbox handler of TopicYouTrackDetails. A failure is what the page says, not a delivery error: the
// reader tries again, or not.
func (d *IssueDetails) HandleDetails(ctx context.Context, m messaging.Delivery) error {
	var p detailPayload
	if err := json.Unmarshal(m.Payload, &p); err != nil || p.IssueID == "" {
		return messaging.Permanent(errors.New("malformed issue details payload"))
	}
	key := detailKey(p.ProjectID, p.IssueID)
	conn, err := d.Integrations.Store.YouTrack(ctx)
	if errors.Is(err, domain.ErrNotConfigured) {
		return nil
	}
	if err != nil {
		return err
	}
	settings, err := d.Integrations.YouTrackSettings(ctx)
	if notConnected(err) {
		return nil
	}
	if err != nil {
		return err
	}
	detail, err := d.Source.IssueDetail(ctx, settings.BaseURL, settings.Token, p.IssueID)
	gone := errors.Is(err, domain.ErrIssueNotFound) || err == nil && detail.Moved
	now := d.Integrations.Now().UTC()
	d.settle(key, conn.UpdatedAt, p.Asked, func(e *detailEntry) {
		switch {
		case gone:
			e.Detail, e.ReadAt, e.Problem, e.Moved = nil, nil, domain.ProblemIssueMissing, detail.Moved
		case err != nil:
			e.Problem = boardProblem(err)
		default:
			b := detail.Bounded()
			e.Detail, e.ReadAt, e.Problem = &b, &now, ""
		}
	})
	if gone { // the copy need not wait for the next comparison
		return d.Integrations.inTx(ctx, func(ctx context.Context) error { return d.Store.ForgetBoardIssue(ctx, p.ProjectID, p.IssueID) })
	}
	return nil
}
