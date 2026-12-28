package protocol

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// A run of a project's orchestrator chat belongs to no task, but a runner requires one and keeps CLI sessions per
// (project, task). The Control Plane names a pseudo-task for it (KIN-640): stable per project, so the session can be
// resumed, within the runner's id rules (also those of its work branches), and never a task's id, which has no "_".
const projectChatPrefix = "project-chat_"

// ProjectChatTask is the pseudo-task of the project's chat.
func ProjectChatTask(projectID string) string {
	h := sha256.Sum256([]byte(projectID))
	return projectChatPrefix + hex.EncodeToString(h[:16])
}

// MainChatTask is the pseudo-task of a person's main chat (KIN-653): a project chat's kind to the runner, which keeps
// and cleans its sessions the same way, and never a project's (a project id has no ":").
func MainChatTask(userID string) string { return ProjectChatTask("user:" + userID) }

// ProjectReportTask is the pseudo-task of the project's reports (KIN-701): the runner treats it as a project chat's, and
// their sessions stay apart from the chat's.
func ProjectReportTask(projectID string) string { return ProjectChatTask("report:" + projectID) }

// IsProjectChatTask reports whether task is a project chat's pseudo-task.
func IsProjectChatTask(task string) bool { return strings.HasPrefix(task, projectChatPrefix) }
