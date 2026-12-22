package domain

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// KIN-572: free text (titles, the agent's summary, the runner's reason) lands only in Params.Untrusted, bounded and
// without control characters; the code is one of the closed set.
func TestNoticeKeepsFreeTextUntrustedAndBounded(t *testing.T) {
	t.Parallel()
	long := "a\x1b[31m\n" + strings.Repeat("ж", 5000)
	n := TaskNotice(NoticeTaskMerged, "t1", 7, long, long)
	if n.Code != NoticeTaskMerged || n.Params.TaskID != "t1" || n.Params.PullRequest != 7 || n.Params.Untrusted == nil {
		t.Fatalf("notice %+v", n)
	}
	f := RunFailedNotice(FailAgent, long, true)
	if f.Code != NoticeRunFailed || f.Params.Reason != FailAgent || f.Params.Retrying == nil || !*f.Params.Retrying {
		t.Fatalf("notice %+v", f)
	}
	for name, c := range map[string]struct {
		got string
		max int
	}{"title": {n.Params.Untrusted.Title, MaxNoticeTitle}, "summary": {n.Params.Untrusted.Summary, MaxNoticeSummary},
		"detail": {f.Params.Untrusted.Detail, MaxNoticeDetail}} {
		if l := utf8.RuneCountInString(c.got); l == 0 || l > c.max || strings.ContainsRune(c.got, 0x1b) || !utf8.ValidString(c.got) {
			t.Errorf("%s: %d runes %q", name, l, c.got[:20])
		}
	}
	if strings.Contains(n.Params.Untrusted.Title, "\n") || !strings.Contains(n.Params.Untrusted.Summary, "\n") {
		t.Error("a title is one line, a summary keeps its lines")
	}
	hidden := "ab\u202e\u2066\u200bc\u200e\ufeff\u2060\u061c d\u200c\u200de"
	h, hd := TaskNotice(NoticeTaskFailed, "t1", 0, hidden, hidden).Params.Untrusted, RunFailedNotice(FailAgent, hidden, false).Params.Untrusted
	for _, got := range []string{h.Title, h.Summary, hd.Detail} { // bidi and zero-width go, the joiners scripts need stay
		if got != "abc d\u200c\u200de" {
			t.Errorf("hidden characters: %+q", got)
		}
	}
	if g := RunFailedNotice(FailTimeout, "", false); g.Params.Untrusted != nil || g.Params.Retrying == nil || *g.Params.Retrying {
		t.Errorf("no free text: %+v", g.Params)
	}
}

func TestNoticeRoundTripAndUnknownCode(t *testing.T) {
	t.Parallel()
	n := RunFailedNotice(FailNoRunner, "", false)
	code, params, err := n.Encode()
	if err != nil || code != "run_failed" || params != `{"reason":"no_runner","retrying":false}` {
		t.Fatalf("%s %s %v", code, params, err)
	}
	if got := DecodeNotice(code, params); got.Code != n.Code || got.Params.Reason != FailNoRunner || got.Params.Retrying == nil {
		t.Fatalf("decoded %+v", got)
	}
	if code, params, err := (Notice{}).Encode(); code != "" || params != "" || err != nil {
		t.Fatalf("empty %q %q %v", code, params, err)
	}
	for _, c := range [][2]string{{"", ""}, {"drop_database", "{}"}, {"run_failed", "not json"}} {
		if got := DecodeNotice(c[0], c[1]); got.Code != "" {
			t.Errorf("%v must read as plain text: %+v", c, got)
		}
	}
	if _, _, err := (Notice{Code: "the runner says hi"}).Encode(); err == nil {
		t.Error("a code outside the set must not be stored")
	}
}

func TestActionRecordTaskIDs(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		rec  ActionRecord
		want string
	}{
		"created":   {ActionRecord{TaskID: "new", Payload: `{"type":"create_task","title":"t1"}`}, "new"},
		"named":     {ActionRecord{Payload: `{"type":"pause_task","taskId":"a"}`}, "a"},
		"reorder":   {ActionRecord{Payload: `{"type":"reorder","taskIds":["b","a"]}`}, "b,a"},
		"once":      {ActionRecord{TaskID: "a", Payload: `{"type":"pause_task","taskId":"a"}`}, "a"},
		"malformed": {ActionRecord{Payload: `{"type":"pause_task","taskId":"a"`}, ""},
	} {
		if got := strings.Join(c.rec.TaskIDs(), ","); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}
