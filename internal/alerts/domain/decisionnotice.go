package domain

import (
	"strings"
	"time"
	"unicode"

	"github.com/tr1gl1de/kindevai/internal/platform/plaintext"
)

// Decision requests answered from Telegram (KIN-498): the notice of a waiting request offers its options as buttons
// when the owner may answer it in a chat; once the request closes, the message is edited to say how it ended.

// DecisionOption is an option of a decision request as its message shows it.
type DecisionOption struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// MaxDecisionButtons is how many options a message offers (a request has at most six).
const MaxDecisionButtons = 6

// maxButtonLabel bounds an option's button label, in characters.
const maxButtonLabel = 48

// DecisionButtonLabel is an option's label as a button: the agent's untrusted text on one line, without control or
// invisible formatting characters, defanged and clipped.
func DecisionButtonLabel(label string) string {
	s := strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t':
			return ' '
		case unicode.IsControl(r) || unicode.Is(unicode.Cf, r):
			return -1
		}
		return r
	}, label)
	s = strings.Join(strings.Fields(plaintext.Defang(s)), " ")
	if s == "" {
		return "—"
	}
	return clipRunes(s, maxButtonLabel)
}

// DecisionStatus is how a request ended, as its messages show it.
type DecisionStatus struct {
	State   string // answered, expired, cancelled
	Label   string // answered: the option's label (untrusted)
	By      string // answered: the login of who answered ("" for nobody in particular)
	Channel string // answered: telegram or web
	Words   bool   // answered in the owner's own words (no option): the line says so
	At      time.Time
}

const statusTime = "2006-01-02 15:04 UTC"

func (s DecisionStatus) line(l Language) string {
	at := s.At.UTC().Format(statusTime)
	ru := lang(l) == LangRU
	switch s.State {
	case "answered":
		var where string
		switch {
		case s.Channel == "telegram" && ru:
			where = "в Telegram"
		case s.Channel == "telegram":
			where = "in Telegram"
		case ru:
			where = "в приложении"
		default:
			where = "in the app"
		}
		who := clip(s.By)
		if who == "" {
			who = "—"
		}
		label := DecisionButtonLabel(s.Label)
		if s.Words {
			if ru {
				return "Ответ своими словами — " + who + ", " + where + ", " + at + "."
			}
			return "Answered in their own words — " + who + ", " + where + ", " + at + "."
		}
		if ru {
			return "Ответ: «" + label + "» — " + who + ", " + where + ", " + at + "."
		}
		return "Answered: «" + label + "» — " + who + ", " + where + ", " + at + "."
	case "expired":
		if ru {
			return "Запрос решения истёк " + at + ": никто не ответил вовремя."
		}
		return "The decision request expired at " + at + ": nobody answered in time."
	default:
		if ru {
			return "Запрос решения отменён " + at + ": шаг его больше не ждёт."
		}
		return "The decision request was cancelled at " + at + ": the step no longer waits for it."
	}
}

// DecisionClosedText is the message text after the request closed: the original text (clipped to leave room) and
// the status below it, within Telegram's limit.
func DecisionClosedText(l Language, original string, s DecisionStatus) string {
	status := s.line(l)
	room := maxMessage - len([]rune(status)) - 2
	return clipRunes(original, max(room, 0)) + "\n\n" + status
}
