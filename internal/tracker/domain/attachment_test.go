package domain

import (
	"errors"
	"testing"
	"time"
)

func TestCheckCardLimits(t *testing.T) {
	t.Parallel()
	l := AttachmentLimits{MaxFileBytes: 10, MaxCardBytes: 20, MaxCardFiles: 2}
	one := []Attachment{{Size: 8}}
	purged := Attachment{Size: 10, PurgedAt: time.Now()}
	for name, c := range map[string]struct {
		live []Attachment
		size int64
		code string
	}{
		"fits":                {one, 10, ""},
		"too many files":      {[]Attachment{{Size: 1}, {Size: 1}}, 1, AttachmentTooManyFiles},
		"card too large":      {one, 13, AttachmentCardTooLarge},
		"purged do not count": {[]Attachment{purged, purged, {Size: 1}}, 10, ""},
	} {
		err := l.CheckCard(c.live, c.size)
		var ae *AttachmentError
		got := ""
		if errors.As(err, &ae) {
			got = ae.Code
		}
		if got != c.code {
			t.Errorf("%s: %v, want %q", name, err, c.code)
		}
	}
}

// AC (KIN-250): card files follow the plan chat's retention — the card's task COMPLETED/CANCELLED for the terminal
// grace or FAILED for the failed grace; a card in a done column without a running task for the terminal grace; an
// active task keeps them.
func TestCardPurgeCutoff(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	l := AttachmentLimits{TerminalGrace: time.Hour, FailedGrace: 7 * 24 * time.Hour}
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	for name, c := range map[string]struct {
		r      CardRetention
		reason PurgeReason
	}{
		"open card, no task":            {CardRetention{}, ""},
		"active task":                   {CardRetention{TaskState: "RUNNING", TaskUpdatedAt: ago(48 * time.Hour), Done: true, DoneSince: ago(48 * time.Hour)}, ""},
		"completed within grace":        {CardRetention{TaskState: "COMPLETED", TaskUpdatedAt: ago(30 * time.Minute)}, ""},
		"completed past grace":          {CardRetention{TaskState: "COMPLETED", TaskUpdatedAt: ago(2 * time.Hour)}, PurgeTaskFinished},
		"cancelled past grace":          {CardRetention{TaskState: "CANCELLED", TaskUpdatedAt: ago(2 * time.Hour)}, PurgeTaskFinished},
		"failed within failed grace":    {CardRetention{TaskState: "FAILED", TaskUpdatedAt: ago(48 * time.Hour)}, ""},
		"failed past failed grace":      {CardRetention{TaskState: "FAILED", TaskUpdatedAt: ago(8 * 24 * time.Hour)}, PurgeTaskFinished},
		"failed, then done past grace":  {CardRetention{TaskState: "FAILED", TaskUpdatedAt: ago(3 * time.Hour), Done: true, DoneSince: ago(2 * time.Hour)}, PurgeCardDone},
		"done without task, in grace":   {CardRetention{Done: true, DoneSince: ago(10 * time.Minute)}, ""},
		"done without task, past grace": {CardRetention{Done: true, DoneSince: ago(61 * time.Minute)}, PurgeCardDone},
	} {
		cutoff, reason, ok := l.PurgeCutoff(c.r, now)
		if reason != c.reason || ok != (c.reason != "") {
			t.Errorf("%s: %q %v, want %q", name, reason, ok, c.reason)
		}
		if ok && !cutoff.Equal(ago(map[PurgeReason]time.Duration{PurgeCardDone: time.Hour, PurgeTaskFinished: time.Hour}[reason])) &&
			!cutoff.Equal(ago(l.FailedGrace)) {
			t.Errorf("%s: cutoff %v", name, cutoff)
		}
	}
}
