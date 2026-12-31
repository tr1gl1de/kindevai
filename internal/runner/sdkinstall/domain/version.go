package domain

import (
	"bufio"
	"bytes"
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/tr1gl1de/kindevai/internal/protocol"
)

// The version a step's checkout asks for. The checkout is untrusted: its files are read as data, and all they can do
// is narrow the choice among the versions the official index publishes inside the spec's range. A statement that is
// a strict X.Y.Z asks for exactly that version; a plain range of versions (22, 1.27, >=20 <23, ^22.3.0) for the
// newest published one inside it; anything else (an alias, a pre-release, a URL, a command, a broken file) says
// nothing, and the SDK's default version is installed. go.mod's go line is the exception: it names the oldest Go
// that builds the module, so it asks for that version or a newer one. No byte of a file ever reaches a URL, a path
// or a command.

// Version files of a checkout, by SDK, in the order they are asked. All are read from the checkout's root.
const (
	FileGoMod       = "go.mod"
	FileGoVersion   = ".go-version"
	FileNvmrc       = ".nvmrc"
	FileNodeVersion = ".node-version"
	FilePackageJSON = "package.json"
)

// MaxVersionFile bounds a version file; a larger one is not read.
const MaxVersionFile = 1 << 20

// VersionFiles are the files of a checkout that may name the SDK's version.
func VersionFiles(sdk string) []string {
	switch sdk {
	case SDKGo:
		return []string{FileGoMod, FileGoVersion}
	case SDKNode:
		return []string{FileNvmrc, FileNodeVersion, FilePackageJSON}
	}
	return nil
}

// Files are the version files found in a checkout, by name.
type Files map[string][]byte

// span is the versions lo ≤ v < hi; without hi it has no upper end.
type span struct {
	lo, hi protocol.Version
	open   bool // no hi
}

func (s span) has(v protocol.Version) bool {
	return v.Compare(s.lo) >= 0 && (s.open || v.Compare(s.hi) < 0)
}

func (s span) empty() bool { return !s.open && s.hi.Compare(s.lo) <= 0 }

func (s span) and(o span) span {
	if o.lo.Compare(s.lo) > 0 {
		s.lo = o.lo
	}
	if !o.open && (s.open || o.hi.Compare(s.hi) < 0) {
		s.hi, s.open = o.hi, false
	}
	return s
}

// Requirement is what a checkout asks of an SDK's version. The zero value asks nothing: the default version.
type Requirement struct {
	// From is the file (and statement) the requirement was read from: one of a few fixed names, for the log.
	From  string
	fixed bool   // exactly spans[0].lo
	spans []span // any of them; none: every version
}

// Fixed is the exact version asked for, if one is.
func (r Requirement) Fixed() (protocol.Version, bool) {
	if !r.fixed {
		return protocol.Version{}, false
	}
	return r.spans[0].lo, true
}

// Any reports that nothing is asked.
func (r Requirement) Any() bool { return len(r.spans) == 0 }

// Matches reports that v is a version the requirement accepts.
func (r Requirement) Matches(v protocol.Version) bool {
	return r.Any() || slices.ContainsFunc(r.spans, func(s span) bool { return s.has(v) })
}

// possible reports that some version of the requirement is inside lo ≤ v < hi.
func (r Requirement) possible(lo, hi protocol.Version) bool {
	return r.Any() || slices.ContainsFunc(r.spans, func(s span) bool { return !s.and(span{lo: lo, hi: hi}).empty() })
}

func exactly(v protocol.Version, from string) Requirement {
	return Requirement{From: from, fixed: true, spans: []span{{lo: v, hi: protocol.Version{Major: v.Major, Minor: v.Minor, Patch: v.Patch + 1}}}}
}

// below reports that every version of the requirement is older than v.
func (r Requirement) below(v protocol.Version) bool {
	return !r.Any() && !slices.ContainsFunc(r.spans, func(s span) bool { return s.open || s.hi.Compare(v) > 0 })
}

// Require reads the SDK's requirement from the checkout's version files.
func Require(sdk string, files Files) Requirement {
	switch sdk {
	case SDKGo:
		return requireGo(files)
	case SDKNode:
		return requireNode(files)
	}
	return Requirement{}
}

// A partial version: one to three numbers, each of at most six digits, or x, X, * for "any".
const (
	numRE  = `(?:0|[1-9][0-9]{0,5})`
	partRE = `(?:` + numRE + `|[xX*])`
)

var (
	goToolchainRE = regexp.MustCompile(`^go(` + numRE + `\.` + numRE + `\.` + numRE + `)$`)
	plainRE       = regexp.MustCompile(`^` + numRE + `(?:\.` + numRE + `){0,2}$`)
	comparatorRE  = regexp.MustCompile(`^(>=|<=|>|<|=|\^|~)?v?(` + partRE + `)(?:\.(` + partRE + `))?(?:\.(` + partRE + `))?$`)
)

// requireGo: go.mod's toolchain line names the exact toolchain; then .go-version; then go.mod's go line. The go line
// is the oldest Go that builds the module, not the one to build it with: it is a lower bound, so the newest Go
// answers it and one installed Go serves every module below it. A lower bound older than the range asks nothing;
// a statement newer than the range is refused when a version is chosen.
func requireGo(files Files) Requirement {
	oldest := specs[SDKGo].Min
	goLine, toolchain := goMod(files[FileGoMod])
	if m := goToolchainRE.FindStringSubmatch(toolchain); m != nil {
		if v, ok := protocol.ParseVersion(m[1]); ok && v.Compare(oldest) >= 0 {
			return exactly(v, FileGoMod+" toolchain")
		}
	}
	if r := plain(firstLine(files[FileGoVersion]), FileGoVersion); !r.Any() && !r.below(oldest) {
		return r
	}
	return atLeast(goLine, oldest, FileGoMod)
}

// atLeast reads X, X.Y or X.Y.Z as "that version or a newer one"; anything else, and a version older than oldest
// (every version of the range is newer), asks nothing.
func atLeast(s string, oldest protocol.Version, from string) Requirement {
	if !plainRE.MatchString(s) {
		return Requirement{}
	}
	c, ok := comparator(">=" + s)
	if !ok || c.lo.Compare(oldest) < 0 {
		return Requirement{}
	}
	return Requirement{From: from, spans: []span{c}}
}

// goMod returns the arguments of the go and toolchain directives of a go.mod.
func goMod(b []byte) (goLine, toolchain string) {
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		line, _, _ := strings.Cut(sc.Text(), "//")
		f := strings.Fields(line)
		if len(f) != 2 {
			continue
		}
		switch {
		case f[0] == "go" && goLine == "":
			goLine = f[1]
		case f[0] == "toolchain" && toolchain == "":
			toolchain = f[1]
		}
	}
	return goLine, toolchain
}

// requireNode: .nvmrc, then .node-version, then package.json's engines.node; the first that names versions wins.
func requireNode(files Files) Requirement {
	for _, name := range []string{FileNvmrc, FileNodeVersion} {
		if r := plain(strings.TrimPrefix(firstLine(files[name]), "v"), name); !r.Any() {
			return r
		}
	}
	var pkg struct {
		Engines struct {
			Node string `json:"node"`
		} `json:"engines"`
	}
	if b := files[FilePackageJSON]; len(b) > 0 && json.Unmarshal(b, &pkg) == nil {
		return ranges(pkg.Engines.Node, FilePackageJSON+" engines")
	}
	return Requirement{}
}

// firstLine is the first line of a version file that is not empty or a comment, without surrounding space.
func firstLine(b []byte) string {
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		if line := strings.TrimSpace(sc.Text()); line != "" && !strings.HasPrefix(line, "#") {
			return line
		}
	}
	return ""
}

// plain reads X.Y.Z (exactly that version), X.Y or X (the newest of that line); anything else asks nothing.
func plain(s, from string) Requirement {
	if !plainRE.MatchString(s) {
		return Requirement{}
	}
	if v, ok := protocol.ParseVersion(s); ok {
		return exactly(v, from)
	}
	return ranges(s, from)
}

// maxRange bounds the text of a range.
const maxRange = 200

// ranges reads a range of versions as npm writes them: comparators (>=, >, <, <=, =, ^, ~ or none) on full or
// partial versions, all of which must hold, with || between alternatives. Pre-release tags, hyphen ranges and
// anything else it does not know make the whole text say nothing.
func ranges(s, from string) Requirement {
	if len(s) > maxRange || strings.TrimSpace(s) == "" {
		return Requirement{}
	}
	r := Requirement{From: from}
	for alt := range strings.SplitSeq(s, "||") {
		all := span{open: true}
		tokens := strings.Fields(alt)
		if len(tokens) == 0 {
			return Requirement{}
		}
		for i := 0; i < len(tokens); i++ {
			t := tokens[i]
			if strings.Trim(t, "<>=^~") == "" && i+1 < len(tokens) { // ">= 20": the operator stands apart
				i++
				t += tokens[i]
			}
			c, ok := comparator(t)
			if !ok {
				return Requirement{}
			}
			all = all.and(c)
		}
		if !all.empty() {
			r.spans = append(r.spans, all)
		}
	}
	if len(r.spans) == 0 { // nothing can satisfy it: no version is published below 0.0.0
		r.spans = []span{{}}
	}
	if len(r.spans) == 1 && r.spans[0] == (span{open: true}) { // "*"
		return Requirement{}
	}
	return r
}

// comparator is the span of one comparator.
func comparator(t string) (span, bool) {
	m := comparatorRE.FindStringSubmatch(t)
	if m == nil {
		return span{}, false
	}
	var n [3]int
	given := 0 // how many leading numbers are given; the rest are "any"
	for i, p := range m[2:5] {
		if p == "" || p == "x" || p == "X" || p == "*" {
			break
		}
		n[i], _ = strconv.Atoi(p)
		given = i + 1
	}
	for _, p := range m[2+given : 5] { // 1.x.3 is not a version
		if p != "" && p != "x" && p != "X" && p != "*" {
			return span{}, false
		}
	}
	lo := protocol.Version{Major: n[0], Minor: n[1], Patch: n[2]}
	// next is the first version after everything the partial version names.
	next := protocol.Version{Major: n[0], Minor: n[1], Patch: n[2] + 1}
	switch given {
	case 0:
		if m[1] == "<" || m[1] == ">" {
			return span{}, true // nothing is older or newer than every version
		}
		return span{open: true}, true
	case 1:
		next = protocol.Version{Major: n[0] + 1}
	case 2:
		next = protocol.Version{Major: n[0], Minor: n[1] + 1}
	}
	switch m[1] {
	case "", "=":
		return span{lo: lo, hi: next}, true
	case ">=":
		return span{lo: lo, open: true}, true
	case ">":
		return span{lo: next, open: true}, true
	case "<":
		return span{hi: lo}, true
	case "<=":
		return span{hi: next}, true
	case "~":
		if given == 3 {
			next = protocol.Version{Major: n[0], Minor: n[1] + 1}
		}
		return span{lo: lo, hi: next}, true
	default: // ^: up to the next change of the leftmost number that is not zero
		switch {
		case n[0] > 0 || given == 1:
			next = protocol.Version{Major: n[0] + 1}
		case n[1] > 0 || given == 2:
			next = protocol.Version{Major: 0, Minor: n[1] + 1}
		}
		return span{lo: lo, hi: next}, true
	}
}

// Published is a version the official index offers for the platform. Stable: a version to install when nothing
// asks for another one (Go: every release; Node: the long-term support lines).
type Published struct {
	Version protocol.Version
	Stable  bool
}

// Choose picks the version to install among the published ones: the fixed version if the requirement names one,
// otherwise the newest it accepts, a stable one when there is any. Only versions inside the spec's range are ever
// chosen; a requirement that leaves none is refused with ErrVersion.
func (s Spec) Choose(req Requirement, published []Published) (protocol.Version, error) {
	if v, ok := req.Fixed(); ok {
		if !s.Allows(v) {
			return v, Fail(ErrVersion, "%s asks for %s %s, outside the allowed range %s ≤ v < %s", req.From, s.SDK, v, s.Min, s.Max)
		}
		if !slices.ContainsFunc(published, func(p Published) bool { return p.Version == v }) {
			return v, Fail(ErrVersion, "%s asks for %s %s, which %s does not publish for this machine", req.From, s.SDK, v, s.Source)
		}
		return v, nil
	}
	var best Published
	found := false
	for _, p := range published {
		if !s.Allows(p.Version) || !req.Matches(p.Version) {
			continue
		}
		if !found || p.Stable && !best.Stable || p.Stable == best.Stable && p.Version.Compare(best.Version) > 0 {
			best, found = p, true
		}
	}
	if !found {
		from := req.From
		if from == "" {
			from = "the default"
		}
		return protocol.Version{}, Fail(ErrVersion, "%s: no published %s version inside the allowed range %s ≤ v < %s fits", from, s.SDK, s.Min, s.Max)
	}
	return best.Version, nil
}

// Possible reports that the requirement accepts some version of the spec's range. One that does not is refused
// (Choose) whatever the index publishes, so the index need not be asked.
func (s Spec) Possible(req Requirement) bool { return req.possible(s.Min, s.Max) }

// Reusable picks, among the installed versions, the one Choose would pick were they all that is published: the
// newest that fits, a stable one when there is any. A stable one, and the fixed version a requirement names,
// answer the request without the source being asked. One that is not stable does so only when the source cannot
// be asked: the source may offer a stable version, which is then the answer (a current Node release one project
// pinned is not every other project's default).
func (s Spec) Reusable(req Requirement, installed []Published) (Published, bool) {
	v, err := s.Choose(req, installed)
	if err != nil {
		return Published{}, false
	}
	i := slices.IndexFunc(installed, func(p Published) bool { return p.Version == v })
	return installed[i], true
}
