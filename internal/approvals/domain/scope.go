package domain

import (
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/tr1gl1de/kindevai/internal/platform/plaintext"
)

// MaxChangedPathLen bounds one reported path (bytes).
const MaxChangedPathLen = 1024

// ValidChangedPath: a printable repository-relative path of at most MaxPathSegments segments that does not
// escape the repository.
func ValidChangedPath(p string) bool {
	if p == "" || len(p) > MaxChangedPathLen || strings.HasPrefix(p, "/") || strings.Contains(p, "\\") ||
		!printable(p, MaxChangedPathLen) || strings.ContainsAny(p, "\n\t") {
		return false
	}
	c := path.Clean(p)
	return c != "." && c != ".." && !strings.HasPrefix(c, "../") && strings.Count(c, "/") < MaxPathSegments
}

// Disguised reports a changed path that could read as another one (KIN-620): it holds what a person cannot see, so no
// policy glob can be trusted to have matched it.
func Disguised(p string) bool { return !utf8.ValidString(p) || plaintext.HiddenInPath(p) }

// HiddenPathPattern is the finding pattern of a disguised changed path.
const HiddenPathPattern = "hidden_characters"

// HiddenFinding rates a disguised changed file at the highest level; its path is quoted already.
func HiddenFinding(repository, p string) Finding {
	return Finding{Category: CategorySecurity, Risk: RiskL3, Pattern: HiddenPathPattern, Repository: repository,
		Path: DisplayPath(p)}
}

// DisplayPath is a reported path safe to store and show: valid paths cleaned, anything else quoted and shortened.
func DisplayPath(p string) string {
	if ValidChangedPath(p) && !Disguised(p) {
		return path.Clean(p)
	}
	if len(p) > 200 {
		p = p[:200]
	}
	return strconv.QuoteToASCII(p)
}

// InScope reports whether file lies inside one of the approved scope entries: the entry itself, a file below an
// entry directory, "." (the whole repository) or a glob entry that matches. A path escaping the repository or a
// disguised one is never in scope.
func InScope(scope []string, file string) bool {
	if !ValidChangedPath(file) || Disguised(file) {
		return false
	}
	file = path.Clean(file)
	for _, e := range scope {
		e = path.Clean(strings.TrimSpace(e))
		switch {
		case e == ".":
			return true
		case strings.ContainsAny(e, globMetaChars):
			if matchGlob(strings.Split(e, "/"), strings.Split(file, "/"), false) { // the whole glob must match
				return true
			}
		case file == e || strings.HasPrefix(file, e+"/"):
			return true
		}
	}
	return false
}

// Violation is what a step changed beyond its approval: files outside the approved scope, and files inside it
// that the policy rates above the approved risk.
type Violation struct {
	Outside   []string
	Sensitive []Finding
}

// Empty reports no violation.
func (v Violation) Empty() bool { return len(v.Outside) == 0 && len(v.Sensitive) == 0 }

// Paths lists every file of the violation (outside and sensitive), sorted and unique.
func (v Violation) Paths() []string {
	out := slices.Clone(v.Outside)
	for _, f := range v.Sensitive {
		out = append(out, f.Path)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// CheckChanges compares the files a step changed in repository with the step's approved scope and the revision's
// approved risk. Any violation stops the step until a new approval (KIN-A-14: changes beyond the approved scope
// are stopped).
func CheckChanges(scope []string, approved Risk, pol Policy, repository string, changed []string) Violation {
	var v Violation
	var inside []Target
	var hidden []Finding
	for _, f := range changed {
		if InScope(scope, f) {
			inside = append(inside, Target{Repository: repository, Path: path.Clean(f)})
		} else {
			v.Outside = append(v.Outside, DisplayPath(f))
		}
		if Disguised(f) && !approved.AtLeast(RiskL3) {
			hidden = append(hidden, HiddenFinding(repository, f))
		}
	}
	slices.Sort(v.Outside)
	v.Outside = slices.Compact(v.Outside)
	v.Sensitive = append(hidden, pol.match(inside, func(r Rule) bool { return !approved.AtLeast(r.Risk) })...)
	return v
}
