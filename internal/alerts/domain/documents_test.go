package domain

import (
	"strings"
	"testing"
	"unicode/utf16"
)

func file(id string, size int64) DocumentFile {
	return DocumentFile{ID: id, Name: id + ".md", Size: size}
}

func ids(fs []DocumentFile) string {
	var b []string
	for _, f := range fs {
		b = append(b, f.ID)
	}
	return strings.Join(b, ",")
}

// KIN-134 AC: files above the Bot API upload limit are never uploaded (they get a link message instead); the rest
// go in requests of at most MaxMediaGroup files and MaxDocumentBytes together, in their order.
func TestPlanDocuments(t *testing.T) {
	t.Parallel()
	var many []DocumentFile
	for i := range 12 {
		many = append(many, file(string(rune('a'+i)), 10))
	}
	for name, tc := range map[string]struct {
		in             []DocumentFile
		batches, large []string
	}{
		"one":       {in: []DocumentFile{file("a", 1)}, batches: []string{"a"}},
		"oversize":  {in: []DocumentFile{file("a", MaxDocumentBytes+1), file("b", MaxDocumentBytes)}, batches: []string{"b"}, large: []string{"a"}},
		"by count":  {in: many, batches: []string{"a,b,c,d,e,f,g,h,i,j", "k,l"}},
		"by size":   {in: []DocumentFile{file("a", 30<<20), file("b", 30<<20), file("c", 10<<20)}, batches: []string{"a", "b,c"}},
		"empty":     {},
		"zero size": {in: []DocumentFile{file("a", 0)}, batches: []string{"a"}},
	} {
		batches, large := PlanDocuments(tc.in)
		var got []string
		for _, b := range batches {
			got = append(got, ids(b))
		}
		if strings.Join(got, "|") != strings.Join(tc.batches, "|") || ids(large) != strings.Join(tc.large, ",") {
			t.Errorf("%s: batches %v, oversize %q", name, got, ids(large))
		}
	}
}

// KIN-134 AC: the caption is the file name and the task title in the recipient's language, plain text (no parse
// mode, control characters removed) and within Telegram's 1,024-character caption limit.
func TestDocumentCaption(t *testing.T) {
	t.Parallel()
	if got := DocumentCaption(LangEN, "report.md", "Fix <b>login</b>"); got != "report.md\nTask: Fix <b>login</b>" {
		t.Fatalf("en caption = %q", got)
	}
	if got := DocumentCaption(LangRU, "отчёт.md", "Вход"); got != "отчёт.md\nЗадача: Вход" {
		t.Fatalf("ru caption = %q", got)
	}
	long := DocumentCaption(LangEN, strings.Repeat("𝔸", 255), "a\nb\x00"+strings.Repeat("я", 2000))
	if n := len(utf16.Encode([]rune(long))); n > MaxCaptionUnits {
		t.Fatalf("caption is %d UTF-16 units", n)
	}
	if strings.ContainsRune(long, 0) || strings.Count(long, "\n") != 1 {
		t.Fatalf("control characters kept: %q", long[:40])
	}
}

// KIN-134 AC: a file too large for Telegram (or one Telegram refused) is offered as a link into the Mini App,
// named, with its size, in the recipient's language.
func TestRenderArtifactLink(t *testing.T) {
	t.Parallel()
	en := RenderArtifactLink(LangEN, "dump.zip", 60<<20, "Fix login", true)
	if !strings.Contains(en, "dump.zip") || !strings.Contains(en, "60 MiB") || !strings.Contains(en, "too large") ||
		!strings.Contains(en, "Fix login") {
		t.Fatalf("en = %q", en)
	}
	ru := RenderArtifactLink(LangRU, "dump.zip", 1500, "Вход", false)
	if !strings.Contains(ru, "dump.zip") || !strings.Contains(ru, "Не удалось") || !strings.Contains(ru, "1.5 KiB") {
		t.Fatalf("ru = %q", ru)
	}
	if DownloadButtonLabel(LangRU) != "Скачать в приложении" || DownloadButtonLabel(LangEN) != "Download in the app" {
		t.Fatal("button labels")
	}
}

// KIN-134: the Mini App start parameter of an artifact holds both ids when they fit Telegram's 64 characters of
// [A-Za-z0-9_-]; otherwise the button opens the task.
func TestArtifactStartParam(t *testing.T) {
	t.Parallel()
	task, art := strings.Repeat("T", 26), strings.Repeat("A", 26)
	if p := ArtifactStartParam(task, art); p != "artifact_"+task+"_"+art {
		t.Fatalf("param = %q", p)
	}
	for _, tc := range [][2]string{{"t_1", "a"}, {"t", "a/b"}, {strings.Repeat("T", 40), art}, {"", "a"}} {
		if p := ArtifactStartParam(tc[0], tc[1]); p != "task_"+tc[0] {
			t.Fatalf("%q/%q: param = %q", tc[0], tc[1], p)
		}
	}
}
