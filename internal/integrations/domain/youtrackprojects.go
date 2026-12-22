package domain

import (
	"errors"
	"strings"
	"time"
	"unicode"

	"github.com/tr1gl1de/kindevai/internal/platform/plaintext"
)

// The YouTrack projects the token can see (KIN-321), read in the background, so that the Owner chooses a project
// instead of typing its short name and a typo is not saved.

var (
	// ErrYouTrackProjectUnknown: the token sees no YouTrack project with this short name.
	ErrYouTrackProjectUnknown = errors.New("youtrack project not found")
	// ErrYouTrackProjectsPending: the projects are being read right now; try again in a moment.
	ErrYouTrackProjectsPending = errors.New("the youtrack projects are being read")
)

const (
	// MaxYouTrackProjects bounds the stored list.
	MaxYouTrackProjects = 1000
	// MaxYouTrackProjectName bounds a project's name (bytes).
	MaxYouTrackProjectName = 200
)

// YouTrackProject is a project of the connected YouTrack.
type YouTrackProject struct {
	ID        string // YouTrack's database id
	ShortName string
	Name      string
	Archived  bool
}

// YouTrackProjects keeps the listed projects that can be linked: a valid short name, each once, with a name that is one line
// of printable text. At most MaxYouTrackProjects.
func YouTrackProjects(listed []YouTrackProject) []YouTrackProject {
	out := make([]YouTrackProject, 0, min(len(listed), MaxYouTrackProjects))
	names, ids := make(map[string]bool, len(listed)), make(map[string]bool, len(listed))
	for _, p := range listed {
		sn, err := NewShortName(p.ShortName)
		if err != nil || p.ID == "" || names[sn] || ids[p.ID] {
			continue
		}
		if len(out) == MaxYouTrackProjects {
			break
		}
		names[sn], ids[p.ID] = true, true
		p.ShortName, p.Name = sn, truncate(OneLine(p.Name), MaxYouTrackProjectName)
		if p.Name == "" {
			p.Name = sn
		}
		out = append(out, p)
	}
	return out
}

// OneLine makes foreign text one line: white space becomes single spaces, control and formatting characters go.
func OneLine(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == unicode.ReplacementChar:
			return -1
		}
		return r
	}, plaintext.Clean(strings.ToValidUTF8(s, "")))
	return strings.Join(strings.Fields(s), " ")
}

// YouTrackProjectList is the state of the stored list.
type YouTrackProjectList struct {
	Check     Check      // the last reading
	ReadAt    *time.Time // the last successful reading: the age of the stored projects
	Truncated bool       // YouTrack has more projects than are stored
}

// LinkVerdict is what is known about a linked (or chosen) short name.
type LinkVerdict string

const (
	LinkFound      LinkVerdict = "found"
	LinkMissing    LinkVerdict = "missing"    // not among the projects the token sees
	LinkPending    LinkVerdict = "pending"    // the projects are being read
	LinkUnverified LinkVerdict = "unverified" // the list cannot tell: never read, last reading failed, or cut
)

// Verdict says what the list tells about a short name that is (found) or is not in it.
func (l YouTrackProjectList) Verdict(found bool, now time.Time) LinkVerdict {
	switch c := l.Check.At(now); {
	case found:
		return LinkFound
	case c.Status == CheckPending:
		return LinkPending
	case c.Status == CheckOK && !l.Truncated:
		return LinkMissing
	default:
		return LinkUnverified
	}
}
