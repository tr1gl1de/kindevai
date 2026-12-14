package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/textproto"
	"strconv"
	"strings"

	"github.com/tr1gl1de/kindevai/internal/alerts/app"
	"github.com/tr1gl1de/kindevai/internal/alerts/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
)

// Returned files (KIN-134): telegram.send_document uploads stored artifacts with sendDocument (one file) or
// sendMediaGroup (an album of documents), as multipart streamed from disk with a known Content-Length. One delivery
// is one Bot API request, paced like every message; the recipient is checked again first.

// ErrArtifactGone: the artifact (or its file) no longer exists; it is skipped.
var ErrArtifactGone = errors.New("artifact no longer exists")

// ArtifactFile is an open stored artifact.
type ArtifactFile struct {
	Name string
	Size int64
	Body io.ReadCloser
}

// Files opens the stored artifacts of a task.
type Files interface {
	// OpenArtifact opens the artifact when it belongs to the task; ErrArtifactGone otherwise.
	OpenArtifact(ctx context.Context, taskID, artifactID string) (ArtifactFile, error)
}

// Recipients is the Alert Center as the document sender needs it.
type Recipients interface {
	DocumentChat(ctx context.Context, userID, projectID string) (int64, bool, error)
	DocumentSent(ctx context.Context, p app.DocumentPayload, artifactID string) error
}

// DocumentSender is the outbox handler of app.TopicTelegramSendDocument; it shares the Sender's bot, client and
// pacer.
type DocumentSender struct {
	*Sender
	Files      Files
	Recipients Recipients
}

type inputDocument struct {
	Type    string `json:"type"`
	Media   string `json:"media"`
	Caption string `json:"caption,omitempty"`
}

// Deliver uploads the files of one document message. Without a bot token, a recipient no longer allowed, or files
// all deleted meanwhile, nothing is sent. Telegram's 4xx rejections are permanent (the dead-letter hook offers a
// link instead), 429 and 5xx are retried.
func (s *DocumentSender) Deliver(ctx context.Context, d messaging.Delivery) error {
	var p app.DocumentPayload
	if err := json.Unmarshal(d.Payload, &p); err != nil || p.TaskID == "" || p.UserID == "" || len(p.Files) == 0 ||
		len(p.Files) > domain.MaxMediaGroup {
		return messaging.Permanent(errors.New("telegram.send_document: bad payload"))
	}
	token, err := s.Bot.Token(ctx)
	if errors.Is(err, ErrNotConfigured) {
		s.info("telegram files skipped: the bot is not configured", d.Key)
		return nil
	}
	if err != nil {
		return fmt.Errorf("reading bot token: %w", err)
	}
	chat, ok, err := s.Recipients.DocumentChat(ctx, p.UserID, p.ProjectID)
	if err != nil {
		return fmt.Errorf("checking the recipient: %w", err)
	}
	if !ok {
		s.info("telegram files skipped: the recipient no longer gets them", d.Key)
		return nil
	}
	type part struct {
		item app.DocumentItem
		file ArtifactFile
	}
	var parts []part
	defer func() {
		for _, pt := range parts {
			_ = pt.file.Body.Close()
		}
	}()
	var total int64
	for _, it := range p.Files {
		f, err := s.Files.OpenArtifact(ctx, p.TaskID, it.ArtifactID)
		if errors.Is(err, ErrArtifactGone) {
			continue
		}
		if err != nil {
			return fmt.Errorf("opening a returned file: %w", err)
		}
		parts = append(parts, part{item: it, file: f})
		total += f.Size
	}
	if len(parts) == 0 {
		return nil
	}
	if total > domain.MaxDocumentBytes {
		return messaging.Permanent(errors.New("telegram.send_document: files above the upload limit"))
	}

	// The body: the form fields and each file's part header buffered, the files streamed between them.
	var segs []io.Reader
	var length int64
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	flush := func() {
		b := bytes.Clone(buf.Bytes())
		segs, length = append(segs, bytes.NewReader(b)), length+int64(len(b))
		buf.Reset()
	}
	_ = mw.WriteField("chat_id", strconv.FormatInt(chat, 10))
	method := "sendDocument"
	if len(parts) == 1 {
		_ = mw.WriteField("caption", parts[0].item.Caption)
	} else {
		method = "sendMediaGroup"
		media := make([]inputDocument, 0, len(parts))
		for i, pt := range parts {
			media = append(media, inputDocument{Type: "document", Media: "attach://file" + strconv.Itoa(i), Caption: pt.item.Caption})
		}
		b, err := json.Marshal(media)
		if err != nil {
			return err
		}
		_ = mw.WriteField("media", string(b))
	}
	for i, pt := range parts {
		field := "document"
		if len(parts) > 1 {
			field = "file" + strconv.Itoa(i)
		}
		h := textproto.MIMEHeader{}
		h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="%s"; filename="%s"`, field, quoteName(pt.file.Name)))
		h.Set("Content-Type", "application/octet-stream")
		if _, err := mw.CreatePart(h); err != nil {
			return err
		}
		flush()
		segs, length = append(segs, io.LimitReader(pt.file.Body, pt.file.Size)), length+pt.file.Size
	}
	_ = mw.Close()
	flush()

	if err := s.paceN(ctx, chat, len(parts)); err != nil {
		return err
	}
	if err := s.send(ctx, token, method, io.MultiReader(segs...), length, mw.FormDataContentType()); err != nil {
		return err
	}
	for _, pt := range parts {
		// The files are delivered: a failed audit write must not send them again.
		if err := s.Recipients.DocumentSent(ctx, p, pt.item.ArtifactID); err != nil && s.Logger != nil {
			s.Logger.Warn("recording a file sent to Telegram", "key", d.Key, "err", err)
		}
	}
	return nil
}

// quoteName escapes a file name for a multipart header (the name is already free of control characters).
func quoteName(s string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\r", "", "\n", "").Replace(s)
}

func (s *Sender) info(msg, key string) {
	if s.Logger != nil {
		s.Logger.Info(msg, "key", key)
	}
}
