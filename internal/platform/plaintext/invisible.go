package plaintext

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// What a person cannot see and a program still reads (KIN-618). This is the one set for every text a person reads
// before it is run or sent on: the project chat's cards and the workflow's plans, decisions and pull requests.

const zwnj, zwj = '\u200c', '\u200d'

func joiner(r rune) bool { return r == zwnj || r == zwj }

// invisible reports the characters that are dropped wherever they stand: every format character (bidi controls, zero
// widths, Unicode tags) but the two joiners that writing systems and emoji need, the default-ignorable code points that
// are no format characters (the grapheme joiner, the fillers, the unassigned ones), the plane 14 block (tags,
// supplementary variation selectors) and the blank Braille pattern.
func invisible(r rune) bool {
	switch {
	case joiner(r):
		return false
	case r >= 0xE0000 && r <= 0xE0FFF, r == '\u2800':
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

// Clean is s without what a person cannot see. Line breaks, controls (the caller's rule), emoji and every writing
// system stay. A variation selector stays only as the single one of a character it can change, and a joiner only alone
// between two characters that can use it, so neither can be stacked to hide data. Clean(Clean(s)) == Clean(s).
func Clean(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	var last, held rune // the last rune kept, and the joiner that waits for the one after it
	joiners := 0        // how many joiners in a row follow last
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		switch {
		case invisible(r):
		case joiner(r):
			held = r
			joiners++
		case unicode.Is(unicode.Variation_Selector, r) && (joiners > 0 || !selectable(last)):
		default:
			if joiners == 1 && joinable(last) && joinable(r) {
				b.WriteRune(held)
			}
			b.WriteString(s[i : i+n]) // the bytes as they are: invalid UTF-8 stays for the caller to refuse
			last, joiners = r, 0
		}
		i += n
	}
	return b.String()
}

// HiddenInPath reports a path or key holding anything that could make it read as another one (KIN-618): all that
// Clean drops anywhere, and every joiner, variation selector and line separator. Such a value is refused, not cleaned.
func HiddenInPath(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool {
		return invisible(r) || joiner(r) || r == '\u2028' || r == '\u2029' || unicode.Is(unicode.Variation_Selector, r)
	})
}
