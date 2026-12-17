// Package decisioncb signs the callback data of the option buttons of an agent's decision request in Telegram
// (KIN-498). A button's data is "dq:<decision id>:<option index>:<mac>": the MAC is an HMAC-SHA256 with the
// installation's server key over the request, the option (its index and id), the Telegram user the message went to
// and the platform user it was meant for, cut to 128 bits. The data holds no secret and fits Telegram's 64 bytes; a press verifies only for the recipient
// it was made for while that account is still linked to the same platform user, for the option it names and under the
// server's key. Single use and expiry are the request's: it
// can be answered once, while open and before its expiry (the workflow checks both at press time).
package decisioncb

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"regexp"
	"strconv"
	"strings"
)

// Prefix starts every decision button's data (the Telegram update poller routes on it).
const Prefix = "dq:"

// MaxBytes is Telegram's bound of callback_data.
const MaxBytes = 64

// MaxOptions is how many options a request may offer (the index is one digit).
const MaxOptions = 6

const (
	macBytes   = 16
	macChars   = 22 // base64url of macBytes, no padding
	domainSalt = "kindevai/decision-callback/v1"
)

var (
	idRe  = regexp.MustCompile(`^[A-Za-z0-9]{1,32}$`)
	macRe = regexp.MustCompile(`^[A-Za-z0-9_-]{22}$`)
)

// ErrMalformed: the data is not a decision button's.
var ErrMalformed = errors.New("decisioncb: malformed callback data")

// Callback is a parsed, not yet verified, button press.
type Callback struct {
	DecisionID string
	Option     int // index into the request's options
	mac        []byte
}

// Is reports whether data is meant for a decision request (a cheap filter; Parse and Verify decide).
func Is(data string) bool { return strings.HasPrefix(data, Prefix) }

func mac(key []byte, decisionID string, option int, optionID string, telegramID int64, userID string) []byte {
	m := hmac.New(sha256.New, key)
	for _, part := range []string{domainSalt, decisionID, strconv.Itoa(option), optionID, strconv.FormatInt(telegramID, 10), userID} {
		m.Write([]byte(part))
		m.Write([]byte{0})
	}
	return m.Sum(nil)[:macBytes]
}

// Sign returns the data of the button choosing the option at index option (id optionID) of the request decisionID in
// the message sent to the Telegram user telegramID for the platform user userID.
func Sign(key []byte, decisionID string, option int, optionID string, telegramID int64, userID string) (string, error) {
	if len(key) == 0 || !idRe.MatchString(decisionID) || option < 0 || option >= MaxOptions || optionID == "" || userID == "" {
		return "", ErrMalformed
	}
	d := Prefix + decisionID + ":" + strconv.Itoa(option) + ":" +
		base64.RawURLEncoding.EncodeToString(mac(key, decisionID, option, optionID, telegramID, userID))
	if len(d) > MaxBytes {
		return "", ErrMalformed
	}
	return d, nil
}

// Parse reads a button's data; ErrMalformed for anything else.
func Parse(data string) (Callback, error) {
	rest, ok := strings.CutPrefix(data, Prefix)
	if !ok || len(data) > MaxBytes {
		return Callback{}, ErrMalformed
	}
	parts := strings.Split(rest, ":")
	if len(parts) != 3 || !idRe.MatchString(parts[0]) || len(parts[1]) != 1 || !macRe.MatchString(parts[2]) {
		return Callback{}, ErrMalformed
	}
	i, err := strconv.Atoi(parts[1])
	if err != nil || i < 0 || i >= MaxOptions {
		return Callback{}, ErrMalformed
	}
	m, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(m) != macBytes {
		return Callback{}, ErrMalformed
	}
	return Callback{DecisionID: parts[0], Option: i, mac: m}, nil
}

// Verify reports, in constant time, whether the press was signed with key for the option optionID (the request's
// option at the index), pressed by the Telegram user it was sent to and that account still linked to the platform user
// userID it was meant for.
func (c Callback) Verify(key []byte, optionID string, from int64, userID string) bool {
	if len(key) == 0 || len(c.mac) != macBytes || optionID == "" || userID == "" {
		return false
	}
	return hmac.Equal(c.mac, mac(key, c.DecisionID, c.Option, optionID, from, userID))
}
