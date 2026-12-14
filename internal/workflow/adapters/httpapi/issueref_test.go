package httpapi

import (
	"encoding/json"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KIN-240 (RFC KB KIN-A-34 §7): a task names its tracker issue as issue{provider,key}; youtrackIssue stays for one
// release as the deprecated field.
func TestTaskViewCarriesTheIssueRef(t *testing.T) {
	t.Parallel()
	yt := taskView(domain.Task{ID: "t1", YouTrackIssue: "KIN-7", State: domain.TaskReady})
	b, err := json.Marshal(yt)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	issue, _ := got["issue"].(map[string]any)
	if issue["provider"] != "youtrack" || issue["key"] != "KIN-7" || got["youtrackIssue"] != "KIN-7" {
		t.Fatalf("task JSON = %s", b)
	}
	if b, _ := json.Marshal(taskView(domain.Task{ID: "t2", State: domain.TaskReady})); json.Valid(b) {
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		if _, ok := m["issue"]; ok {
			t.Fatalf("a manual task has an issue: %s", b)
		}
	}
}
