package domain_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/identity/domain"
)

// vectorWebLogin was signed with testBotToken by an independent implementation (Python hmac/hashlib, following
// https://core.telegram.org/widgets/login#checking-authorization) and encoded like Telegram's tgAuthResult
// (URL-safe base64 without padding). The Cyrillic first name checks that values are hashed as UTF-8.
const vectorWebLogin = "eyJpZCI6Mjc5MDU4Mzk3LCJmaXJzdF9uYW1lIjoi0JLQu9Cw0LQiLCJsYXN0X25hbWUiOiJLaWJlbmtvIiwidXNlcm5hbWUiOiJ2ZGtmcm9zdCIsInBob3RvX3VybCI6Imh0dHBzOi8vdC5tZS9pL3VzZXJwaWMvMzIwL3guanBnIiwiYXV0aF9kYXRlIjoxNjYyNzcxNjQ4LCJoYXNoIjoiMzljZDhmOGQzYWRlOGJjYTI4ZTZkMjllMDJhOTk2ZTg5YTI5ZGFhNDc2ZDBkMTg5MDg3NjAyMWIxZWM5ZTRkYiJ9"

// signWeb builds a tgAuthResult from raw JSON members (`"k":v` in order), signing their values with token.
func signWeb(t *testing.T, token string, members [][2]string) string {
	t.Helper()
	lines := make([]string, 0, len(members))
	for _, m := range members {
		lines = append(lines, m[0]+"="+strings.Trim(m[1], `"`))
	}
	sort.Strings(lines)
	key := sha256.Sum256([]byte(token))
	mac := hmac.New(sha256.New, key[:])
	mac.Write([]byte(strings.Join(lines, "\n")))
	parts := make([]string, 0, len(members)+1)
	for _, m := range members {
		parts = append(parts, `"`+m[0]+`":`+m[1])
	}
	parts = append(parts, `"hash":"`+hex.EncodeToString(mac.Sum(nil))+`"`)
	return base64.StdEncoding.EncodeToString([]byte("{" + strings.Join(parts, ",") + "}"))
}

func webMembers(authDate time.Time) [][2]string {
	return [][2]string{{"id", "42"}, {"first_name", `"Ann"`}, {"auth_date", strconv.FormatInt(authDate.Unix(), 10)}}
}

func TestValidateWebLoginAcceptsOfficialAlgorithmVector(t *testing.T) {
	t.Parallel()
	l, err := domain.ValidateWebLogin(vectorWebLogin, testBotToken, vectorAuthDate.Add(time.Minute))
	if err != nil {
		t.Fatalf("ValidateWebLogin: %v", err)
	}
	if l.User.ID != 279058397 || l.User.Username != "vdkfrost" || l.User.FirstName != "Влад" || l.User.LastName != "Kibenko" {
		t.Errorf("user = %+v", l.User)
	}
	if !l.AuthDate.Equal(vectorAuthDate) || !l.ExpiresAt().Equal(vectorAuthDate.Add(domain.WebLoginMaxAge)) {
		t.Errorf("auth date %v, expires %v", l.AuthDate, l.ExpiresAt())
	}
	if len(l.Digest) != sha256.Size {
		t.Errorf("digest length %d", len(l.Digest))
	}
	// The same signed payload in another base64 alphabet is the same login (one digest for replay protection).
	std, _ := base64.RawURLEncoding.DecodeString(vectorWebLogin)
	l2, err := domain.ValidateWebLogin(base64.StdEncoding.EncodeToString(std), testBotToken, vectorAuthDate)
	if err != nil || string(l2.Digest) != string(l.Digest) {
		t.Errorf("padded std base64: err %v, same digest %v", err, string(l2.Digest) == string(l.Digest))
	}
}

func TestValidateWebLoginRejects(t *testing.T) {
	t.Parallel()
	now := time.Unix(1_800_000_000, 0)
	ok := signWeb(t, testBotToken, webMembers(now))
	if _, err := domain.ValidateWebLogin(ok, testBotToken, now); err != nil {
		t.Fatalf("baseline: %v", err)
	}
	tamper := func() string {
		js, _ := base64.StdEncoding.DecodeString(ok)
		return base64.StdEncoding.EncodeToString([]byte(strings.Replace(string(js), `"Ann"`, `"Bob"`, 1)))
	}
	cases := []struct {
		name  string
		raw   string
		token string
		now   time.Time
		want  error
	}{
		{"bad hash", tamper(), testBotToken, now, domain.ErrInitDataInvalid},
		{"wrong bot", ok, "987654321:OTHER_token-for-unit-tests_only_00", now, domain.ErrInitDataInvalid},
		{"stale auth_date", ok, testBotToken, now.Add(domain.WebLoginMaxAge + time.Second), domain.ErrInitDataExpired},
		{"future auth_date", ok, testBotToken, now.Add(-time.Minute - time.Second), domain.ErrInitDataExpired},
		{"extra field", signWeb(t, testBotToken, append(webMembers(now), [2]string{"is_admin", `"1"`})), testBotToken, now, domain.ErrInitDataInvalid},
		{"duplicate field", signWeb(t, testBotToken, append(webMembers(now), [2]string{"first_name", `"Eve"`})), testBotToken, now, domain.ErrInitDataInvalid},
		{"nested value", signWeb(t, testBotToken, append(webMembers(now), [2]string{"username", `{"a":1}`})), testBotToken, now, domain.ErrInitDataInvalid},
		{"missing id", signWeb(t, testBotToken, webMembers(now)[1:]), testBotToken, now, domain.ErrInitDataInvalid},
		{"too long", strings.Repeat("A", 2049), testBotToken, now, domain.ErrInitDataInvalid},
		{"not base64", "!!!", testBotToken, now, domain.ErrInitDataInvalid},
		{"not an object", base64.StdEncoding.EncodeToString([]byte(`[1]`)), testBotToken, now, domain.ErrInitDataInvalid},
		{"trailing data", base64.StdEncoding.EncodeToString(append(must(base64.StdEncoding.DecodeString(ok)), []byte(`{}`)...)), testBotToken, now, domain.ErrInitDataInvalid},
		{"no token", ok, "", now, domain.ErrInitDataInvalid},
		{"empty", "", testBotToken, now, domain.ErrInitDataInvalid},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if _, err := domain.ValidateWebLogin(c.raw, c.token, c.now); !errors.Is(err, c.want) {
				t.Errorf("err = %v, want %v", err, c.want)
			}
		})
	}
}

func must(b []byte, err error) []byte {
	if err != nil {
		panic(err)
	}
	return b
}

func TestWebLoginURLAndBotID(t *testing.T) {
	t.Parallel()
	id, ok := domain.BotIDFromToken(testBotToken)
	if !ok || id != "123456789" {
		t.Fatalf("BotIDFromToken = %q, %v", id, ok)
	}
	if _, ok := domain.BotIDFromToken("abc:def"); ok {
		t.Error("non-numeric bot id accepted")
	}
	u, err := url.Parse(domain.WebLoginURL(id, "https://kd.example.com"))
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if u.Scheme != "https" || u.Host != "oauth.telegram.org" || u.Path != "/auth" || q.Get("bot_id") != id ||
		q.Get("origin") != "https://kd.example.com" || q.Get("request_access") != "write" ||
		q.Get("return_to") != "https://kd.example.com/login/telegram" {
		t.Errorf("url = %s", u)
	}
}
