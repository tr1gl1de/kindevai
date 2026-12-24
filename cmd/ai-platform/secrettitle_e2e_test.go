package main

import (
	"testing"

	approvals "github.com/tr1gl1de/kindevai/internal/approvals/domain"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KIN-635: a title shaped like a credential used to make the outbox refuse the task's notifications and roll back
// the transitions they announce, so the task could never finish.
func TestATaskWithACredentialShapedTitleCompletes(t *testing.T) {
	t.Parallel()
	e := newAcceptanceEnv(t, 2)
	e.autonomy(t, approvals.Autonomy{Merge: true})
	task := e.issueTaskTitled(t, workflow.RiskL0, "Remove token=abc from the webhook URL")
	e.implementAndPublish(t, task.ID)
	e.gh.set(func(f *acceptGitHub) { f.conclusion = "success" })
	e.checkSuite(t, task.ID, "delivery-1", "success")
	e.completed(t, task.ID)
}
