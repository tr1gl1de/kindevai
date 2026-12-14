package app_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/alerts/app"
	"github.com/tr1gl1de/kindevai/internal/alerts/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
)

// catalog is the workflow's artifacts of task T1.
type catalog map[string]domain.DocumentFile

func (c catalog) TaskArtifacts(_ context.Context, taskID string, ids []string) ([]domain.DocumentFile, error) {
	var out []domain.DocumentFile
	for _, id := range ids {
		if f, ok := c[id]; ok && taskID == "T1" {
			out = append(out, f)
		}
	}
	return out, nil
}

var files = catalog{
	"A1":  {ID: "A1", Name: "report.md", Size: 10},
	"A2":  {ID: "A2", Name: "data.csv", Size: 20},
	"BIG": {ID: "BIG", Name: "dump.zip", Size: domain.MaxDocumentBytes + 1},
}

func artifactsEvent(seq string, ids ...string) app.TaskEventRequest {
	return event("T1", seq, domain.TaskEvent{Kind: domain.TaskEventArtifacts, Count: len(ids), Names: ids, Artifacts: ids})
}

func (o *outbox) all() []messaging.Message {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]messaging.Message(nil), o.msgs...)
}

func docPayload(t *testing.T, m messaging.Message) app.DocumentPayload {
	t.Helper()
	var p app.DocumentPayload
	if err := json.Unmarshal(m.Payload, &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func sendPayload(t *testing.T, m messaging.Message) app.SendPayload {
	t.Helper()
	var p app.SendPayload
	if err := json.Unmarshal(m.Payload, &p); err != nil {
		t.Fatal(err)
	}
	return p
}

// KIN-134 AC: after the grouped "artifact returned" message each recipient gets the files: one document request
// (an album up to 10 files), then a link message for a file above the Bot API limit; all after the text (one
// ordering key per chat); a deleted file is skipped and a repeated flush sends nothing twice.
func TestArtifactNoticeSendsTheFilesAfterTheMessage(t *testing.T) {
	t.Parallel()
	f := newFixture()
	ctx := t.Context()
	f.svc.Artifacts = files
	f.svc.PublicURL = "https://kindev.example"
	f.svc.People = fakePeople{owners: []string{"owner"}, chats: map[string]int64{"owner": 100}}
	for _, e := range []app.TaskEventRequest{artifactsEvent("A1", "A1"), artifactsEvent("A2", "A2", "GONE", "BIG")} {
		if err := f.svc.NotifyTaskEvent(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	if n := f.flushAfterWindow(t); n != 1 {
		t.Fatalf("messages = %d", n)
	}
	if n := f.flushAfterWindow(t); n != 0 {
		t.Fatalf("second flush = %d", n)
	}
	msgs := f.out.all()
	if len(msgs) != 3 {
		t.Fatalf("messages = %+v", msgs)
	}
	for _, m := range msgs {
		if m.OrderingKey != "tgchat/100" || m.Adapter != app.AdapterTelegram {
			t.Fatalf("message %s without the chat's ordering key: %q", m.Topic, m.OrderingKey)
		}
	}
	if msgs[0].Topic != app.TopicTelegramSend || !strings.Contains(sendPayload(t, msgs[0]).Text, "returned 3 files") {
		t.Fatalf("first message = %+v", msgs[0])
	}
	doc := msgs[1]
	p := docPayload(t, doc)
	if doc.Topic != app.TopicTelegramSendDocument || doc.Key != "tgdoc/owner/A1" || p.UserID != "owner" ||
		p.TaskID != "T1" || p.ProjectID != "p1" || len(p.Files) != 2 || p.Files[0].ArtifactID != "A1" ||
		p.Files[1].ArtifactID != "A2" || p.Files[0].Caption != "report.md\nTask: Fix login" {
		t.Fatalf("document message = %s %+v", doc.Key, p)
	}
	link := sendPayload(t, msgs[2])
	if msgs[2].Topic != app.TopicTelegramSend || link.StartParam != "artifact_T1_BIG" || link.Button != "Download in the app" ||
		link.WebURL != "https://kindev.example/tasks/T1#file-BIG" || !strings.Contains(link.Text, "too large") ||
		strings.Contains(link.WebURL, "/s/") {
		t.Fatalf("link message = %+v", link)
	}
}

// KIN-134 AC: only linked project members who want the "artifacts" type and did not mute the project get the files;
// the language of the captions is the recipient's.
func TestArtifactFilesRespectPreferences(t *testing.T) {
	t.Parallel()
	f := newFixture()
	ctx := t.Context()
	f.svc.Artifacts = files
	// owner: muted the project; admin: not linked; member (the author): Russian.
	f.repo.prefs["owner"] = domain.Preferences{UserID: "owner", Language: domain.LangEN, MutedProjects: []string{"p1"}}
	f.repo.prefs["member"] = domain.Preferences{UserID: "member", Language: domain.LangRU}
	if err := f.svc.NotifyTaskEvent(ctx, artifactsEvent("A1", "A1")); err != nil {
		t.Fatal(err)
	}
	f.flushAfterWindow(t)
	var docs []app.DocumentPayload
	for _, m := range f.out.all() {
		if m.Topic == app.TopicTelegramSendDocument {
			docs = append(docs, docPayload(t, m))
		}
	}
	if len(docs) != 1 || docs[0].UserID != "member" || docs[0].Files[0].Caption != "report.md\nЗадача: Fix login" {
		t.Fatalf("documents = %+v", docs)
	}

	// Turning the type off before the flush drops the files with the message.
	g := newFixture()
	g.svc.Artifacts = files
	if err := g.svc.NotifyTaskEvent(ctx, artifactsEvent("A1", "A1")); err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{"owner", "member"} {
		g.repo.prefs[u] = domain.Preferences{UserID: u, Language: domain.LangEN,
			Disabled: []domain.NotificationType{domain.NotifyArtifactReturned}}
	}
	g.flushAfterWindow(t)
	if msgs := g.out.all(); len(msgs) != 0 {
		t.Fatalf("sent with the type off: %+v", msgs)
	}
}

// KIN-134 AC: the recipient is checked again at delivery (Telegram still linked, still a member, the type still
// wanted, the project not muted).
func TestDocumentChatRechecksTheRecipient(t *testing.T) {
	t.Parallel()
	f := newFixture()
	ctx := t.Context()
	f.repo.prefs["owner"] = domain.Preferences{UserID: "owner", Language: domain.LangEN, MutedProjects: []string{"p1"}}
	for _, tc := range []struct {
		user, project string
		chat          int64
		ok            bool
	}{
		{"member", "p1", 300, true},
		{"owner", "p1", 0, false},  // muted
		{"admin", "p1", 0, false},  // not linked
		{"member", "p2", 0, false}, // gone project
		{"alien", "p1", 0, false},  // not a member
		{"", "p1", 0, false},
	} {
		chat, ok, err := f.svc.DocumentChat(ctx, tc.user, tc.project)
		if err != nil || ok != tc.ok || chat != tc.chat {
			t.Errorf("%s/%s: chat %d ok %v err %v", tc.user, tc.project, chat, ok, err)
		}
	}
}

// KIN-134 AC: a document message that went dead gives the recipient a link into the app for each file and raises
// a project alert; running the hook again adds nothing.
func TestDeadDocumentSendsLinksAndRaisesAnAlert(t *testing.T) {
	t.Parallel()
	f := newFixture()
	ctx := t.Context()
	f.svc.Artifacts = files
	body, _ := json.Marshal(app.DocumentPayload{UserID: "member", TaskID: "T1", ProjectID: "p1", Title: "Fix login",
		Language: "en", Files: []app.DocumentItem{{ArtifactID: "A1"}, {ArtifactID: "A2"}}})
	d := messaging.Delivery{Adapter: app.AdapterTelegram, Topic: app.TopicTelegramSendDocument, Key: "tgdoc/member/A1",
		Payload: body}
	for range 2 {
		if err := f.svc.DocumentDead(ctx, d, nil); err != nil {
			t.Fatal(err)
		}
	}
	var links []app.SendPayload
	keys := map[string]bool{}
	for _, m := range f.out.all() {
		if m.Topic == app.TopicTelegramSend && strings.HasPrefix(m.Key, "tgdocfail/") {
			keys[m.Key] = true
			if len(keys) > len(links) {
				links = append(links, sendPayload(t, m))
			}
		}
	}
	if len(links) != 2 || links[0].ChatID != 300 || links[0].StartParam != "artifact_T1_A1" ||
		!strings.Contains(links[0].Text, "Could not send") {
		t.Fatalf("links = %+v", links)
	}
	var raised []domain.Alert
	for _, a := range f.repo.alerts {
		if a.Kind == domain.KindArtifactTelegramFailed {
			raised = append(raised, a)
		}
	}
	if len(raised) != 1 || raised[0].ProjectID != "p1" || raised[0].Occurrences != 1 || raised[0].Subject != "Fix login" ||
		raised[0].Details["files"] != "2" {
		t.Fatalf("alerts = %+v", raised)
	}
}
