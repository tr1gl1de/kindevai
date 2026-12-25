package domain

import (
	"regexp"
	"strings"
	"unicode"
)

// How the owner's words are read (KIN-539, KIN-562), shared by the run's policy and the tracker's gate.

var (
	// SentenceEnd and ClauseSplit cut a text into what one request can be said in.
	SentenceEnd = regexp.MustCompile(`[.!?？！。\n]+`)
	ClauseSplit = regexp.MustCompile(`[;,；，]+`)
	// PoliteComma keeps "please," with what it asks for.
	PoliteComma = regexp.MustCompile(`(?i)(please|пожалуйста)\s*,`)
	negators    = map[string]bool{"not": true, "no": true, "never": true, "cannot": true, "cant": true, "dont": true, "wont": true,
		"не": true, "ни": true, "нет": true, "нельзя": true, "никогда": true}
)

// OwnLines drops what is not the owner's own instruction: fenced and indented code, and quoted lines (">"), where pasted
// material (a file, a log, another person's message) can hold "create a task ..." lines (KIN-562).
func OwnLines(text string) string {
	var out []string
	fenced := false
	for _, line := range strings.Split(text, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
			fenced = !fenced
			continue
		}
		if fenced || strings.HasPrefix(t, ">") || strings.HasPrefix(line, "    ") || strings.HasPrefix(line, "\t") {
			continue
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

// Negated reports whether a clause holds a negator anywhere: English not/no/never/cannot and any n't, Russian не/ни/нельзя/никогда.
func Negated(clause string) bool {
	for _, w := range strings.FieldsFunc(strings.ToLower(clause), func(r rune) bool { return !unicode.IsLetter(r) && r != '\'' && r != '’' }) {
		if negators[w] || strings.HasSuffix(w, "n't") || strings.HasSuffix(w, "n’t") {
			return true
		}
	}
	return false
}

// BodyFence quotes the owner's own message as the body of a task created on its own. The fence is longer than any
// backtick run inside, so the message cannot close it early.
func BodyFence(owner string) string {
	run, longest := 0, 0
	for _, r := range owner {
		if r == '`' {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	fence := strings.Repeat("`", max(3, longest+1))
	return fence + "owner\n" + strings.TrimSpace(owner) + "\n" + fence
}
