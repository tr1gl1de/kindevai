package plaintext

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// What a person cannot see and a program still reads (KIN-618). This is the one set for every text a person reads
// before it is run or sent on: the project chat's cards and the workflow's plans, decisions and pull requests.

const zwnj, zwj = '\u200c', '\u200d'

func joiner(r rune) bool { return r == zwnj || r == zwj }

// prepended reports the format characters that are drawn, before the digits they belong to. One stays at a time.
func prepended(r rune) bool { return unicode.Is(unicode.Prepended_Concatenation_Mark, r) }

// invisible reports the characters that are dropped wherever they stand: every format character (bidi controls, zero
// widths, Unicode tags) but the two joiners that writing systems and emoji need and the signs that stand before an
// Arabic, Syriac or Kaithi number (they are seen), the default-ignorable code points that are no format characters (the
// grapheme joiner, the fillers, the unassigned ones) and the plane 14 block. Known losses of that block: the
// ideographic variation selectors of rare CJK glyph forms, and the tags of the subdivision flags (England, Scotland,
// Wales show as a black flag).
func invisible(r rune) bool {
	switch {
	case joiner(r), prepended(r):
		return false
	case r >= 0xE0000 && r <= 0xE0FFF:
		return true
	}
	return unicode.In(r, unicode.Cf, unicode.Other_Default_Ignorable_Code_Point)
}

// selectable reports whether a variation selector after r can change what is shown. Emoji need U+FE0F (and U+FE0E),
// CJK and Mongolian text their own selectors, so they cannot all be dropped; a selector after nothing, after a space or
// after a Latin, Cyrillic or Greek letter shows nothing and only carries data.
func selectable(r rune) bool {
	return r != 0 && !joiner(r) && !unicode.Is(unicode.Variation_Selector, r) && !unicode.IsSpace(r) && !unicode.IsControl(r) &&
		(!unicode.IsLetter(r) || !unicode.In(r, unicode.Latin, unicode.Cyrillic, unicode.Greek))
}

// joinable reports whether a joiner beside r can change what is shown: a letter or mark of a writing system other than
// Latin, Cyrillic and Greek (U+FE0F of an emoji is a mark), or a symbol, which emoji are.
func joinable(r rune) bool {
	if unicode.In(r, unicode.So, unicode.Sk, unicode.Sm) {
		return true
	}
	return (unicode.IsLetter(r) || unicode.IsMark(r)) && !unicode.In(r, unicode.Latin, unicode.Cyrillic, unicode.Greek)
}

// selects reports whether the variation selector sel after last is kept; rest is what follows sel. After a digit or a
// symbol only the emoji and text selectors can change what is shown, and after an ASCII character only as a keycap.
func selects(last, sel rune, rest string) bool {
	switch {
	case !selectable(last):
		return false
	case unicode.IsLetter(last) || unicode.IsMark(last):
		return true
	case last < utf8.RuneSelf:
		return sel == '\ufe0f' && strings.ContainsRune("#*0123456789", last) && strings.HasPrefix(rest, "\u20e3")
	}
	return (sel == '\ufe0f' || sel == '\ufe0e') && !unicode.IsNumber(last)
}

// maxMarks bounds the combining marks in a row (KIN-620): real writing stacks a few, a longer run is noise or data.
const maxMarks = 8

// typographic reports the spaces of typesetting that nobody types and nobody tells from a space, and the blank Braille
// pattern (KIN-620). The no-break spaces and the ideographic one stay.
func typographic(r rune) bool {
	return r == '\u1680' || r >= '\u2000' && r <= '\u200a' || r == '\u205f' || r == '\u2800'
}

func plainSpaces(s string) string {
	return strings.Map(func(r rune) rune {
		if typographic(r) {
			return ' '
		}
		return r
	}, s)
}

// Hidden reports text holding something a person cannot see, which Clean drops. A typographic space is seen.
func Hidden(s string) bool { return Clean(s) != plainSpaces(s) }

// Clean is s without what a person cannot see. Line breaks, controls (the caller's rule), emoji and every writing
// system stay. A variation selector stays only as the single one of a character it can change, and a joiner only alone
// between two characters that can use it, so neither can be stacked to hide data; runs of combining marks are cut and
// typographic spaces become plain ones. Clean(Clean(s)) == Clean(s).
func Clean(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	var last, held rune    // the last rune kept, and the joiner that waits for the one after it
	joiners, marks := 0, 0 // how many joiners in a row follow last, and combining marks end what is written
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		switch {
		case invisible(r):
		case joiner(r):
			held = r
			joiners++
		case unicode.Is(unicode.Variation_Selector, r) && (joiners > 0 || !selects(last, r, s[i+n:])):
		case marks >= maxMarks && unicode.In(r, unicode.Mn, unicode.Me):
		case prepended(r) && prepended(last):
		default:
			if unicode.In(r, unicode.Mn, unicode.Me) {
				marks++
			} else {
				marks = 0
			}
			if joiners == 1 && joinable(last) && joinable(r) {
				b.WriteRune(held)
			}
			if typographic(r) {
				b.WriteByte(' ')
				r = ' '
			} else {
				b.WriteString(s[i : i+n]) // the bytes as they are: invalid UTF-8 stays for the caller to refuse
			}
			last, joiners = r, 0
		}
		i += n
	}
	return b.String()
}

// HiddenInPath reports a path or key holding anything that could make it read as another one (KIN-618): all that
// Clean changes, every joiner, variation selector and line separator, control characters and U+FFFD, which is what bad
// bytes of a name become on their way here in JSON. Such a value is refused
// where the platform takes it, and rated highest and quoted where it only reports it (KIN-620).
func HiddenInPath(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool {
		return invisible(r) || joiner(r) || unicode.IsControl(r) || r == utf8.RuneError || r == '\u2028' || r == '\u2029' || unicode.Is(unicode.Variation_Selector, r)
	}) || Clean(s) != s
}

// maxShownPath bounds the bytes of a path that is quoted.
const maxShownPath = 200

// ShownPath is a reported path as a person reads it: as it is, or quoted with every hidden character spelled out when
// it could read as another one.
func ShownPath(p string) string {
	if !HiddenInPath(p) {
		return p
	}
	return strconv.QuoteToASCII(p[:min(len(p), maxShownPath)])
}

// ShownPaths is ShownPath of each, in a new slice.
func ShownPaths(ps []string) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = ShownPath(p)
	}
	return out
}
