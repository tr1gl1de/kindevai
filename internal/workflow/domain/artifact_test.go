package domain

import (
	"errors"
	"strings"
	"testing"
)

// AC (KIN-131): an artifact's kind is sniffed from its bytes only (the attachment sniffer; the name refines text and
// containers); anything else is stored as binary (download only).
func TestSniffArtifact(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, file string
		data       []byte
		kind       ArtifactKind
		ct         string
	}{
		{"png", "chart.png", head("\x89PNG\r\n\x1a\n", 64), ArtifactImage, "image/png"},
		{"png named md", "chart.md", head("\x89PNG\r\n\x1a\n", 64), ArtifactImage, "image/png"},
		{"jpeg", "a.jpg", head("\xff\xd8\xff\xe0", 64), ArtifactImage, "image/jpeg"},
		{"gif", "a.gif", head("GIF89a", 64), ArtifactImage, "image/gif"},
		{"webp", "a.webp", head("RIFF\x00\x00\x00\x00WEBPVP8 ", 64), ArtifactImage, "image/webp"},
		{"pdf", "report.pdf", head("%PDF-1.7", 64), ArtifactPDF, "application/pdf"},
		{"docx", "report.docx", head("PK\x03\x04", 64), ArtifactOffice, "application/vnd.openxmlformats-officedocument.wordprocessingml.document"},
		{"zip", "research.zip", head("PK\x03\x04", 64), ArtifactArchive, "application/zip"},
		{"tar.gz", "out.tar.gz", head("\x1f\x8b\x08", 64), ArtifactArchive, "application/gzip"},
		{"tar", "out.tar", tarHead(), ArtifactArchive, "application/x-tar"},
		{"markdown", "report.md", []byte("# Report\n\nтекст"), ArtifactMarkdown, "text/markdown; charset=utf-8"},
		{"markdown long ext", "notes.MARKDOWN", []byte("# x"), ArtifactMarkdown, "text/markdown; charset=utf-8"},
		{"csv", "data.csv", []byte("a,b\n1,2\n"), ArtifactCSV, "text/csv; charset=utf-8"},
		{"json", "data.json", []byte(`{"a": 1}`), ArtifactJSON, "application/json"},
		{"text", "notes.txt", []byte("hello"), ArtifactText, "text/plain; charset=utf-8"},
		{"html is text", "page.html", []byte("<script>alert(1)</script>"), ArtifactText, "text/plain; charset=utf-8"},
		{"svg is text", "x.svg", []byte(`<svg><script>alert(1)</script></svg>`), ArtifactText, "text/plain; charset=utf-8"},
		{"mp4 is binary", "a.mp4", head("\x00\x00\x00\x18ftypmp42", 64), ArtifactBinary, "application/octet-stream"},
		{"gzip without tar name", "a.gz", head("\x1f\x8b\x08", 64), ArtifactBinary, "application/octet-stream"},
		{"elf is binary", "tool", head("\x7fELF\x02\x01\x01\x00", 64), ArtifactBinary, "application/octet-stream"},
		{"exe named pdf", "x.pdf", head("MZ\x90\x00\x00", 64), ArtifactBinary, "application/octet-stream"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			ct, kind, err := SniffArtifact(c.file, c.data, true)
			if err != nil || kind != c.kind || ct != c.ct {
				t.Fatalf("got %q %q %v, want %q %q", ct, kind, err, c.ct, c.kind)
			}
		})
	}
	if _, _, err := SniffArtifact("a.txt", nil, true); !artifactCode(err, ArtifactEmpty) {
		t.Fatalf("empty: %v", err)
	}
}

func artifactCode(err error, code string) bool {
	var ae *ArtifactError
	return errors.As(err, &ae) && ae.Code == code
}

func TestArtifactInline(t *testing.T) {
	t.Parallel()
	for k, want := range map[ArtifactKind]bool{ArtifactImage: true, ArtifactPDF: true, ArtifactText: true,
		ArtifactMarkdown: true, ArtifactCSV: true, ArtifactJSON: true, ArtifactOffice: false, ArtifactArchive: false,
		ArtifactBinary: false} {
		if got := k.Inline(); got != want {
			t.Errorf("%s.Inline() = %v", k, got)
		}
	}
}

// AC: ≤ 20 files and ≤ 50 MiB per attempt, ≤ 50 MiB per file, 2 GiB quota by default.
func TestArtifactLimits(t *testing.T) {
	t.Parallel()
	l := DefaultArtifactLimits()
	if l.MaxFiles != 20 || l.MaxAttemptBytes != 50<<20 || l.MaxFileBytes != 50<<20 || l.Quota != 2<<30 {
		t.Fatalf("defaults: %+v", l)
	}
	if err := l.Validate(); err != nil {
		t.Fatal(err)
	}
	if err := (ArtifactLimits{MaxFileBytes: 10, MaxAttemptBytes: 5, MaxFiles: 1}).Validate(); err == nil {
		t.Fatal("attempt below file accepted")
	}
	if err := (ArtifactLimits{MaxFileBytes: 10, MaxAttemptBytes: 10, MaxFiles: 1, Quota: -1}).Validate(); err == nil {
		t.Fatal("negative quota accepted")
	}
	stored := make([]Artifact, 19)
	for i := range stored {
		stored[i].Size = 1 << 20
	}
	if err := l.CheckAttempt(stored, 1<<20); err != nil {
		t.Fatalf("20th file: %v", err)
	}
	if err := l.CheckAttempt(append(stored, Artifact{Size: 1}), 1); !artifactCode(err, ArtifactTooManyFiles) {
		t.Fatalf("21st file: %v", err)
	}
	if err := l.CheckAttempt(stored, l.MaxFileBytes+1); !artifactCode(err, ArtifactFileTooLarge) {
		t.Fatalf("big file: %v", err)
	}
	if err := l.CheckAttempt(stored, 32<<20); !artifactCode(err, ArtifactAttemptTooLarge) {
		t.Fatalf("attempt over 50 MiB: %v", err)
	}
	if err := l.CheckAttempt(nil, 0); !artifactCode(err, ArtifactEmpty) {
		t.Fatalf("empty: %v", err)
	}
}

// AC: the name is a base name without control characters, ≤ 255 bytes, de-duplicated per attempt.
func TestUniqueArtifactName(t *testing.T) {
	t.Parallel()
	taken := map[string]bool{}
	for _, c := range []struct{ raw, want string }{
		{"../../etc/report.md", "report.md"},
		{"report.md", "report (2).md"},
		{"report.md", "report (3).md"},
		{"bad\x00\nname\u202e.txt", "badname.txt"},
		{"", "file"},
		{"README", "README"},
		{"README", "README (2)"},
		{"archive.tar.gz", "archive.tar.gz"},
		{"archive.tar.gz", "archive (2).tar.gz"},
	} {
		got := UniqueArtifactName(c.raw, taken)
		if got != c.want {
			t.Errorf("UniqueArtifactName(%q) = %q, want %q", c.raw, got, c.want)
		}
		taken[got] = true
	}
	long := strings.Repeat("я", 300) + ".md"
	taken = map[string]bool{AttachmentName(long): true}
	if got := UniqueArtifactName(long, taken); len(got) > MaxAttachmentName || !strings.HasSuffix(got, " (2).md") {
		t.Fatalf("long duplicate: %d %q", len(got), got[len(got)-10:])
	}
}

func TestValidArtifactManifest(t *testing.T) {
	t.Parallel()
	sum := strings.Repeat("a", 64)
	if err := ValidArtifactManifest(10, sum); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		size int64
		sum  string
	}{{0, sum}, {-1, sum}, {10, "xyz"}, {10, strings.Repeat("A", 64)}, {10, ""}} {
		if err := ValidArtifactManifest(c.size, c.sum); err == nil {
			t.Errorf("accepted %d %q", c.size, c.sum)
		}
	}
}
