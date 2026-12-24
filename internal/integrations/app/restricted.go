package app

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
)

// What only some people see in YouTrack must not reach a wider audience through an agent (KIN-649). The Owner's reads
// include such texts, so before a task or a comment is written its text is compared with the restricted ones this
// process has read: a verbatim quote is refused. A rewording is not found, nor what was read before a restart.

const (
	quoteRun = 32 // runes in a row that make a quote
	quoteMin = 12 // a shorter restricted text is not compared
)

type restrictedCopyKey struct{}

// ConfirmRestrictedCopy lets the writes of ctx quote restricted texts. Only for a caller whose user said so in their own
// words or confirmed it: never on a model's say.
func ConfirmRestrictedCopy(ctx context.Context) context.Context {
	return context.WithValue(ctx, restrictedCopyKey{}, true)
}

// quotable brings a text to what is compared.
func quotable(s string) []rune {
	s, _ = agentText(s, len(s)+1024)
	return []rune(strings.ToLower(strings.Join(strings.Fields(s), " ")))
}

// quotes reports whether text repeats a part of one of the sources.
func quotes(text string, sources []string) bool {
	t := quotable(text)
	whole := string(t)
	runs := map[string]bool{}
	for i := 0; i+quoteRun <= len(t); i++ {
		runs[string(t[i:i+quoteRun])] = true
	}
	return slices.ContainsFunc(sources, func(src string) bool {
		s := quotable(src)
		if len(s) < quoteMin {
			return false
		}
		if len(s) < quoteRun {
			return strings.Contains(whole, string(s))
		}
		for i := 0; i+quoteRun <= len(s); i++ {
			if runs[string(s[i:i+quoteRun])] {
				return true
			}
		}
		return false
	})
}

type readIssue struct {
	projectID, issueID string
	detail             domain.IssueDetail
}

// read returns the issue pages in memory.
func (d *IssueDetails) read() []readIssue {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []readIssue
	for k, e := range d.entries {
		if e.Detail != nil {
			p, i, _ := strings.Cut(k, detailKey("", ""))
			out = append(out, readIssue{projectID: p, issueID: i, detail: *e.Detail})
		}
	}
	return out
}

// restricted returns the texts of the restricted articles in memory; projectID "": of every project.
func (r *ArticleReads) restricted(projectID string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for k, e := range r.entries {
		if a := e.Article; a != nil && a.Restricted && (projectID == "" || strings.HasPrefix(k, projectID+"/")) {
			out = append(out, a.Title, a.Content)
		}
	}
	return out
}

// checkQuotes refuses texts that quote something restricted: for the Owner anything read here, for others what belongs to
// the project written to (a refusal must not tell them what another project hides). target is the issue written to ("" for a new one): what
// stands on a restricted issue may stay there, a restricted comment may not be repeated even there.
func (w *TaskWrites) checkQuotes(ctx context.Context, actor auth.Principal, projectID, target string, texts ...string) error {
	if ok, _ := ctx.Value(restrictedCopyKey{}).(bool); ok {
		return nil
	}
	var sources []string
	if w.Articles != nil {
		only := projectID
		if actor.Owner {
			only = ""
		}
		sources = w.Articles.restricted(only)
	}
	if w.Boards.Details != nil {
		for _, r := range w.Boards.Details.read() {
			if !actor.Owner && r.projectID != projectID {
				continue
			}
			i, err := w.Boards.Store.StoredBoardIssue(ctx, r.projectID, r.issueID)
			if err != nil && !errors.Is(err, domain.ErrNotFound) {
				return err
			}
			closed := i.Restricted && r.issueID != target
			if closed {
				sources = append(sources, i.Summary, r.detail.Description)
			}
			for _, c := range r.detail.Comments {
				if c.Restricted || closed {
					sources = append(sources, c.Text)
				}
			}
		}
	}
	for _, t := range texts {
		if quotes(t, sources) {
			return &domain.ValidationError{Field: "text", Code: "restricted_quote"}
		}
	}
	return nil
}
