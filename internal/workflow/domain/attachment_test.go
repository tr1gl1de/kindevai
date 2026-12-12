package domain

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func head(prefix string, n int) []byte {
	b := make([]byte, n)
	copy(b, prefix)
	return b
}

func tarHead() []byte {
	b := make([]byte, 1024)
	copy(b, "file.txt")
	copy(b[257:], "ustar\x0000")
	return b
}

// AC (KIN-123): the type is decided from the content (magic bytes) and the name only refines containers; the
// client's MIME is never consulted; anything not on the allowlist is refused with unsupported_type.
func TestSniffAttachment(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, file string
		data       []byte
		ct         string
		kind       AttachmentKind
	}{
		{"png", "shot.png", head("\x89PNG\r\n\x1a\n", 64), "image/png", AttachmentImage},
		{"png named txt", "shot.txt", head("\x89PNG\r\n\x1a\n", 64), "image/png", AttachmentImage},
		{"jpeg", "a.jpg", head("\xff\xd8\xff\xe0", 64), "image/jpeg", AttachmentImage},
		{"gif", "a.gif", head("GIF89a", 64), "image/gif", AttachmentImage},
		{"webp", "a.webp", head("RIFF\x00\x00\x00\x00WEBPVP8 ", 64), "image/webp", AttachmentImage},
		{"mp4", "a.mp4", head("\x00\x00\x00\x18ftypmp42", 64), "video/mp4", AttachmentVideo},
		{"mov", "a.mov", head("\x00\x00\x00\x14ftypqt  ", 64), "video/quicktime", AttachmentVideo},
		{"webm", "a.webm", head("\x1a\x45\xdf\xa3", 64), "video/webm", AttachmentVideo},
		{"pdf", "a.pdf", head("%PDF-1.7", 64), "application/pdf", AttachmentDocument},
		{"docx", "Spec.DOCX", head("PK\x03\x04", 64), "application/vnd.openxmlformats-officedocument.wordprocessingml.document", AttachmentDocument},
		{"zip", "src.zip", head("PK\x03\x04", 64), "application/zip", AttachmentArchive},
		{"zip unknown ext", "data.bin", head("PK\x03\x04", 64), "application/zip", AttachmentArchive},
		{"tar.gz", "src.tar.gz", head("\x1f\x8b\x08", 64), "application/gzip", AttachmentArchive},
		{"tgz", "src.tgz", head("\x1f\x8b\x08", 64), "application/gzip", AttachmentArchive},
		{"tar", "src.tar", tarHead(), "application/x-tar", AttachmentArchive},
		{"go code", "main.go", []byte("package main\n\nfunc main() {}\n"), "text/plain; charset=utf-8", AttachmentText},
		{"russian text", "заметки.md", []byte("# Заметки\nтекст"), "text/plain; charset=utf-8", AttachmentText},
		{"svg is text", "x.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`), "text/plain; charset=utf-8", AttachmentText},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			ct, kind, err := SniffAttachment(c.file, c.data, true)
			if err != nil || ct != c.ct || kind != c.kind {
				t.Fatalf("got %q %q %v", ct, kind, err)
			}
		})
	}
	refused := []struct {
		name, file string
		data       []byte
	}{
		{"elf", "tool", head("\x7fELF\x02\x01", 64)},
		{"plain gzip", "log.gz", head("\x1f\x8b\x08", 64)},
		{"heic", "photo.heic", head("\x00\x00\x00\x18ftypheic", 64)},
		{"nul byte", "a.txt", []byte("ab\x00cd")},
		{"invalid utf-8", "a.txt", []byte("ab\xff\xfecd")},
		{"empty", "a.txt", nil},
	}
	for _, c := range refused {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			_, _, err := SniffAttachment(c.file, c.data, true)
			var ae *AttachmentError
			if !errors.As(err, &ae) || ae.Code != AttachmentUnsupported && ae.Code != AttachmentEmpty {
				t.Fatalf("accepted: %v", err)
			}
		})
	}
	// A rune cut by the sniff window is not invalid text (more of the file follows).
	if _, kind, err := SniffAttachment("a.txt", []byte("abc\xd0"), false); err != nil || kind != AttachmentText {
		t.Fatalf("cut rune: %q %v", kind, err)
	}
	if _, _, err := SniffAttachment("a.txt", []byte("abc\xd0"), true); err == nil {
		t.Fatal("a cut rune at the end of the whole file is invalid")
	}
}

func TestAttachmentName(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"report.pdf":                     "report.pdf",
		`C:\Users\me\shot.png`:           "shot.png",
		"../../etc/passwd":               "passwd",
		"a\x00b\nc\u202e.txt":            "abc.txt",
		"   ":                            "file",
		"..":                             "file",
		".":                              "file",
		"":                               "file",
		strings.Repeat("я", 200) + ".md": strings.Repeat("я", 126) + ".md",
	} {
		if got := AttachmentName(in); got != want {
			t.Errorf("AttachmentName(%q) = %q, want %q", in, got, want)
		}
		if got := AttachmentName(in); len(got) > MaxAttachmentName {
			t.Errorf("AttachmentName(%q) is %d bytes", in, len(got))
		}
	}
}

// AC: per-file, per-message size and count limits.
func TestAttachmentLimits(t *testing.T) {
	t.Parallel()
	l := DefaultAttachmentLimits()
	if l.MaxFileBytes != 20<<20 || l.MaxMessageBytes != 50<<20 || l.MaxFiles != 10 || l.Quota != 2<<30 {
		t.Fatalf("defaults %+v", l)
	}
	// KIN-229: files go an hour after their task finished, or after 30 days while it goes on.
	if l.TerminalGrace != time.Hour || l.MaxAge != 30*24*time.Hour {
		t.Fatalf("retention defaults %+v", l)
	}
	// KIN-256: a FAILED task may be retried, so its files stay 7 days; a failed grace of 0 means the terminal grace.
	if l.FailedGrace != 7*24*time.Hour || l.FailedTaskGrace() != 7*24*time.Hour {
		t.Fatalf("failed grace default %+v", l)
	}
	if z := (AttachmentLimits{TerminalGrace: 2 * time.Hour}); z.FailedTaskGrace() != 2*time.Hour {
		t.Fatalf("failed grace 0 gives %v", z.FailedTaskGrace())
	}
	code := func(err error) string {
		var ae *AttachmentError
		if errors.As(err, &ae) {
			return ae.Code
		}
		if err != nil {
			return err.Error()
		}
		return ""
	}
	files := func(n int, size int64) []Attachment {
		out := make([]Attachment, n)
		for i := range out {
			out[i].Size = size
		}
		return out
	}
	if c := code(l.CheckFile(l.MaxFileBytes)); c != "" {
		t.Fatalf("max file %s", c)
	}
	if c := code(l.CheckFile(l.MaxFileBytes + 1)); c != AttachmentFileTooLarge {
		t.Fatalf("file over %s", c)
	}
	if c := code(l.CheckFile(0)); c != AttachmentEmpty {
		t.Fatalf("empty %s", c)
	}
	if c := code(l.CheckMessage(files(10, 5<<20))); c != "" {
		t.Fatalf("10 × 5 MiB %s", c)
	}
	if c := code(l.CheckMessage(files(11, 1))); c != AttachmentTooManyFiles {
		t.Fatalf("11 files %s", c)
	}
	if c := code(l.CheckMessage(files(3, 17<<20))); c != AttachmentMessageTooLarge {
		t.Fatalf("51 MiB %s", c)
	}
	// Uploading a further draft: room for one more file within the count and the message size.
	if c := code(l.CheckDraft(files(10, 1), 1)); c != AttachmentTooManyFiles {
		t.Fatalf("11th draft %s", c)
	}
	if c := code(l.CheckDraft(files(2, 20<<20), 10<<20+1)); c != AttachmentMessageTooLarge {
		t.Fatalf("draft over the message size %s", c)
	}
	if c := code(l.CheckDraft(files(2, 20<<20), 10<<20)); c != "" {
		t.Fatalf("draft at the message size %s", c)
	}
	for _, bad := range []AttachmentLimits{{}, {MaxFileBytes: 2, MaxMessageBytes: 1, MaxFiles: 1}, {MaxFileBytes: 1, MaxMessageBytes: 1, MaxFiles: 0},
		{MaxFileBytes: 1, MaxMessageBytes: 1, MaxFiles: 1, TerminalGrace: -1}, {MaxFileBytes: 1, MaxMessageBytes: 1, MaxFiles: 1, MaxAge: -1},
		{MaxFileBytes: 1, MaxMessageBytes: 1, MaxFiles: 1, FailedGrace: -1}} {
		if bad.Validate() == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
}

// AC: a message may carry attachments without text; without attachments the text stays required.
func TestUserMessageWithAttachmentsOnly(t *testing.T) {
	t.Parallel()
	now := time.Now()
	if _, err := NewUserMessageWithAttachments("m", "t", "u", 1, "  ", 1, DefaultDiscussionLimits(), now); err != nil {
		t.Fatalf("attachments only: %v", err)
	}
	if _, err := NewUserMessageWithAttachments("m", "t", "u", 1, "  ", 0, DefaultDiscussionLimits(), now); err == nil {
		t.Fatal("empty message accepted")
	}
}
