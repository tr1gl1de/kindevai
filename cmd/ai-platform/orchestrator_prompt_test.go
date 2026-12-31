package main

import (
	"fmt"
	"strings"
	"testing"

	orchdomain "github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	sessiondomain "github.com/tr1gl1de/kindevai/internal/runner/session/domain"
	workflowdomain "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KIN-712: what the orchestrator composes from the longest history and the most task facts passes the runner's own
// assignment check. The composition root is the one place that may know both sides.
func TestLargestOrchestratorPromptPassesTheRunnersCheck(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("я", orchdomain.MaxTextLen/2)
	var in orchdomain.PromptInput
	for i := range orchdomain.MaxHistory {
		in.History = append(in.History, orchdomain.Message{Role: orchdomain.RoleAssistant, Text: long})
		in.Pending = append(in.Pending, orchdomain.Message{Role: orchdomain.RoleUser, Text: fmt.Sprintf("%d %s", i, long[:len(long)-8])})
	}
	var tasks []orchdomain.TaskLine
	for i := range orchdomain.MaxTaskLines {
		tasks = append(tasks, orchdomain.TaskLine{ID: fmt.Sprintf("t%d", i), State: "RUNNING",
			Title: strings.Repeat("ю", 120), Steps: strings.Repeat("э", orchdomain.MaxStepsText)})
	}
	project, main := in, in
	project.Tasks = tasks
	for i := range 100 {
		main.Projects = append(main.Projects, orchdomain.ProjectFacts{ProjectRef: orchdomain.ProjectRef{ID: fmt.Sprintf("p%d", i), Name: long[:60]}, Tasks: tasks})
	}
	for name, input := range map[string]orchdomain.PromptInput{"project": project, "main": main} {
		a := sessiondomain.Assignment{Step: "STEP1", Fence: 1, Execution: "EX1", Task: "T1", Project: "P1", Repository: "acme/app",
			Adapter: sessiondomain.AgentClaude, Prompt: orchdomain.Prompt(input)}
		if err := sessiondomain.CheckAssignment(a, sessiondomain.Policy{}); err != nil {
			t.Errorf("%s prompt of %d bytes: %v", name, len(a.Prompt), err)
		}
	}
}

// KIN-712: every copy of the prompt limit is the protocol's, the runner's own above all.
func TestPromptLimitsAgree(t *testing.T) {
	t.Parallel()
	for name, limit := range map[string]int{"runner": sessiondomain.MaxPrompt, "workflow": workflowdomain.MaxPromptBytes,
		"orchestrator": orchdomain.MaxPromptBytes} {
		if limit != protocol.MaxPromptBytes {
			t.Errorf("%s limit %d, protocol %d", name, limit, protocol.MaxPromptBytes)
		}
	}
}
