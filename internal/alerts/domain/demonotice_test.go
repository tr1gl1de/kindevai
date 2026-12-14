package domain_test

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/alerts/domain"
)

var update = flag.Bool("update", false, "rewrite the golden files")

// The pull request number the golden file replaces with {pr}: no real message carries it.
const goldenPR = 987654321

// demoNotice is what the presentation kit's recording shows as the Telegram message about a merged task (KIN-166):
// the bot's own text and button, with {title}, {project} and {pr} for the values of the recorded run.
type demoNotice struct {
	Text   string `json:"text"`
	Button string `json:"button"`
}

// KIN-166: the presentation kit (web/e2e/capture) draws the Telegram notification from this golden file, so the
// recording shows the message the bot really sends when a task's pull request is opened and merged: the product's
// own renderer writes it, and a changed message fails here until the golden file is rewritten with -update.
func TestDemoCaptureNoticeMatchesTheBotMessage(t *testing.T) {
	t.Parallel()
	events := []domain.TaskEvent{{Kind: domain.TaskEventPROpened, PullRequest: goldenPR}, {Kind: domain.TaskEventMerged}}
	typ, ok := domain.TaskEventMerged.Type()
	if !ok {
		t.Fatal("merged has no notification type")
	}
	got := map[string]demoNotice{}
	for _, l := range []domain.Language{domain.LangEN, domain.LangRU} {
		text := domain.RenderTaskEvents(l, "{title}", "{project}", events)
		got[string(l)] = demoNotice{Text: strings.ReplaceAll(text, "987654321", "{pr}"), Button: domain.ButtonLabel(l, typ)}
	}
	path := filepath.Join("testdata", "demo-capture-notice.golden.json")
	if *update {
		b, err := json.MarshalIndent(got, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, append(b, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var want map[string]demoNotice
	if err := json.Unmarshal(b, &want); err != nil {
		t.Fatal(err)
	}
	for l, w := range want {
		if got[l] != w {
			t.Errorf("%s: the bot sends %+v, the presentation kit shows %+v (go test -run %s -update)", l, got[l], w, t.Name())
		}
	}
	if len(want) != len(got) {
		t.Errorf("golden languages %d, want %d", len(want), len(got))
	}
}
