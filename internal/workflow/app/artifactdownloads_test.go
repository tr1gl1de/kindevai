package app

import (
	"fmt"
	"testing"
	"time"
)

// KIN-198 review: the download memory stays bounded even when every entry is inside the resume window; the oldest
// entries go first, so a fresh download is still remembered.
func TestArtifactDownloadsStayBounded(t *testing.T) {
	t.Parallel()
	d := NewArtifactDownloads()
	d.max = 4
	now := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	for i := range 10 {
		d.audited(fmt.Sprint("k", i), now.Add(time.Duration(i)*time.Second))
	}
	if n := len(d.last); n > 4 {
		t.Fatalf("holds %d entries, want at most 4", n)
	}
	at := now.Add(10 * time.Second)
	if !d.recent("k9", at) || d.recent("k0", at) {
		t.Fatalf("kept %v, want the newest entries", d.last)
	}
	if d.recent("k9", at.Add(ArtifactResumeWindow)) {
		t.Fatal("an entry past the resume window still counts")
	}
}
