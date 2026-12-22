package domain

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
)

// Telegram delivery of returned files (KIN-134, KB KIN-A-29 §1): after a task's grouped "artifact returned" message
// the bot sends the files themselves as documents; a file above the Bot API upload limit gets a message with a
// button into the Mini App instead (never a public share link).

// Bot API limits of a document upload.
const (
	MaxDocumentBytes int64 = 50 << 20 // a file sent with sendDocument (and the files of one request together)
	MaxMediaGroup          = 10       // documents in one sendMediaGroup album
	MaxCaptionUnits        = 1024     // caption length, in UTF-16 code units
	// MaxDocumentsPerMessage bounds the files sent after one grouped task message (an attempt returns ≤ 20).
	MaxDocumentsPerMessage = 20
)

// DocumentFile is a stored artifact as the bot sends it.
type DocumentFile struct {
	ID   string
	Name string
	Size int64
}

// PlanDocuments splits files, in their order, into upload requests of at most MaxMediaGroup files and
// MaxDocumentBytes together; files above MaxDocumentBytes are returned as oversize (sent as a link instead).
func PlanDocuments(files []DocumentFile) (batches [][]DocumentFile, oversize []DocumentFile) {
	var cur []DocumentFile
	var size int64
	for _, f := range files {
		if f.Size > MaxDocumentBytes {
			oversize = append(oversize, f)
			continue
		}
		if len(cur) == MaxMediaGroup || (len(cur) > 0 && size+f.Size > MaxDocumentBytes) {
			batches = append(batches, cur)
			cur, size = nil, 0
		}
		cur = append(cur, f)
		size += f.Size
	}
	if len(cur) > 0 {
		batches = append(batches, cur)
	}
	return batches, oversize
}

// plain removes control characters (a caption is sent without a parse mode: nothing else needs escaping).
func plain(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(s, ""))
}

// clipUnits keeps at most n UTF-16 code units of s, ending in "…" when cut.
func clipUnits(s string, n int) string {
	if len(utf16.Encode([]rune(s))) <= n {
		return s
	}
	used := 1 // the ellipsis
	var b strings.Builder
	for _, r := range s {
		u := utf16.RuneLen(r)
		if used+u > n {
			break
		}
		used += u
		b.WriteRune(r)
	}
	return b.String() + "…"
}

// DocumentCaption is a sent file's caption: its name and the task's title, in the recipient's language.
func DocumentCaption(l Language, name, title string) string {
	label := "Task: "
	if lang(l) == LangRU {
		label = "Задача: "
	}
	name = clipUnits(plain(name), 300)
	return clipUnits(name+"\n"+label+plain(title), MaxCaptionUnits)
}

// FormatSize is a byte count for people: B, KiB, MiB or GiB with at most one decimal.
func FormatSize(n int64) string {
	units := []string{"B", "KiB", "MiB", "GiB"}
	v, i := float64(n), 0
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	s := strconv.FormatFloat(v, 'f', 1, 64)
	s = strings.TrimSuffix(s, ".0")
	return s + " " + units[i]
}

// RenderArtifactLink is the message offering a file in the Mini App: tooLarge for a file above the Bot API limit,
// otherwise Telegram refused the upload.
func RenderArtifactLink(l Language, name string, size int64, title string, tooLarge bool) string {
	name, title, sz := clip(name), clip(title), FormatSize(size)
	if lang(l) == LangRU {
		why := "Не удалось отправить файл в Telegram"
		if tooLarge {
			why = "Файл слишком большой для Telegram"
		}
		return fmt.Sprintf("%s: %s (%s).\nЗадача: %s\nСкачайте его в приложении.", why, name, sz, title)
	}
	why := "Could not send the file to Telegram"
	if tooLarge {
		why = "The file is too large for Telegram"
	}
	return fmt.Sprintf("%s: %s (%s).\nTask: %s\nDownload it in the app.", why, name, sz, title)
}

// DownloadButtonLabel is the label of the button opening a file in the Mini App.
func DownloadButtonLabel(l Language) string {
	if lang(l) == LangRU {
		return "Скачать в приложении"
	}
	return "Download in the app"
}

var startIDPattern = regexp.MustCompile(`^[A-Za-z0-9-]+$`)

// ArtifactStartParam is the Mini App start parameter opening a file of a task (artifact_<task>_<artifact>), or the
// task page's (work_<task>) when the ids do not fit Telegram's 64 characters of [A-Za-z0-9_-].
func ArtifactStartParam(taskID, artifactID string) string {
	p := "artifact_" + taskID + "_" + artifactID
	if len(p) > 64 || !startIDPattern.MatchString(taskID) || !startIDPattern.MatchString(artifactID) {
		return "work_" + taskID
	}
	return p
}
