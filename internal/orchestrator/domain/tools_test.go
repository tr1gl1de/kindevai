package domain

import (
	"encoding/json"
	"testing"
)

// KIN-654: every write a run's token may call is one action of the closed allowlist, and nothing else is offered.
func TestEveryWriteToolIsAnAllowlistedAction(t *testing.T) {
	t.Parallel()
	args := json.RawMessage(`{"projectId":"p1","taskId":"t1","key":"abc-1","stage":"Review","title":"T","description":"D","text":"hello","brief":"All of it"}`)
	want := map[string]ActionType{"create_task": ActionCreateTask, "start_task": ActionStartTask, "send_message": ActionNoteTask,
		"stop_task": ActionPauseTask, "continue_task": ActionResumeTask, "raise_task": ActionReorder,
		"tracker_create": ActionCreateIssue, "tracker_comment": ActionCommentIssue, "tracker_set_stage": ActionSetStage,
		"create_report": ActionCreateReport}
	for tool, typ := range want {
		payload, err := ToolAction(tool, args)
		if err != nil {
			t.Fatalf("%s: %v", tool, err)
		}
		m := map[string]any{}
		if err := json.Unmarshal(payload, &m); err != nil {
			t.Fatal(err)
		}
		delete(m, "project") // the main chat's routing takes it off
		b, _ := json.Marshal(m)
		if a, err := ParseAction(b); err != nil || a.Type != typ || !ToolAllowed(tool) {
			t.Fatalf("%s: %v %v from %s", tool, a.Type, err, b)
		}
	}
	for _, no := range []string{"answer_question", "pin_task", "unpin_task", "merge", "create_token"} {
		if _, err := ToolAction(no, args); err == nil || ToolAllowed(no) {
			t.Errorf("%s is offered", no)
		}
	}
	if _, err := ToolAction("send_message", json.RawMessage(`{"taskId":"t1","text":"x","kind":"plan"}`)); err == nil {
		t.Error("a plan message is no note")
	}
	if len(ToolNames()) != 20 {
		t.Errorf("%d names: %v", len(ToolNames()), ToolNames())
	}
}
