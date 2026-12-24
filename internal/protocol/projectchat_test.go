package protocol

import (
	"regexp"
	"strings"
	"testing"
)

// KIN-640: the pseudo-task of a project's chat is stable, differs between projects, fits the runner's id rules and
// cannot be a task's id (the platform's ids have no "_").
func TestProjectChatTask(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("P", 128)
	a, b := ProjectChatTask("p1"), ProjectChatTask(long)
	if a != ProjectChatTask("p1") || a == b || a == ProjectChatTask("p2") {
		t.Fatalf("ids %q %q", a, b)
	}
	id := regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
	for _, v := range []string{a, b} {
		if !id.MatchString(v) || strings.Contains(v, "--") || strings.HasSuffix(v, "-") || !IsProjectChatTask(v) {
			t.Fatalf("id %q", v)
		}
	}
	for _, v := range []string{"", "T1", "JBSWY3DPEHPK3PXPJBSWY3DPEH"} {
		if IsProjectChatTask(v) {
			t.Fatalf("%q taken for a project chat", v)
		}
	}
}
