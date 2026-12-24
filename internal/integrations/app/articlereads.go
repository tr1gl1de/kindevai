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

// TopicYouTrackArticle reads one Knowledge Base article for an agent (KIN-647).
const TopicYouTrackArticle = "youtrack.article_read"

const articlesMax = 20 // articles in memory

// ArticleSource reads a Knowledge Base article; domain.ErrIssueNotFound when there is none.
type ArticleSource interface {
	Article(ctx context.Context, baseURL string, token domain.Secret, articleID string) (domain.Article, error)
}

// ArticleReading is what is known of an article.
type ArticleReading struct {
	Article *domain.Article
	Loading bool
	Problem domain.BoardProblem
}

type articleEntry struct {
	ArticleReading
	asked time.Time // when the last reading was asked for; its UnixNano names it
	conn  time.Time // the connection it was read with: another token may see less
}

// ArticleReads keeps the articles read a moment ago in memory, as IssueDetails keeps issue pages. An article is read by
// an outbox delivery; the caller checks who asks and that the article is of the project's YouTrack project.
type ArticleReads struct {
	Integrations *Service
	Source       ArticleSource

	mu      sync.Mutex
	entries map[string]*articleEntry
}

type articlePayload struct {
	ProjectID string `json:"projectId"`
	ArticleID string `json:"articleId"`
	Asked     int64  `json:"asked"`
}

// Get returns the article and has it read when it is not there or older than a minute.
func (r *ArticleReads) Get(ctx context.Context, projectID, articleID string) (ArticleReading, error) {
	conn, err := r.Integrations.Store.YouTrack(ctx)
	if err != nil {
		return ArticleReading{}, err
	}
	now := r.Integrations.Now().UTC()
	key := projectID + "/" + articleID
	r.mu.Lock()
	e := r.entries[key]
	if e == nil || !e.conn.Equal(conn.UpdatedAt) || !e.Loading && now.Sub(e.asked) > detailsFresh {
		e = &articleEntry{conn: conn.UpdatedAt}
		if r.entries == nil {
			r.entries = map[string]*articleEntry{}
		}
		if len(r.entries) >= articlesMax {
			r.evict()
		}
		r.entries[key] = e
	}
	if e.Loading && now.Sub(e.asked) > detailsPatience {
		e.Loading, e.Problem = false, domain.ProblemUnreachable
	}
	ask := e.asked.IsZero()
	if ask {
		e.Loading, e.asked = true, now
	}
	out := e.ArticleReading
	r.mu.Unlock()
	if !ask {
		return out, nil
	}
	body, err := json.Marshal(articlePayload{ProjectID: projectID, ArticleID: articleID, Asked: now.UnixNano()})
	if err == nil {
		err = r.Integrations.inTx(ctx, func(ctx context.Context) error {
			return r.Integrations.Outbox.Enqueue(ctx, messaging.Message{Adapter: AdapterYouTrack, Topic: TopicYouTrackArticle,
				Key: "article-read/" + r.Integrations.NewID(), Payload: body})
		})
	}
	return out, err
}

// evict drops the article asked for the longest ago. r.mu is held.
func (r *ArticleReads) evict() {
	oldest := ""
	for k, e := range r.entries {
		if oldest == "" || e.asked.Before(r.entries[oldest].asked) {
			oldest = k
		}
	}
	delete(r.entries, oldest)
}

// HandleArticle is the outbox handler of TopicYouTrackArticle. A failure is what the reader is told, not a delivery
// error.
func (r *ArticleReads) HandleArticle(ctx context.Context, m messaging.Delivery) error {
	var p articlePayload
	if err := json.Unmarshal(m.Payload, &p); err != nil || p.ArticleID == "" {
		return messaging.Permanent(errors.New("malformed article payload"))
	}
	settings, err := r.Integrations.YouTrackSettings(ctx)
	if notConnected(err) || errors.Is(err, domain.ErrNotConfigured) {
		return nil
	}
	if err != nil {
		return err
	}
	a, err := r.Source.Article(ctx, settings.BaseURL, settings.Token, p.ArticleID)
	r.mu.Lock()
	defer r.mu.Unlock()
	e := r.entries[p.ProjectID+"/"+p.ArticleID]
	if e == nil || e.asked.UnixNano() != p.Asked {
		return nil
	}
	e.Loading = false
	switch {
	case errors.Is(err, domain.ErrIssueNotFound):
		e.Problem = domain.ProblemIssueMissing
	case err != nil:
		e.Problem = boardProblem(err)
	default:
		e.Article = &a
	}
	return nil
}
