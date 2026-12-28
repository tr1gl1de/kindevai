package domain

import (
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Which project an action of the main chat is meant for (KIN-652). A task id and a task key name their project; a new task
// goes where the owner's words say. Whatever stays ambiguous becomes one card per project for the owner to choose from.
// The model's "project" is only a suggestion: it never counts against the owner's words, and the platform checks the
// owner's right to the chosen project again when it decides the action.

// MaxProjectChoices bounds the cards that ask which project a new task belongs to.
const MaxProjectChoices = 8

// ProjectBook is what a run knows of the projects it covers.
type ProjectBook struct {
	Projects []ProjectRef
	// Named are the projects the owner's words name; Words are those words without the naming, which is no part of a
	// task's title.
	Named    []string
	Words    string
	keys     map[string][]string // task key -> project ids
	prefixes map[string][]string // key prefix -> project ids
}

// NewProjectBook reads the projects the owner's words name.
func NewProjectBook(projects []ProjectRef, owner string) ProjectBook {
	b := ProjectBook{Projects: projects, keys: map[string][]string{}, prefixes: map[string][]string{}}
	b.Named, b.Words = Mentions(owner, projects)
	return b
}

// Know records that the project has a task under this key.
func (b ProjectBook) Know(projectID, key string) {
	key = strings.ToUpper(key)
	prefix, _, ok := strings.Cut(key, "-")
	if !ok || prefix == "" {
		return
	}
	for m, k := range map[*map[string][]string]string{&b.keys: key, &b.prefixes: prefix} {
		if !slices.Contains((*m)[k], projectID) {
			(*m)[k] = append((*m)[k], projectID)
		}
	}
}

func (b ProjectBook) has(projectID string) bool {
	return slices.ContainsFunc(b.Projects, func(p ProjectRef) bool { return p.ID == projectID })
}

// ProjectsOf are the projects a task key may be of: those that have a task under it, else those with its prefix; the ones
// the owner named come alone when any of them is among these. In a scope of one project it is that project.
func (b ProjectBook) ProjectsOf(key string) []string {
	key = strings.ToUpper(key)
	ids := b.keys[key]
	if len(ids) == 0 {
		prefix, _, _ := strings.Cut(key, "-")
		ids = b.prefixes[prefix]
	}
	if len(ids) == 0 && len(b.Projects) == 1 {
		ids = []string{b.Projects[0].ID} // the project's tracker says whether it has the task
	}
	if named := slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return !slices.Contains(b.Named, id) }); len(named) > 0 {
		return named
	}
	return ids
}

// Clone is the book with its own record of the keys.
func (b ProjectBook) Clone() ProjectBook {
	b.keys, b.prefixes = maps.Clone(b.keys), maps.Clone(b.prefixes)
	return b
}

// Routed is one action for one project; ProjectID "" when no project of the scope fits.
type Routed struct {
	ProjectID string
	Payload   []byte
}

// Route turns one raw action of the model into actions on projects. taskProject names the project of a task id, "" for an
// unknown one. A payload that is no object is passed on as it is, to be refused as malformed.
func (b ProjectBook) Route(raw []byte, taskProject func(taskID string) string) []Routed {
	m, err := decodeObject(raw)
	if err != nil {
		return []Routed{{Payload: raw}}
	}
	typ, _ := str(m, "type")
	t := ActionType(typ)
	if t == ActionCreateTask || t == ActionCreateIssue || t == ActionCreateReport {
		return b.create(m, raw)
	}
	if _, hinted := m["project"]; hinted { // what else it acts on names the project
		delete(m, "project")
		raw = encode(m, raw)
	}
	switch {
	case slices.Contains(fields[t], "key"):
		key, _ := str(m, "key")
		return b.byKey(strings.ToUpper(strings.TrimSpace(key)), m, raw)
	}
	id, _ := str(m, "taskId")
	var ids []string
	if json.Unmarshal(m["taskIds"], &ids) == nil && len(ids) > 0 {
		id = ids[0] // the others must be the same project's: the decision checks that
	}
	if id == "" {
		return []Routed{{Payload: raw}}
	}
	return []Routed{{ProjectID: taskProject(strings.TrimSpace(id)), Payload: raw}}
}

func (b ProjectBook) create(m map[string]json.RawMessage, raw []byte) []Routed {
	want, _ := str(m, "project")
	delete(m, "project")
	delete(m, "choice")
	one := func(id string) []Routed { return []Routed{{ProjectID: id, Payload: encode(m, raw)}} }
	candidates := b.Named
	switch {
	case len(candidates) == 1:
		return one(candidates[0])
	case want != "" && !b.has(want):
		return one(want) // outside the scope: refused, and audited under what was asked
	case len(candidates) > 1 && slices.Contains(candidates, want):
		return one(want)
	case len(candidates) == 0:
		for _, p := range b.Projects {
			candidates = append(candidates, p.ID)
		}
	}
	if len(candidates) == 1 {
		return one(candidates[0])
	}
	return choose(candidates, want, m, raw)
}

func (b ProjectBook) byKey(key string, m map[string]json.RawMessage, raw []byte) []Routed {
	ids := b.ProjectsOf(key)
	switch len(ids) {
	case 0:
		return []Routed{{Payload: raw}}
	case 1:
		return []Routed{{ProjectID: ids[0], Payload: raw}}
	}
	return choose(ids, "", m, raw)
}

// choose is one held action per candidate project, the suggested one first.
func choose(ids []string, first string, m map[string]json.RawMessage, raw []byte) []Routed {
	ids = slices.Clone(ids)
	if i := slices.Index(ids, first); i > 0 {
		ids = append([]string{first}, slices.Delete(ids, i, i+1)...)
	}
	m["choice"] = json.RawMessage("true")
	payload := encode(m, raw)
	var out []Routed
	for _, id := range ids[:min(len(ids), MaxProjectChoices)] {
		out = append(out, Routed{ProjectID: id, Payload: payload})
	}
	return out
}

func encode(m map[string]json.RawMessage, raw []byte) []byte {
	b, err := json.Marshal(m)
	if err != nil {
		return raw
	}
	return b
}

var (
	keyNumber      = regexp.MustCompile(`^[- ][0-9]`)
	projectMarkers = map[string]bool{"в": true, "во": true, "на": true, "по": true, "для": true, "у": true,
		"in": true, "into": true, "for": true, "on": true, "at": true}
	projectNouns  = map[string]bool{"проект": true, "проекте": true, "проекта": true, "проекту": true, "project": true, "репозитории": true}
	projectFiller = map[string]bool{"the": true, "our": true, "нашем": true, "моем": true}
)

var latin = strings.NewReplacer("а", "a", "б", "b", "в", "v", "г", "g", "д", "d", "е", "e", "ё", "e", "ж", "zh", "з", "z",
	"и", "i", "й", "y", "к", "k", "л", "l", "м", "m", "н", "n", "о", "o", "п", "p", "р", "r", "с", "s", "т", "t", "у", "u",
	"ф", "f", "х", "h", "ц", "ts", "ч", "ch", "ш", "sh", "щ", "sch", "ы", "y", "э", "e", "ю", "yu", "я", "ya", "ъ", "", "ь", "")

// sameName reports that a said word is the name's word, spelled in either alphabet and in any case ending.
func sameName(said, name string) bool {
	a, b := latin.Replace(said), latin.Replace(name)
	if a == b {
		return true
	}
	d := utf8.RuneCountInString(a) - utf8.RuneCountInString(b)
	return len(b) >= 4 && d >= -2 && d <= 2 && same(a, b)
}

func nameWords(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

// Mentions returns the projects the owner's words name ("в дабро", "in the kindevai project", "shop: ..."), in the
// scope's order, and the words without those namings. Quoted and fenced lines name nothing; a name said without a
// preposition is just a word.
func Mentions(owner string, projects []ProjectRef) (ids []string, rest string) {
	named := map[string]bool{}
	var lines []string
	fenced := false
	for _, line := range strings.Split(owner, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
			fenced = !fenced
		} else if !fenced && !strings.HasPrefix(t, ">") {
			line = cutMentions(line, projects, named)
		}
		lines = append(lines, line)
	}
	for _, p := range projects {
		if named[p.ID] {
			ids = append(ids, p.ID)
		}
	}
	return ids, strings.Join(lines, "\n")
}

func cutMentions(line string, projects []ProjectRef, named map[string]bool) string {
	locs := wordAt.FindAllStringIndex(line, -1)
	words := make([]string, len(locs))
	for i, l := range locs {
		words[i] = strings.ReplaceAll(strings.ToLower(line[l[0]:l[1]]), "ё", "е")
	}
	// fits is how many words from i on say the project's name or slug.
	fits := func(i int, p ProjectRef) int {
		best := 0
		for _, name := range [][]string{nameWords(p.Name), nameWords(p.Slug)} {
			n := len(name)
			if n == 0 || n <= best || i+n > len(words) {
				continue
			}
			ok := true
			for j, w := range name {
				ok = ok && sameName(words[i+j], w)
			}
			if ok {
				best = n
			}
		}
		return best
	}
	var cut [][2]int
	for i := 0; i < len(words); i++ {
		at := i
		marked := false
		if projectMarkers[words[at]] {
			at, marked = at+1, true
		}
		for at < len(words) && (projectNouns[words[at]] || marked && projectFiller[words[at]]) {
			marked = marked || projectNouns[words[at]]
			at++
		}
		for _, p := range projects {
			n := fits(at, p)
			if n == 0 || !marked && (at != 0 || !strings.HasPrefix(strings.TrimSpace(line[locs[at+n-1][1]:]), ":")) {
				continue
			}
			end := at + n
			if keyNumber.MatchString(line[locs[end-1][1]:]) {
				continue // "in BETA-1" is a task's key, not the project's name
			}
			if end < len(words) && projectNouns[words[end]] {
				end++
			}
			named[p.ID] = true
			cut = append(cut, [2]int{locs[i][0], locs[end-1][1]})
			i = end - 1
			break
		}
	}
	for _, c := range slices.Backward(cut) {
		line = line[:c[0]] + line[c[1]:]
	}
	return line
}
