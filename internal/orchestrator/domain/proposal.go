package domain

import (
	"encoding/json"
	"slices"
	"strings"
	"unicode"

	"github.com/tr1gl1de/kindevai/internal/platform/plaintext"
)

// What a person is shown before they confirm (KIN-582) comes from the same decode as what runs.

// Step is one step of a proposed plan, with the fields of the workflow's plan step and no other. Every string is the
// model's text: shown as text.
type Step struct {
	Key          string   `json:"key,omitempty"`
	Title        string   `json:"title,omitempty"`
	Repository   string   `json:"repository,omitempty"`
	Role         string   `json:"role,omitempty"`
	Scope        []string `json:"scope,omitempty"`
	DependsOn    []string `json:"dependsOn,omitempty"`
	Reads        []string `json:"reads,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
}

// PlanStepView is a proposed step against the current plan: Change is "added", "changed" or "" (the same, or unknown).
type PlanStepView struct {
	Step
	Change  string   `json:"change,omitempty"`
	Changed []string `json:"changed,omitempty"` // the fields that differ
}

// Proposal is what an action asks to apply.
type Proposal struct {
	Title, Text string
	Steps       []PlanStepView
	Removed     []Step // steps of the current plan the new one drops
	// PlanRevision is the revision the steps were compared with; 0: not compared.
	PlanRevision int
	Stage        string // of set_stage
}

// ProposalOf reads a stored payload as the executor would; false for a payload that could not run.
func ProposalOf(payload string) (Proposal, bool) {
	a, err := ParseAction([]byte(payload))
	if err != nil {
		return Proposal{}, false
	}
	p := Proposal{Title: a.Title, Text: a.Text, Stage: a.Stage}
	for _, s := range a.Plan {
		p.Steps = append(p.Steps, PlanStepView{Step: s})
	}
	return p, true
}

// DiffPlan compares the proposed steps with the current plan's, matching them by key. The current plan is compared as it
// is, so that nothing cleaning would hide there passes for unchanged; a removed step is shown cleaned.
func DiffPlan(current, proposed []Step) (steps []PlanStepView, removed []Step) {
	was := map[string]Step{}
	for _, s := range current {
		s = s.normal()
		was[s.Key] = s
	}
	kept := map[string]bool{}
	for _, s := range proposed {
		v := PlanStepView{Step: s}
		if old, ok := was[s.Key]; !ok || kept[s.Key] {
			v.Change = "added"
		} else {
			kept[s.Key] = true
			if v.Changed = old.differs(s); len(v.Changed) > 0 {
				v.Change = "changed"
			}
		}
		steps = append(steps, v)
	}
	for _, s := range current {
		if s = s.normal(); !kept[s.Key] {
			removed = append(removed, s.shown())
		}
	}
	return steps, removed
}

// shown is a step of the current plan as a card may show it.
func (s Step) shown() Step {
	s.Key, s.Title, s.Repository, s.Role = line(s.Key), line(s.Title), line(s.Repository), line(s.Role)
	for _, xs := range []*[]string{&s.Scope, &s.DependsOn, &s.Reads, &s.Capabilities} {
		var out []string
		for _, x := range *xs {
			out = append(out, line(x))
		}
		*xs = out
	}
	return s
}

func (s Step) differs(o Step) []string {
	var out []string
	for _, f := range []struct {
		name string
		same bool
	}{
		{"title", s.Title == o.Title},
		{"repository", s.Repository == o.Repository},
		{"role", role(s.Role) == role(o.Role)},
		{"scope", slices.Equal(s.Scope, o.Scope)},
		{"dependsOn", slices.Equal(s.DependsOn, o.DependsOn)},
		{"reads", slices.Equal(s.Reads, o.Reads)},
		{"capabilities", slices.Equal(s.Capabilities, o.Capabilities)},
	} {
		if !f.same {
			out = append(out, f.name)
		}
	}
	return out
}

// role names the default the workflow gives a step without one.
func role(r string) string {
	if r == "" {
		return "implementer"
	}
	return r
}

// normal is the workflow's normal form of a step: trimmed, sets sorted, own repository not read.
func (s Step) normal() Step {
	s.Key, s.Title = strings.TrimSpace(s.Key), strings.TrimSpace(s.Title)
	s.Repository, s.Role = strings.TrimSpace(s.Repository), strings.TrimSpace(s.Role)
	s.Scope, s.DependsOn, s.Capabilities = set(s.Scope), set(s.DependsOn), set(s.Capabilities)
	s.Reads = slices.DeleteFunc(set(s.Reads), func(r string) bool { return strings.EqualFold(r, s.Repository) })
	if len(s.Reads) == 0 {
		s.Reads = nil
	}
	return s
}

func set(xs []string) []string {
	var out []string
	for _, x := range xs {
		out = append(out, strings.TrimSpace(x))
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// visible makes the step's title what a person sees, and refuses a name (a key, a repository, a path) that cleaning would
// change: a name is never rewritten.
func (s Step) visible() (Step, error) {
	for _, name := range slices.Concat([]string{s.Key, s.Repository, s.Role}, s.Scope, s.DependsOn, s.Reads, s.Capabilities) {
		if line(name) != strings.TrimSpace(name) {
			return Step{}, invalid("a step names something with characters that cannot be shown")
		}
	}
	title := line(s.Title)
	if title == "" && s.Title != "" {
		return Step{}, invalid("a step's title has nothing to see")
	}
	s.Title = title
	return s, nil
}

var stepFields = []string{"key", "title", "repository", "role", "scope", "dependsOn", "reads", "capabilities"}

// parseSteps decodes the steps strictly: exact keys only, none twice (decodeObject), strings and lists of strings. So no
// decoder, however it matches keys, can read a step differently from what was shown.
func parseSteps(raw []json.RawMessage) ([]Step, error) {
	out := make([]Step, 0, len(raw))
	for _, r := range raw {
		m, err := decodeObject(r)
		if err != nil {
			return nil, err
		}
		for k := range m {
			if !slices.Contains(stepFields, k) {
				return nil, invalid("a step takes no %q", k)
			}
		}
		b, err := json.Marshal(m)
		if err != nil {
			return nil, invalid("a step cannot be read")
		}
		var s Step
		if err := json.Unmarshal(b, &s); err != nil {
			return nil, invalid("a step's field has the wrong type")
		}
		s, err = s.visible()
		if err != nil {
			return nil, err
		}
		out = append(out, s.normal())
	}
	return out, nil
}

// clean is untrusted text without control and invisible characters; line breaks stay.
func clean(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		switch {
		case r == '\u2028', r == '\u2029':
			return '\n'
		case unicode.IsControl(r) && r != '\n':
			return ' '
		}
		return r
	}, plaintext.Clean(strings.ToValidUTF8(s, ""))))
}

// line is clean text on one line.
func line(s string) string { return strings.Join(strings.Fields(clean(s)), " ") }

// Line is untrusted text made one visible line, for a title shown outside this package.
func Line(s string) string { return line(s) }

// Clean is untrusted text without what a person cannot see, as a proposal carries it.
func Clean(s string) string { return clean(s) }
