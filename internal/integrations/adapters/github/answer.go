package github

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
)

// Answer sizes (KIN-347). GitHub answers with whole objects whatever is asked for: a repository is 5-10 KiB (an
// organisation's more), a pull request carries two of them and a text of up to 64 Ki characters. The limits only stop
// an answer no real GitHub gives; they are far above the largest realistic one. Lists are decoded element by element,
// so a page costs the memory of one element, not of the page.
const (
	// maxResponseBytes bounds one object.
	maxResponseBytes = 4 << 20
	// maxListBytes bounds one page of a list: 100 check runs each carry up to 128 KiB of output (KIN-106).
	maxListBytes = 32 << 20
)

// errTooLarge marks an answer longer than our limit.
var errTooLarge = errors.New("answer over the size limit")

// tooLarge is the failure of an answer cut by our own limit: GitHub is fine and asking again gives the same answer, so
// it is permanent for the outbox.
func tooLarge(limit int64) *failure {
	return &failure{"too_large", fmt.Sprintf("over %d KiB", limit>>10)}
}

var errAnswerTooLarge = messaging.Permanent(domain.ErrGitHubAnswerTooLarge)

// answerReader reads at most limit bytes of an answer and remembers why reading stopped, which a JSON decoder would
// report as malformed JSON.
type answerReader struct {
	r    io.Reader
	left int64
	err  error // errTooLarge or a network error; nil at the regular end
}

func (a *answerReader) Read(p []byte) (int, error) {
	if a.err != nil {
		return 0, a.err
	}
	// One byte more than allowed tells an answer of exactly the limit from a longer one.
	if int64(len(p)) > a.left+1 {
		p = p[:a.left+1]
	}
	n, err := a.r.Read(p)
	if int64(n) > a.left {
		n, a.err = int(a.left), errTooLarge
		a.left = 0
		return n, a.err
	}
	a.left -= int64(n)
	if err != nil && !errors.Is(err, io.EOF) {
		a.err = err
	}
	return n, err
}

// streamed is an answer that decodes itself from the stream instead of being buffered whole; it may be maxListBytes long.
type streamed interface {
	decode(dec *json.Decoder) error
}

// decodeAnswer reads the answer into out and names what went wrong: our limit, the network or the answer itself.
func decodeAnswer(body io.Reader, out any) error {
	limit, decode := int64(maxResponseBytes), func(dec *json.Decoder) error { return dec.Decode(out) }
	if s, ok := out.(streamed); ok {
		limit, decode = maxListBytes, s.decode
	}
	r := &answerReader{r: body, left: limit}
	err := decode(json.NewDecoder(r))
	switch {
	case err == nil:
		return nil
	case errors.Is(r.err, errTooLarge):
		return tooLarge(limit)
	case r.err != nil:
		return &failure{"unreachable", networkDetail(r.err)}
	}
	return &failure{"bad_response", ""}
}

// list is one page of a listing, decoded element by element: a bare JSON array (Key "") or the array under Key of an
// object with a total. Everything else in the object is skipped without being kept.
type list[T any] struct {
	Key   string
	Count string // the member that holds the total, e.g. "total_count"
	Total int
	Items []T
}

func (l *list[T]) decode(dec *json.Decoder) error {
	if l.Key == "" {
		return l.items(dec)
	}
	if err := expect(dec, '{'); err != nil {
		return err
	}
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return err
		}
		switch t {
		case l.Key:
			err = l.items(dec)
		case l.Count:
			err = dec.Decode(&l.Total)
		default:
			err = skipValue(dec)
		}
		if err != nil {
			return err
		}
	}
	return expect(dec, '}')
}

func (l *list[T]) items(dec *json.Decoder) error {
	t, err := dec.Token()
	if err != nil || t == nil { // null: no items
		return err
	}
	if t != json.Delim('[') {
		return fmt.Errorf("unexpected %v", t)
	}
	for dec.More() {
		var v T
		if err := dec.Decode(&v); err != nil {
			return err
		}
		l.Items = append(l.Items, v)
	}
	return expect(dec, ']')
}

func expect(dec *json.Decoder, want json.Delim) error {
	t, err := dec.Token()
	if err != nil {
		return err
	}
	if t != want {
		return fmt.Errorf("unexpected %v", t)
	}
	return nil
}

// skipValue reads past one value, token by token.
func skipValue(dec *json.Decoder) error {
	depth := 0
	for {
		t, err := dec.Token()
		if err != nil {
			return err
		}
		switch t {
		case json.Delim('{'), json.Delim('['):
			depth++
		case json.Delim('}'), json.Delim(']'):
			depth--
		}
		if depth == 0 {
			return nil
		}
	}
}
