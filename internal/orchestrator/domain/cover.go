package domain

import (
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// A run of the main chat (KIN-653) covers the projects one runner may be told of. The others are left out of its prompt,
// and the person is told which and why.

// UncoveredReason says why a project is left out of a run.
type UncoveredReason string

// Reasons a project is left out.
const (
	UncoveredNoRunner     UncoveredReason = "no_runner"     // no online runner may serve it
	UncoveredNoAgent      UncoveredReason = "no_agent"      // no permitted AI CLI of its runners can answer now
	UncoveredOtherMachine UncoveredReason = "other_machine" // served, but not together with the covered ones
)

// Uncovered is a project of the chat a run does not cover.
type Uncovered struct {
	ProjectID, Name string
	Reason          UncoveredReason
}

// maxUncoveredNamed bounds the projects the line names.
const maxUncoveredNamed = 8

var uncoveredWords = map[UncoveredReason][2]string{
	UncoveredNoRunner:     {"no machine online for it", "нет машины в сети"},
	UncoveredNoAgent:      {"no AI program can answer for it now", "ни одна ИИ-программа сейчас не может по нему отвечать"},
	UncoveredOtherMachine: {"another machine serves it", "его обслуживает другая машина"},
}

// UncoveredLine is the one line the chat adds to an answer that left projects out, in Russian when the person wrote in
// Cyrillic, else in English. Project names are text people wrote.
func UncoveredLine(list []Uncovered, words string) string {
	ru := 0
	if strings.ContainsFunc(words, func(r rune) bool { return unicode.Is(unicode.Cyrillic, r) }) {
		ru = 1
	}
	var parts []string
	for _, u := range list[:min(len(list), maxUncoveredNamed)] {
		parts = append(parts, oneLine(Line(u.Name), maxProjectName)+" ("+uncoveredWords[u.Reason][ru]+")")
	}
	if more := len(list) - maxUncoveredNamed; more > 0 {
		parts = append(parts, [2]string{"and " + strconv.Itoa(more) + " more", "и ещё " + strconv.Itoa(more)}[ru])
	}
	return [2]string{"Not covered in this answer: ", "В этот ответ не вошли проекты: "}[ru] + strings.Join(slices.Clip(parts), ", ") + "."
}
