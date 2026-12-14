package domain

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Telegram Login on the website (https://core.telegram.org/widgets/login#checking-authorization), used without
// Telegram's widget script: the browser is sent to oauth.telegram.org, which returns to <origin>/login/telegram with
// #tgAuthResult=<base64 JSON>. The page posts that value unchanged; only its HMAC, keyed with SHA-256 of the bot
// token, proves who the Telegram user is.

const (
	// WebLoginMaxAge bounds how old a signed Telegram Login result may be.
	WebLoginMaxAge = 10 * time.Minute
	// webLoginClockSkew tolerates a server clock slightly behind Telegram's.
	webLoginClockSkew = time.Minute
	// maxWebLoginLen caps the raw tgAuthResult before any decoding or hashing.
	maxWebLoginLen = 2048
)

// ErrWebLoginReplayed means this signed Telegram Login result was already used.
var ErrWebLoginReplayed = errors.New("telegram login result already used")

// ErrWebLoginDisabled means Telegram Login on the website is off: no bot token or no HTTPS public origin.
var ErrWebLoginDisabled = errors.New("telegram login on the website is not available")

// webLoginFields are the fields Telegram signs; anything else is refused rather than silently signed over.
var webLoginFields = map[string]bool{
	"id": true, "first_name": true, "last_name": true, "username": true, "photo_url": true, "auth_date": true, "hash": true,
}

// WebLogin is a validated Telegram Login result.
type WebLogin struct {
	User     TelegramUser
	AuthDate time.Time
	// Digest identifies the signed payload for single use (SHA-256 of its signature).
	Digest []byte
}

// ExpiresAt is when the result stops being accepted, so its single-use mark may be dropped afterwards.
func (l WebLogin) ExpiresAt() time.Time { return l.AuthDate.Add(WebLoginMaxAge) }

// ValidateWebLogin checks a raw tgAuthResult (base64 of a flat JSON object) against the bot token: allowed fields
// only, no duplicates, constant-time HMAC-SHA256 over the sorted data-check-string with SHA-256(token) as key, and
// auth_date within WebLoginMaxAge of now. Structural problems and a wrong signature are ErrInitDataInvalid, a bad
// auth_date ErrInitDataExpired.
func ValidateWebLogin(raw, botToken string, now time.Time) (WebLogin, error) {
	if raw == "" || len(raw) > maxWebLoginLen || botToken == "" {
		return WebLogin{}, ErrInitDataInvalid
	}
	js, err := decodeAuthResult(raw)
	if err != nil {
		return WebLogin{}, ErrInitDataInvalid
	}
	fields, err := flatFields(js)
	if err != nil {
		return WebLogin{}, ErrInitDataInvalid
	}
	got, err := hex.DecodeString(fields["hash"])
	if err != nil || len(got) != sha256.Size {
		return WebLogin{}, ErrInitDataInvalid
	}
	lines := make([]string, 0, len(fields))
	for k, v := range fields {
		if k != "hash" {
			lines = append(lines, k+"="+v)
		}
	}
	sort.Strings(lines)
	key := sha256.Sum256([]byte(botToken))
	mac := hmac.New(sha256.New, key[:])
	mac.Write([]byte(strings.Join(lines, "\n")))
	if !hmac.Equal(mac.Sum(nil), got) {
		return WebLogin{}, ErrInitDataInvalid
	}
	// Only signed data is interpreted below.
	id, err := strconv.ParseInt(fields["id"], 10, 64)
	if err != nil || id <= 0 {
		return WebLogin{}, ErrInitDataInvalid
	}
	sec, err := strconv.ParseInt(fields["auth_date"], 10, 64)
	if err != nil || sec <= 0 {
		return WebLogin{}, ErrInitDataInvalid
	}
	auth := time.Unix(sec, 0)
	if now.Sub(auth) > WebLoginMaxAge || auth.Sub(now) > webLoginClockSkew {
		return WebLogin{}, ErrInitDataExpired
	}
	digest := sha256.Sum256(got)
	return WebLogin{
		User:     TelegramUser{ID: id, FirstName: fields["first_name"], LastName: fields["last_name"], Username: fields["username"]},
		AuthDate: auth, Digest: digest[:],
	}, nil
}

// decodeAuthResult accepts the standard and URL-safe base64 alphabets, padded or not (Telegram's own widget
// script maps -_ to +/ before decoding).
func decodeAuthResult(raw string) ([]byte, error) {
	s := strings.TrimRight(strings.NewReplacer("-", "+", "_", "/").Replace(raw), "=")
	return base64.RawStdEncoding.DecodeString(s)
}

// flatFields reads a JSON object of strings and integers into data-check-string values, refusing unknown or
// duplicate keys, nested values and trailing data. The required fields id, auth_date and hash must be present.
func flatFields(js []byte) (map[string]string, error) {
	bad := errors.New("malformed Telegram login result")
	dec := json.NewDecoder(bytes.NewReader(js))
	dec.UseNumber()
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, bad
	}
	out := map[string]string{}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, bad
		}
		k, ok := tok.(string)
		if !ok || !webLoginFields[k] {
			return nil, bad
		}
		if _, dup := out[k]; dup {
			return nil, bad
		}
		tok, err = dec.Token()
		if err != nil {
			return nil, bad
		}
		switch v := tok.(type) {
		case string:
			out[k] = v
		case json.Number:
			if _, err := strconv.ParseInt(string(v), 10, 64); err != nil {
				return nil, bad
			}
			out[k] = string(v)
		default:
			return nil, bad
		}
	}
	if tok, err := dec.Token(); err != nil || tok != json.Delim('}') {
		return nil, bad
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, bad
	}
	for _, k := range []string{"id", "auth_date", "hash"} {
		if out[k] == "" {
			return nil, bad
		}
	}
	return out, nil
}

// BotIDFromToken is the numeric bot id that prefixes a BotFather token ("<bot id>:<secret>").
func BotIDFromToken(token string) (string, bool) {
	id, _, ok := strings.Cut(token, ":")
	if !ok || id == "" {
		return "", false
	}
	if _, err := strconv.ParseUint(id, 10, 64); err != nil {
		return "", false
	}
	return id, true
}

// WebLoginCallbackPath is where oauth.telegram.org returns the browser with #tgAuthResult.
const WebLoginCallbackPath = "/login/telegram"

// WebLoginURL is the oauth.telegram.org address the sign-in button opens for bot botID; origin must be the HTTPS
// public origin set as the bot's domain in BotFather (/setdomain).
func WebLoginURL(botID, origin string) string {
	q := url.Values{}
	q.Set("bot_id", botID)
	q.Set("origin", origin)
	q.Set("request_access", "write")
	q.Set("return_to", origin+WebLoginCallbackPath)
	return "https://oauth.telegram.org/auth?" + q.Encode()
}

// ErrConfirmPasswordWrong means the password given to confirm a sensitive change is not the account's.
var ErrConfirmPasswordWrong = errors.New("password is wrong")

// ErrConfirmPasswordUnavailable means the account has no password to confirm a sensitive change with (a
// passwordless account confirms with step-up instead).
var ErrConfirmPasswordUnavailable = errors.New("account has no password to confirm with")
