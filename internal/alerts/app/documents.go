package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/tr1gl1de/kindevai/internal/alerts/domain"
	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/platform/redact"
)

// Returned files in Telegram (KIN-134, KB KIN-A-29 §1). When a grouped task message announces returned files, the
// flusher enqueues, right after it and in the same transaction, the files themselves: one telegram.send_document
// per upload request (one file → sendDocument, up to MaxMediaGroup → an album of documents) and, for a file above
// the Bot API limit, a telegram.send message with a button opening the file in the Mini App. The message and the
// files share the chat's ordering key, so the files arrive after the text. One outbox message is one Bot API call:
// a retry never repeats a request that already succeeded.

// TopicTelegramSendDocument uploads stored artifacts to one linked user.
const TopicTelegramSendDocument = "telegram.send_document"

// KindArtifactSentTelegram is the audit event of a file delivered to a user's Telegram chat.
const KindArtifactSentTelegram = "artifact.sent_telegram"

// ArtifactCatalog is the workflow's stored artifacts as the notifier needs them.
type ArtifactCatalog interface {
	// TaskArtifacts returns those of ids that still exist and belong to the task, in the order of ids.
	TaskArtifacts(ctx context.Context, taskID string, ids []string) ([]domain.DocumentFile, error)
}

// DocumentItem is one file of a document message: the artifact and its caption (rendered at enqueue time).
type DocumentItem struct {
	ArtifactID string `json:"artifactId"`
	Caption    string `json:"caption"`
}

// DocumentPayload is the outbox payload of TopicTelegramSendDocument: ids, the recipient (whose chat and rights are
// looked up again at delivery) and the captions; never file content or the bot token.
type DocumentPayload struct {
	UserID    string         `json:"userId"`
	TaskID    string         `json:"taskId"`
	ProjectID string         `json:"projectId"`
	Title     string         `json:"title"`
	Language  string         `json:"language"`
	Files     []DocumentItem `json:"files"`
}

// chatOrderingKey serialises the task message and the files sent after it in one chat.
func chatOrderingKey(chat int64) string { return "tgchat/" + strconv.FormatInt(chat, 10) }

// groupArtifacts lists the artifact ids the group's notices announced, in order, without repeats, at most
// MaxDocumentsPerMessage.
func groupArtifacts(g domain.NoticeGroup) []string {
	var ids []string
	for _, n := range g.Notices {
		if n.Event.Kind != domain.TaskEventArtifacts {
			continue
		}
		for _, id := range n.Event.Artifacts {
			if id != "" && !slices.Contains(ids, id) && len(ids) < domain.MaxDocumentsPerMessage {
				ids = append(ids, id)
			}
		}
	}
	return ids
}

// documents enqueues the files a sent group announced, after its message (ordering key of the chat).
func (f *flush) documents(ctx context.Context, u string, chat int64, prefs domain.Preferences, g domain.NoticeGroup,
	title string) error {
	s := f.s
	ids := groupArtifacts(g)
	if s.Artifacts == nil || len(ids) == 0 {
		return nil
	}
	files, err := s.Artifacts.TaskArtifacts(ctx, g.TaskID, ids)
	if err != nil {
		return fmt.Errorf("loading returned files: %w", err)
	}
	projectID := g.Notices[len(g.Notices)-1].ProjectID
	batches, oversize := domain.PlanDocuments(files)
	for _, b := range batches {
		p := DocumentPayload{UserID: u, TaskID: g.TaskID, ProjectID: projectID, Title: redact.Outbound(title),
			Language: string(prefs.Language)}
		for _, file := range b {
			p.Files = append(p.Files, DocumentItem{ArtifactID: file.ID,
				Caption: redact.Outbound(domain.DocumentCaption(prefs.Language, file.Name, title))})
		}
		body, err := json.Marshal(p)
		if err != nil {
			return err
		}
		if err := s.Outbox.Enqueue(ctx, messaging.Message{Adapter: AdapterTelegram, Topic: TopicTelegramSendDocument,
			Key: "tgdoc/" + u + "/" + b[0].ID, Payload: body, OrderingKey: chatOrderingKey(chat)}); err != nil {
			return fmt.Errorf("enqueueing returned files: %w", err)
		}
	}
	for _, file := range oversize {
		if err := s.enqueueLink(ctx, "tgdoclink/"+u+"/"+file.ID, chat, prefs.Language, g.TaskID, title, file, true); err != nil {
			return err
		}
	}
	return nil
}

// enqueueLink sends a message offering one file in the Mini App (and, over HTTPS, in the browser): the task page
// opens that file's preview with its download. Never a public share link.
func (s *Service) enqueueLink(ctx context.Context, key string, chat int64, l domain.Language, taskID, title string,
	file domain.DocumentFile, tooLarge bool) error {
	p := SendPayload{ChatID: chat, Text: domain.RenderArtifactLink(l, file.Name, file.Size, title, tooLarge),
		Button: domain.DownloadButtonLabel(l), StartParam: domain.ArtifactStartParam(taskID, file.ID)}
	if web := s.webURL("/tasks/" + taskID + "#file-" + file.ID); web != "" {
		p.WebURL, p.WebButton = web, domain.WebButtonLabel(l)
	}
	p.mask()
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	if err := s.Outbox.Enqueue(ctx, messaging.Message{Adapter: AdapterTelegram, Topic: TopicTelegramSend, Key: key,
		Payload: b, OrderingKey: chatOrderingKey(chat)}); err != nil {
		return fmt.Errorf("enqueueing file link: %w", err)
	}
	return nil
}

// DocumentChat is the Telegram chat to send a task's files to user, checked again at delivery: an enabled user
// with Telegram linked, who still sees the project (an Owner or a member), wants the "artifacts" type and has not
// muted the project. ok is false otherwise: nothing may be sent.
func (s *Service) DocumentChat(ctx context.Context, userID, projectID string) (int64, bool, error) {
	if userID == "" || projectID == "" {
		return 0, false, nil
	}
	chat, linked, err := s.People.TelegramChat(ctx, userID)
	if err != nil || !linked {
		return 0, false, err
	}
	if _, err := s.Projects.Name(ctx, projectID); errors.Is(err, domain.ErrNotFound) {
		return 0, false, nil
	} else if err != nil {
		return 0, false, fmt.Errorf("loading project: %w", err)
	}
	aud, err := s.taskAudience(ctx, projectID)
	if err != nil {
		return 0, false, err
	}
	if !aud.sees(userID) {
		return 0, false, nil
	}
	prefs, err := s.Repo.Preferences(ctx, userID)
	if err != nil {
		return 0, false, fmt.Errorf("loading preferences: %w", err)
	}
	if !prefs.Wants(domain.NotifyArtifactReturned) || prefs.Muted(projectID) {
		return 0, false, nil
	}
	return chat, true, nil
}

// DocumentSent records that a file reached the user's Telegram chat (audit artifact.sent_telegram).
func (s *Service) DocumentSent(ctx context.Context, p DocumentPayload, artifactID string) error {
	return s.Audit.Record(ctx, auditapp.Entry{Actor: auditapp.System(), Kind: KindArtifactSentTelegram,
		ProjectID: p.ProjectID, Subject: "task:" + p.TaskID,
		Details: map[string]string{"artifact": artifactID, "recipient": p.UserID}})
}

// ArtifactDeliveryDedupKey groups a task's failed file deliveries into one alert.
func ArtifactDeliveryDedupKey(taskID string) string { return "telegram-artifacts/" + taskID }

// DocumentDead is the dead-letter hook of TopicTelegramSendDocument (it runs in the transaction marking the message
// dead): the recipient, if still allowed, gets a link into the app for each file, and the project gets an alert.
// Both are keyed by the dead message, so running it again adds nothing.
func (s *Service) DocumentDead(ctx context.Context, d messaging.Delivery, _ error) error {
	var p DocumentPayload
	if err := json.Unmarshal(d.Payload, &p); err != nil || p.TaskID == "" || p.ProjectID == "" || len(p.Files) == 0 {
		return nil // a malformed message has nobody to tell
	}
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		ids := make([]string, 0, len(p.Files))
		for _, f := range p.Files {
			ids = append(ids, f.ArtifactID)
		}
		var files []domain.DocumentFile
		if s.Artifacts != nil {
			var err error
			if files, err = s.Artifacts.TaskArtifacts(ctx, p.TaskID, ids); err != nil {
				return fmt.Errorf("loading returned files: %w", err)
			}
		}
		if len(files) == 0 {
			return nil // deleted meanwhile: nothing was lost
		}
		chat, ok, err := s.DocumentChat(ctx, p.UserID, p.ProjectID)
		if err != nil {
			return err
		}
		if ok {
			for _, f := range files {
				if err := s.enqueueLink(ctx, "tgdocfail/"+d.Key+"/"+f.ID, chat, domain.Language(p.Language),
					p.TaskID, p.Title, f, false); err != nil {
					return err
				}
			}
		}
		subject := p.Title
		if subject == "" {
			subject = p.TaskID
		}
		return s.Raise(ctx, "dead/"+d.Key, domain.Occurrence{ProjectID: p.ProjectID,
			Kind: domain.KindArtifactTelegramFailed, Severity: domain.SeverityWarning,
			DedupKey: ArtifactDeliveryDedupKey(p.TaskID), Subject: clipField(subject),
			Details: map[string]string{"taskId": p.TaskID, "files": strconv.Itoa(len(files))}})
	})
}

// clipField keeps an alert field printable and within its 200 bytes (a task title is free text).
func clipField(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(s, ""))
	for len(s) > 200 {
		_, n := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-n]
	}
	return s
}
