package domain

import (
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

// ReplyPiece is a part of the reply's text. Start: a reply begins with it (an earlier one is void); End: it is complete,
// or nothing more of it can be told from the rest.
type ReplyPiece struct {
	Text       string
	Start, End bool
}

// ReplyReader reads the model's output while it is written (KIN-700) and gives only the text of "reply" in the contract's
// object {"reply": "...", "actions": [...]} (ParseReply reads the complete output). Everything else is left out: prose
// around the object, a code fence, the actions, an object with other keys. An object begins on a line of its own. A raw
// control character inside a string is no JSON: a part was lost or the text block ended, so the object is given up rather
// than guess what follows. It keeps no text; the zero value is ready.
type ReplyReader struct {
	state replyState
	text  bool // something other than spaces stands on the line already
	dead  bool // the object has another key or a second reply: nothing (more) of it is shown

	str   jsonString
	key   []byte
	reply bool // the object's reply was read
	depth int  // of the value being skipped
	inStr bool // within a string of the value being skipped
}

type replyState int

const (
	replySeek   replyState = iota // outside an object
	replyKey                      // before a key or the object's end
	replyInKey                    // in a key
	replyColon                    // before the colon
	replyValue                    // before the reply's value
	replyInText                   // in the reply's text
	replySkip                     // in or after another value
)

// maxReplyKey bounds the key that is kept; the contract's are shorter.
const maxReplyKey = 16

// Write takes the next part of the output (valid UTF-8, cut anywhere between characters).
func (r *ReplyReader) Write(s string) []ReplyPiece {
	var out []ReplyPiece
	var text strings.Builder
	open := ReplyPiece{}
	flush := func(end bool) {
		open.Text, open.End = text.String(), end
		if open.Text != "" || open.Start || open.End {
			out = append(out, open)
		}
		open = ReplyPiece{}
		text.Reset()
	}
	for _, c := range s {
		first := !r.text // on its line
		switch {
		case c == '\n':
			r.text = false
		case !unicode.IsSpace(c):
			r.text = true
		}
		was := r.state
		ok := r.step(c, &text)
		if was == replyValue && r.state == replyInText {
			open.Start = true
		}
		if was == replyInText && r.state != replyInText {
			flush(true)
		}
		if !ok || was == replySeek {
			r.state = replySeek
			if c == '{' && first {
				*r = ReplyReader{state: replyKey, text: true}
			}
		}
	}
	flush(false)
	return out
}

// step takes one character; false: this is no object of the contract, or not any more.
func (r *ReplyReader) step(c rune, text *strings.Builder) bool {
	space := c == ' ' || c == '\t' || c == '\r' || c == '\n'
	switch r.state {
	case replyKey:
		switch {
		case space:
		case c == '"':
			r.state, r.key, r.str = replyInKey, r.key[:0], jsonString{}
		default: // the object's end, or no JSON
			r.state = replySeek
			return c == '}'
		}
	case replyInKey:
		var b strings.Builder
		done, ok := r.str.read(c, &b)
		if !ok {
			return false
		}
		if len(r.key) <= maxReplyKey {
			r.key = append(r.key, b.String()...)
		}
		if done {
			r.state = replyColon
		}
	case replyColon:
		if space {
			return true
		}
		if c != ':' {
			return false
		}
		r.state, r.depth, r.inStr = replySkip, 0, false
		switch key := string(r.key); {
		case key == "reply" && !r.reply && !r.dead:
			r.state, r.reply = replyValue, true
		case key != "actions":
			r.dead = true
		}
	case replyValue:
		if space {
			return true
		}
		if c == '"' {
			r.state, r.str = replyInText, jsonString{}
			return true
		}
		r.state = replySkip
		return r.skip(c)
	case replyInText:
		done, ok := r.str.read(c, text)
		if !ok {
			r.state = replySeek
			return false
		}
		if done {
			r.state = replySkip
		}
	case replySkip:
		return r.skip(c)
	}
	return true
}

// skip passes over a value up to the comma or the brace that ends it.
func (r *ReplyReader) skip(c rune) bool {
	if r.inStr {
		var none strings.Builder
		done, ok := r.str.read(c, &none)
		r.inStr = !done
		return ok
	}
	switch c {
	case '"':
		r.inStr, r.str = true, jsonString{}
	case '{', '[':
		r.depth++
	case '}', ']':
		if r.depth == 0 {
			r.state = replySeek
			return c == '}'
		}
		r.depth--
	case ',':
		if r.depth == 0 {
			r.state = replyKey
		}
	}
	return true
}

// jsonString decodes a JSON string character by character, as encoding/json does.
type jsonString struct {
	esc  bool
	hex  int  // digits of \uXXXX still to come
	unit rune // read so far
	high rune // a surrogate waiting for its other half
}

// read takes a character after the opening quote. done: it was the closing one; ok false: this is no JSON string.
func (j *jsonString) read(c rune, out *strings.Builder) (done, ok bool) {
	switch {
	case j.hex > 0:
		switch {
		case c >= '0' && c <= '9':
			c -= '0'
		case c >= 'a' && c <= 'f':
			c -= 'a' - 10
		case c >= 'A' && c <= 'F':
			c -= 'A' - 10
		default:
			return false, false
		}
		j.unit = j.unit<<4 | c
		if j.hex--; j.hex == 0 {
			j.utf16(out)
		}
		return false, true
	case j.esc:
		j.esc = false
		if c == 'u' {
			j.hex, j.unit = 4, 0
			return false, true
		}
		i := strings.IndexRune(`"\/bfnrt`, c)
		if i < 0 {
			return false, false
		}
		j.lone(out)
		out.WriteByte("\"\\/\b\f\n\r\t"[i])
		return false, true
	case c == '\\':
		j.esc = true
		return false, true
	case c < ' ':
		return false, false
	}
	j.lone(out)
	if c == '"' {
		return true, true
	}
	out.WriteRune(c)
	return false, true
}

func (j *jsonString) utf16(out *strings.Builder) {
	if j.high != 0 {
		if r := utf16.DecodeRune(j.high, j.unit); r != utf8.RuneError {
			j.high = 0
			out.WriteRune(r)
			return
		}
		j.lone(out)
	}
	if utf16.IsSurrogate(j.unit) {
		if j.high = j.unit; j.unit >= 0xdc00 { // a second half without a first
			j.lone(out)
		}
		return
	}
	out.WriteRune(j.unit)
}

// lone writes what stands for half a character whose other half did not come.
func (j *jsonString) lone(out *strings.Builder) {
	if j.high != 0 {
		j.high = 0
		out.WriteRune(utf8.RuneError)
	}
}
