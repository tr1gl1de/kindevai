// Package events turns the monitors' and approvals' outbox events (KIN-20, KIN-24) into Alert Center use cases.
// The producers enqueue them with adapter "alerts" / "telegram"; the Control Plane registers these handlers for
// their topics.
package events

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/tr1gl1de/kindevai/internal/alerts/app"
	"github.com/tr1gl1de/kindevai/internal/alerts/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
)

// Handlers are the outbox handlers of the Alert Center.
type Handlers struct{ Svc *app.Service }

// decode parses a payload; a malformed one can never succeed, so it is permanent.
func decode(d messaging.Delivery, v any) error {
	if err := json.Unmarshal(d.Payload, v); err != nil {
		return messaging.Permanent(fmt.Errorf("%s payload: %w", d.Topic, err))
	}
	return nil
}

// permanent marks validation failures (a bad event stays bad) as permanent.
func permanent(err error) error {
	var ve *domain.ValidationError
	if errors.As(err, &ve) {
		return messaging.Permanent(err)
	}
	return err
}

// RunnerDedupKey groups a runner's unreachable alerts until it recovers.
func RunnerDedupKey(runnerID string) string { return "runner/" + runnerID + "/unreachable" }

// RunnerUnreachable handles alerts.runner_unreachable {runnerId, since, missedHeartbeats}.
func (h Handlers) RunnerUnreachable(ctx context.Context, d messaging.Delivery) error {
	var p struct {
		RunnerID string `json:"runnerId"`
		Since    string `json:"since"`
	}
	if err := decode(d, &p); err != nil {
		return err
	}
	if p.RunnerID == "" {
		return messaging.Permanent(errors.New("runner_unreachable: no runnerId"))
	}
	return permanent(h.Svc.Raise(ctx, d.Key, domain.Occurrence{Kind: domain.KindRunnerUnreachable,
		Severity: domain.SeverityWarning, DedupKey: RunnerDedupKey(p.RunnerID), Subject: p.RunnerID,
		Details: map[string]string{"runnerId": p.RunnerID, "since": p.Since}}))
}

// RunnerRecovered handles alerts.runner_recovered {runnerId}: the runner's unreachable alert resolves itself.
func (h Handlers) RunnerRecovered(ctx context.Context, d messaging.Delivery) error {
	var p struct {
		RunnerID string `json:"runnerId"`
	}
	if err := decode(d, &p); err != nil {
		return err
	}
	if p.RunnerID == "" {
		return messaging.Permanent(errors.New("runner_recovered: no runnerId"))
	}
	return h.Svc.ResolveKey(ctx, RunnerDedupKey(p.RunnerID))
}

// storageSeverity maps the KIN-20 volume levels (≥75% warning, ≥85% high = cleanup recommended, ≥95% or < 2 GiB
// critical) onto alert severities, so each rise escalates the grouped alert.
var storageSeverity = map[string]domain.Severity{
	"warning":  domain.SeverityInfo,
	"high":     domain.SeverityWarning,
	"critical": domain.SeverityCritical,
}

// StorageLevel handles alerts.storage_level {machineId, role, level, usedPercent, availableBytes, totalBytes}.
func (h Handlers) StorageLevel(ctx context.Context, d messaging.Delivery) error {
	var p struct {
		MachineID      string  `json:"machineId"`
		Role           string  `json:"role"`
		Level          string  `json:"level"`
		UsedPercent    float64 `json:"usedPercent"`
		AvailableBytes int64   `json:"availableBytes"`
	}
	if err := decode(d, &p); err != nil {
		return err
	}
	sev, ok := storageSeverity[p.Level]
	if !ok || p.MachineID == "" || p.Role == "" {
		return messaging.Permanent(fmt.Errorf("storage_level: bad level %q or volume", p.Level))
	}
	subject := p.MachineID + "/" + p.Role
	return permanent(h.Svc.Raise(ctx, d.Key, domain.Occurrence{Kind: domain.KindStorageLevel, Severity: sev,
		DedupKey: StorageDedupKey(p.MachineID, p.Role), Subject: subject, Details: map[string]string{
			"machineId": p.MachineID, "role": p.Role, "level": p.Level,
			"usedPercent":    strconv.FormatFloat(p.UsedPercent, 'f', 0, 64),
			"availableBytes": strconv.FormatInt(p.AvailableBytes, 10)}}))
}

// runnerOutputKey groups the Control Plane's "runner output storage full" alerts until output is stored again.
const runnerOutputKey = "runner-output/full"

// RunnerOutputFull handles alerts.runner_output_full {limitBytes, runnerId, stepId} (KIN-59): output of running
// executions is dropped because the Control Plane's runner output storage is full.
func (h Handlers) RunnerOutputFull(ctx context.Context, d messaging.Delivery) error {
	var p struct {
		LimitBytes int64  `json:"limitBytes"`
		RunnerID   string `json:"runnerId"`
		StepID     string `json:"stepId"`
	}
	if err := decode(d, &p); err != nil {
		return err
	}
	if p.LimitBytes <= 0 {
		return messaging.Permanent(errors.New("runner_output_full: no limitBytes"))
	}
	return permanent(h.Svc.Raise(ctx, d.Key, domain.Occurrence{Kind: domain.KindRunnerOutputFull,
		Severity: domain.SeverityWarning, DedupKey: runnerOutputKey, Subject: domain.ControlPlaneMachine, Details: map[string]string{
			"limitBytes": strconv.FormatInt(p.LimitBytes, 10), "limitMiB": strconv.FormatInt(p.LimitBytes>>20, 10),
			"runnerId": clipID(p.RunnerID), "stepId": clipID(p.StepID)}}))
}

// clipID keeps at most 128 bytes of the printable runes of an id the runner reported, so a malformed one never
// costs the alert.
func clipID(s string) string {
	var b strings.Builder
	for _, r := range strings.ToValidUTF8(s, "") {
		if unicode.IsControl(r) {
			continue
		}
		if b.Len()+utf8.RuneLen(r) > 128 {
			break
		}
		b.WriteRune(r)
	}
	return b.String()
}

// RunnerOutputRecovered handles alerts.runner_output_recovered {}: output is stored again, the alert resolves.
func (h Handlers) RunnerOutputRecovered(ctx context.Context, _ messaging.Delivery) error {
	return h.Svc.ResolveKey(ctx, runnerOutputKey)
}

// ApprovalRequested handles telegram.approval_requested {approvalId, projectId, taskId, planRevision, scope,
// reason, risk}: the Owners are told in Telegram.
func (h Handlers) ApprovalRequested(ctx context.Context, d messaging.Delivery) error {
	var p struct {
		ApprovalID string `json:"approvalId"`
		ProjectID  string `json:"projectId"`
		TaskID     string `json:"taskId"`
		Reason     string `json:"reason"`
		Risk       string `json:"risk"`
		Scope      string `json:"scope"`
	}
	if err := decode(d, &p); err != nil {
		return err
	}
	return permanent(h.Svc.NotifyApproval(ctx, app.ApprovalRequest{ApprovalID: p.ApprovalID, ProjectID: p.ProjectID,
		TaskID: p.TaskID, Risk: p.Risk, Reason: p.Reason, Scope: p.Scope}))
}

// TaskFinished handles telegram.task_finished {taskId, projectId, state, title, createdBy} (KIN-62): the
// task's audience is told in Telegram.
func (h Handlers) TaskFinished(ctx context.Context, d messaging.Delivery) error {
	var p struct {
		TaskID    string `json:"taskId"`
		ProjectID string `json:"projectId"`
		State     string `json:"state"`
		Title     string `json:"title"`
		CreatedBy string `json:"createdBy"`
	}
	if err := decode(d, &p); err != nil {
		return err
	}
	return permanent(h.Svc.NotifyTask(ctx, app.TaskFinished{TaskID: p.TaskID, ProjectID: p.ProjectID, State: p.State,
		Title: p.Title, CreatedBy: p.CreatedBy}))
}

// TaskEvent handles telegram.task_event {taskId, projectId, title, createdBy, event, participants} (KIN-144): the
// task's audience gets a notice, grouped into one Telegram message per task by the flusher. The delivery key (the
// workflow's task/<id>/<event>/<seq>) makes a redelivery a no-op.
func (h Handlers) TaskEvent(ctx context.Context, d messaging.Delivery) error {
	var p struct {
		TaskID       string           `json:"taskId"`
		ProjectID    string           `json:"projectId"`
		Title        string           `json:"title"`
		CreatedBy    string           `json:"createdBy"`
		Event        domain.TaskEvent `json:"event"`
		Participants []string         `json:"participants"`
	}
	if err := decode(d, &p); err != nil {
		return err
	}
	return permanent(h.Svc.NotifyTaskEvent(ctx, app.TaskEventRequest{Key: d.Key, TaskID: p.TaskID, ProjectID: p.ProjectID,
		Title: p.Title, CreatedBy: p.CreatedBy, Event: p.Event, Participants: p.Participants}))
}

// DecisionClosed handles telegram.decision_closed {decisionId, taskId, state, label, by, channel, at} (KIN-498): the
// request's Telegram messages are edited to show how it ended. The handler edits each message once.
func (h Handlers) DecisionClosed(ctx context.Context, d messaging.Delivery) error {
	var p struct {
		DecisionID string    `json:"decisionId"`
		State      string    `json:"state"`
		Label      string    `json:"label"`
		By         string    `json:"by"`
		Channel    string    `json:"channel"`
		Words      bool      `json:"words"`
		At         time.Time `json:"at"`
	}
	if err := decode(d, &p); err != nil {
		return err
	}
	switch {
	case p.DecisionID == "":
		return messaging.Permanent(fmt.Errorf("%s: no decision", d.Topic))
	case p.State != "answered" && p.State != "expired" && p.State != "cancelled":
		return messaging.Permanent(fmt.Errorf("%s: unknown state", d.Topic))
	}
	return h.Svc.DecisionClosed(ctx, p.DecisionID, domain.DecisionStatus{State: p.State, Label: p.Label, By: p.By,
		Channel: p.Channel, Words: p.Words, At: p.At})
}

// CardBlocked handles telegram.card_blocked {cardId, cardKey, title, projectId, blockedBy, blockedById, people, actor}
// (KIN-249): the people a card's new blocker concerns get a notice, grouped and capped with the task notices. The
// delivery key makes a redelivery a no-op.
func (h Handlers) CardBlocked(ctx context.Context, d messaging.Delivery) error {
	var p struct {
		CardID      string   `json:"cardId"`
		CardKey     string   `json:"cardKey"`
		Title       string   `json:"title"`
		ProjectID   string   `json:"projectId"`
		BlockedBy   string   `json:"blockedBy"`
		BlockedByID string   `json:"blockedById"`
		People      []string `json:"people"`
		Actor       string   `json:"actor"`
	}
	if err := decode(d, &p); err != nil {
		return err
	}
	return permanent(h.Svc.NotifyCardBlocked(ctx, app.CardBlocked{Key: d.Key, CardID: p.CardID, CardKey: p.CardKey,
		Title: p.Title, ProjectID: p.ProjectID, BlockedBy: p.BlockedBy, BlockedByID: p.BlockedByID, People: p.People,
		Actor: p.Actor}))
}

// StorageDedupKey groups a volume's level alerts until the volume recovers.
func StorageDedupKey(machineID, role string) string { return "storage/" + machineID + "/" + role }

// StorageRecovered handles alerts.storage_recovered {machineId, role}: the volume fell back below the recovery
// threshold (KIN-60 hysteresis), so its level alert resolves itself.
func (h Handlers) StorageRecovered(ctx context.Context, d messaging.Delivery) error {
	var p struct {
		MachineID string `json:"machineId"`
		Role      string `json:"role"`
	}
	if err := decode(d, &p); err != nil {
		return err
	}
	if p.MachineID == "" || p.Role == "" {
		return messaging.Permanent(errors.New("storage_recovered: no volume"))
	}
	return h.Svc.ResolveKey(ctx, StorageDedupKey(p.MachineID, p.Role))
}

// EgressDedupKey groups a runner's failed egress checks until a check passes.
func EgressDedupKey(runnerID string) string { return "runner/" + runnerID + "/egress" }

// EgressCheckFailed handles alerts.egress_check_failed {runnerId, testId, code}: a platform alert.
func (h Handlers) EgressCheckFailed(ctx context.Context, d messaging.Delivery) error {
	var p struct {
		RunnerID string `json:"runnerId"`
		TestID   string `json:"testId"`
		Code     string `json:"code"`
	}
	if err := decode(d, &p); err != nil {
		return err
	}
	if p.RunnerID == "" {
		return messaging.Permanent(errors.New("egress_check_failed: no runnerId"))
	}
	return permanent(h.Svc.Raise(ctx, d.Key, domain.Occurrence{Kind: domain.KindEgressCheckFailed,
		Severity: domain.SeverityWarning, DedupKey: EgressDedupKey(p.RunnerID), Subject: p.RunnerID,
		Details: map[string]string{"runnerId": p.RunnerID, "testId": p.TestID, "code": clip(p.Code)}}))
}

// EgressCheckPassed handles alerts.egress_check_passed {runnerId}.
func (h Handlers) EgressCheckPassed(ctx context.Context, d messaging.Delivery) error {
	var p struct {
		RunnerID string `json:"runnerId"`
	}
	if err := decode(d, &p); err != nil {
		return err
	}
	if p.RunnerID == "" {
		return messaging.Permanent(errors.New("egress_check_passed: no runnerId"))
	}
	return h.Svc.ResolveKey(ctx, EgressDedupKey(p.RunnerID))
}

// ciEvent is the payload of alerts.ci_failed / alerts.ci_passed.
type ciEvent struct {
	ProjectID   string `json:"projectId"`
	Repository  string `json:"repository"` // owner/name
	Branch      string `json:"branch"`
	PullRequest int    `json:"pullRequest"` // 0: a run on the branch itself
	HeadSHA     string `json:"headSha"`
	Conclusion  string `json:"conclusion"`
}

func (e ciEvent) valid() bool {
	return e.ProjectID != "" && e.Repository != "" && (e.PullRequest > 0 || e.Branch != "")
}

// key groups CI failures per repository and PR, or per repository and branch for a run outside a PR.
func (e ciEvent) key() string {
	if e.PullRequest > 0 {
		return "ci/" + e.Repository + "/pr/" + strconv.Itoa(e.PullRequest)
	}
	return "ci/" + e.Repository + "/branch/" + e.Branch
}

func (e ciEvent) subject() string {
	if e.PullRequest > 0 {
		return e.Repository + "#" + strconv.Itoa(e.PullRequest)
	}
	return e.Repository + "@" + e.Branch
}

// CIFailed handles alerts.ci_failed: a project alert (Alert First: nothing else happens, no task is created).
func (h Handlers) CIFailed(ctx context.Context, d messaging.Delivery) error {
	var p ciEvent
	if err := decode(d, &p); err != nil {
		return err
	}
	if !p.valid() {
		return messaging.Permanent(errors.New("ci_failed: no project, repository or ref"))
	}
	det := map[string]string{"repository": clip(p.Repository), "branch": clip(p.Branch), "headSha": clip(p.HeadSHA),
		"conclusion": clip(p.Conclusion)}
	if p.PullRequest > 0 {
		det["pullRequest"] = strconv.Itoa(p.PullRequest)
	}
	return permanent(h.Svc.Raise(ctx, d.Key, domain.Occurrence{ProjectID: p.ProjectID, Kind: domain.KindCIFailed,
		Severity: domain.SeverityWarning, DedupKey: clip(p.key()), Subject: clip(p.subject()), Details: det}))
}

// CIPassed handles alerts.ci_passed: CI is green again on that branch or PR.
func (h Handlers) CIPassed(ctx context.Context, d messaging.Delivery) error {
	var p ciEvent
	if err := decode(d, &p); err != nil {
		return err
	}
	if !p.valid() {
		return messaging.Permanent(errors.New("ci_passed: no project, repository or ref"))
	}
	return h.Svc.ResolveKey(ctx, clip(p.key()))
}

// CircuitDedupKey groups an integration adapter's circuit alerts until it works again.
func CircuitDedupKey(adapter string) string { return "integration/" + adapter + "/circuit" }

// CircuitOpen handles alerts.integration_circuit_open {adapter, failures}: a platform alert.
func (h Handlers) CircuitOpen(ctx context.Context, d messaging.Delivery) error {
	var p struct {
		Adapter  string `json:"adapter"`
		Failures int    `json:"failures"`
	}
	if err := decode(d, &p); err != nil {
		return err
	}
	if p.Adapter == "" {
		return messaging.Permanent(errors.New("integration_circuit_open: no adapter"))
	}
	return permanent(h.Svc.Raise(ctx, d.Key, domain.Occurrence{Kind: domain.KindIntegrationCircuitOpen,
		Severity: domain.SeverityWarning, DedupKey: CircuitDedupKey(p.Adapter), Subject: p.Adapter,
		Details: map[string]string{"adapter": p.Adapter, "failures": strconv.Itoa(p.Failures)}}))
}

// CircuitClosed handles alerts.integration_recovered {adapter}.
func (h Handlers) CircuitClosed(ctx context.Context, d messaging.Delivery) error {
	var p struct {
		Adapter string `json:"adapter"`
	}
	if err := decode(d, &p); err != nil {
		return err
	}
	if p.Adapter == "" {
		return messaging.Permanent(errors.New("integration_recovered: no adapter"))
	}
	return h.Svc.ResolveKey(ctx, CircuitDedupKey(p.Adapter))
}

// TaskDedupKey groups a task's BLOCKED alerts until it leaves BLOCKED.
func TaskDedupKey(taskID string) string { return "task/" + taskID + "/blocked" }

// TaskBlocked handles alerts.task_blocked {projectId, taskId, reason}: a project alert.
func (h Handlers) TaskBlocked(ctx context.Context, d messaging.Delivery) error {
	var p struct {
		ProjectID string `json:"projectId"`
		TaskID    string `json:"taskId"`
		Reason    string `json:"reason"`
	}
	if err := decode(d, &p); err != nil {
		return err
	}
	if p.ProjectID == "" || p.TaskID == "" {
		return messaging.Permanent(errors.New("task_blocked: no project or task"))
	}
	return permanent(h.Svc.Raise(ctx, d.Key, domain.Occurrence{ProjectID: p.ProjectID, Kind: domain.KindTaskBlocked,
		Severity: domain.SeverityWarning, DedupKey: TaskDedupKey(p.TaskID), Subject: p.TaskID,
		Details: map[string]string{"taskId": p.TaskID, "reason": clip(p.Reason)}}))
}

// TaskUnblocked handles alerts.task_unblocked {taskId}: the task left BLOCKED (resumed, failed or cancelled).
func (h Handlers) TaskUnblocked(ctx context.Context, d messaging.Delivery) error {
	var p struct {
		TaskID string `json:"taskId"`
	}
	if err := decode(d, &p); err != nil {
		return err
	}
	if p.TaskID == "" {
		return messaging.Permanent(errors.New("task_unblocked: no taskId"))
	}
	return h.Svc.ResolveKey(ctx, TaskDedupKey(p.TaskID))
}

// YouTrackWriteDedupKey groups a task's failed YouTrack write-backs until one of its writes is published (KIN-107).
func YouTrackWriteDedupKey(taskID string) string { return "youtrack/task/" + taskID + "/write" }

// YouTrackWriteFailed handles alerts.youtrack_write_failed {projectId, taskId, issue, kind, code}: a project alert
// naming the issue and why the write was given up.
func (h Handlers) YouTrackWriteFailed(ctx context.Context, d messaging.Delivery) error {
	var p struct {
		ProjectID string `json:"projectId"`
		TaskID    string `json:"taskId"`
		Issue     string `json:"issue"`
		Kind      string `json:"kind"`
		Code      string `json:"code"`
	}
	if err := decode(d, &p); err != nil {
		return err
	}
	if p.ProjectID == "" || p.TaskID == "" {
		return messaging.Permanent(errors.New("youtrack_write_failed: no project or task"))
	}
	subject := p.Issue
	if subject == "" {
		subject = p.TaskID
	}
	return permanent(h.Svc.Raise(ctx, d.Key, domain.Occurrence{ProjectID: p.ProjectID, Kind: domain.KindYouTrackWriteFailed,
		Severity: domain.SeverityWarning, DedupKey: clip(YouTrackWriteDedupKey(p.TaskID)), Subject: clip(subject),
		Details: map[string]string{"taskId": clip(p.TaskID), "issue": clip(p.Issue), "write": clip(p.Kind),
			"code": clip(p.Code)}}))
}

// YouTrackWritePublished handles alerts.youtrack_write_published {taskId}: a later write of the task was published.
func (h Handlers) YouTrackWritePublished(ctx context.Context, d messaging.Delivery) error {
	var p struct {
		TaskID string `json:"taskId"`
	}
	if err := decode(d, &p); err != nil {
		return err
	}
	if p.TaskID == "" {
		return messaging.Permanent(errors.New("youtrack_write_published: no taskId"))
	}
	return h.Svc.ResolveKey(ctx, clip(YouTrackWriteDedupKey(p.TaskID)))
}

// CLIDedupKey groups a runner's CLI hold alerts until it works again or the Owner marks it ready (KIN-83).
func CLIDedupKey(runnerID, agent string) string { return "cli/" + runnerID + "/" + agent }

// CLIHeld handles alerts.cli_held {runnerId, agent, cause, strikes, escalated, parked, until, at}: a platform alert
// naming the runner and the CLI; escalated (EscalateAfter holds of the same cause in a row) it is critical and
// notifies again, and a parked hold (no more automatic retries) notifies once more (KIN-88). at is when routing
// decided the hold.
func (h Handlers) CLIHeld(ctx context.Context, d messaging.Delivery) error {
	var p struct {
		RunnerID  string `json:"runnerId"`
		Agent     string `json:"agent"`
		Cause     string `json:"cause"`
		Strikes   int    `json:"strikes"`
		Escalated bool   `json:"escalated"`
		Parked    bool   `json:"parked"`
		Until     string `json:"until"`
		At        string `json:"at"`
	}
	if err := decode(d, &p); err != nil {
		return err
	}
	if p.RunnerID == "" || p.Agent == "" {
		return messaging.Permanent(errors.New("cli_held: no runnerId or agent"))
	}
	sev := domain.SeverityWarning
	if p.Escalated {
		sev = domain.SeverityCritical
	}
	return permanent(h.Svc.Raise(ctx, d.Key, domain.Occurrence{Kind: domain.KindCLIHeld, Severity: sev,
		ObservedAt: eventTime(p.At), Notify: p.Parked,
		DedupKey: CLIDedupKey(clip(p.RunnerID), clip(p.Agent)), Subject: clip(p.Agent + " @ " + p.RunnerID),
		Details: map[string]string{"runnerId": clip(p.RunnerID), "agent": clip(p.Agent), "cause": clip(p.Cause),
			"strikes": strconv.Itoa(p.Strikes), "parked": strconv.FormatBool(p.Parked), "until": clip(p.Until)}}))
}

// CLIReady handles alerts.cli_ready {runnerId, agent, at}: the CLI worked again or the Owner marked it ready. A
// cli_ready observed before the alert's last cli_held (outbox deliveries of different keys may reorder) leaves it
// active (KIN-88).
func (h Handlers) CLIReady(ctx context.Context, d messaging.Delivery) error {
	var p struct {
		RunnerID string `json:"runnerId"`
		Agent    string `json:"agent"`
		At       string `json:"at"`
	}
	if err := decode(d, &p); err != nil {
		return err
	}
	if p.RunnerID == "" || p.Agent == "" {
		return messaging.Permanent(errors.New("cli_ready: no runnerId or agent"))
	}
	return h.Svc.ResolveKeyObservedAt(ctx, CLIDedupKey(clip(p.RunnerID), clip(p.Agent)), eventTime(p.At))
}

// CLIUsageDedupKey groups the usage alert of one window period of a runner's CLI (KIN-142): level "full" is
// cli_usage_limit_hit, "high" the optional notice; resetsAt is the window's reset (RFC 3339).
func CLIUsageDedupKey(level, runnerID, cli, window, resetsAt string) string {
	prefix := "cli-usage"
	if level == "high" {
		prefix = "cli-usage-high"
	}
	var unix string
	if t, err := time.Parse(time.RFC3339, resetsAt); err == nil {
		unix = strconv.FormatInt(t.Unix(), 10)
	}
	return clip(prefix + "/" + runnerID + "/" + cli + "/" + window + "/" + unix)
}

type cliUsagePayload struct {
	RunnerID    string  `json:"runnerId"`
	CLI         string  `json:"cli"`
	Window      string  `json:"window"`
	Level       string  `json:"level"`
	ResetsAt    string  `json:"resetsAt"`
	UsedPercent float64 `json:"usedPercent"`
	At          string  `json:"at"`
}

func decodeCLIUsage(d messaging.Delivery) (cliUsagePayload, error) {
	var p cliUsagePayload
	if err := decode(d, &p); err != nil {
		return p, err
	}
	if p.RunnerID == "" || p.CLI == "" || p.Window == "" || (p.Level != "full" && p.Level != "high") {
		return p, messaging.Permanent(fmt.Errorf("%s: incomplete usage event", d.Topic))
	}
	if _, err := time.Parse(time.RFC3339, p.ResetsAt); err != nil {
		return p, messaging.Permanent(fmt.Errorf("%s: bad resetsAt", d.Topic))
	}
	return p, nil
}

// CLIUsageLimitHit handles alerts.cli_usage_limit_hit and alerts.cli_usage_high {runnerId, cli, window, level,
// resetsAt, usedPercent, at} (KIN-142): a platform alert per window period (warning when used up; info for the
// optional ≥90% notice), notifying the Owners; it resolves itself after the window resets.
func (h Handlers) CLIUsageLimitHit(ctx context.Context, d messaging.Delivery) error {
	p, err := decodeCLIUsage(d)
	if err != nil {
		return err
	}
	kind, sev := domain.KindCLIUsageLimitHit, domain.SeverityWarning
	if p.Level == "high" {
		kind, sev = domain.KindCLIUsageHigh, domain.SeverityInfo
	}
	return permanent(h.Svc.Raise(ctx, d.Key, domain.Occurrence{Kind: kind, Severity: sev, ObservedAt: eventTime(p.At),
		DedupKey: CLIUsageDedupKey(p.Level, clip(p.RunnerID), clip(p.CLI), clip(p.Window), p.ResetsAt),
		Subject:  clip(p.CLI + " @ " + p.RunnerID),
		Details: map[string]string{"runnerId": clip(p.RunnerID), "cli": clip(p.CLI), "window": clip(p.Window),
			"resetsAt": clip(p.ResetsAt), "usedPercent": strconv.FormatFloat(p.UsedPercent, 'f', 0, 64)}}))
}

// CLIUsageReset handles alerts.cli_usage_reset (same payload): the window reset or a fresh snapshot no longer shows
// it, so its alert resolves.
func (h Handlers) CLIUsageReset(ctx context.Context, d messaging.Delivery) error {
	p, err := decodeCLIUsage(d)
	if err != nil {
		return err
	}
	return h.Svc.ResolveKeyObservedAt(ctx, CLIUsageDedupKey(p.Level, clip(p.RunnerID), clip(p.CLI), clip(p.Window), p.ResetsAt),
		eventTime(p.At))
}

// eventTime parses an event's RFC 3339 time; a missing or malformed one is zero (unknown: the event applies as
// before KIN-88).
func eventTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}
	}
	return t
}

// clip bounds a free-form value from a monitor to what an alert stores (domain.Occurrence rejects longer values).
func clip(s string) string {
	const maxBytes = 200
	s = strings.ToValidUTF8(s, "")
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	for len(s) > maxBytes {
		_, size := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-size]
	}
	return s
}

// OwnerRecoveredDedupKey identifies one Owner recovery: each recovery is its own alert.
func OwnerRecoveredDedupKey(recoveryID string) string { return "owner-recovered/" + recoveryID }

// OwnerRecovered handles alerts.owner_recovered {userId, login, recoveryId, at} (KIN-149): a critical platform
// alert, sent to the Owners over Telegram when linked. It is closed by a person, never by a monitor.
func (h Handlers) OwnerRecovered(ctx context.Context, d messaging.Delivery) error {
	var p struct {
		UserID     string `json:"userId"`
		Login      string `json:"login"`
		RecoveryID string `json:"recoveryId"`
	}
	if err := decode(d, &p); err != nil {
		return err
	}
	if p.UserID == "" || p.RecoveryID == "" {
		return messaging.Permanent(errors.New("owner_recovered: no userId or recoveryId"))
	}
	return permanent(h.Svc.Raise(ctx, d.Key, domain.Occurrence{Kind: domain.KindOwnerRecovered,
		Severity: domain.SeverityCritical, DedupKey: OwnerRecoveredDedupKey(p.RecoveryID), Subject: p.Login,
		Details: map[string]string{"userId": p.UserID, "login": p.Login}}))
}

// TerminalOpenedDedupKey identifies one terminal session: each opening is its own alert.
func TerminalOpenedDedupKey(sessionID string) string { return "terminal-opened/" + sessionID }

// TerminalOpened handles alerts.runner_terminal_opened {runnerId, terminalSession, userId, login} (KIN-139): an info
// platform alert, sent to the Owners over Telegram — "Terminal opened on <runner> by <user>".
func (h Handlers) TerminalOpened(ctx context.Context, d messaging.Delivery) error {
	var p struct {
		RunnerID  string `json:"runnerId"`
		SessionID string `json:"terminalSession"`
		UserID    string `json:"userId"`
		Login     string `json:"login"`
	}
	if err := decode(d, &p); err != nil {
		return err
	}
	if p.RunnerID == "" || p.SessionID == "" {
		return messaging.Permanent(errors.New("runner_terminal_opened: no runnerId or terminalSession"))
	}
	return permanent(h.Svc.Raise(ctx, d.Key, domain.Occurrence{Kind: domain.KindTerminalOpened,
		Severity: domain.SeverityInfo, DedupKey: TerminalOpenedDedupKey(p.SessionID), Subject: p.RunnerID,
		Details: map[string]string{"runnerId": p.RunnerID, "terminalSession": p.SessionID, "userId": p.UserID, "login": p.Login}}))
}

// PasskeyCloneDedupKey identifies one suspected cloned passkey (it is blocked after the first, so one alert each).
func PasskeyCloneDedupKey(passkeyID string) string { return "passkey-clone/" + passkeyID }

// PasskeyCloneSuspected handles alerts.passkey_clone_suspected {userId, login, passkeyId, name, at} (KIN-150): a
// critical platform alert for the Owners. It is closed by a person, never by a monitor.
func (h Handlers) PasskeyCloneSuspected(ctx context.Context, d messaging.Delivery) error {
	var p struct {
		UserID    string `json:"userId"`
		Login     string `json:"login"`
		PasskeyID string `json:"passkeyId"`
		Name      string `json:"name"`
	}
	if err := decode(d, &p); err != nil {
		return err
	}
	if p.UserID == "" || p.PasskeyID == "" {
		return messaging.Permanent(errors.New("passkey_clone_suspected: no userId or passkeyId"))
	}
	return permanent(h.Svc.Raise(ctx, d.Key, domain.Occurrence{Kind: domain.KindPasskeyCloneSuspected,
		Severity: domain.SeverityCritical, DedupKey: PasskeyCloneDedupKey(p.PasskeyID), Subject: p.Login,
		Details: map[string]string{"userId": p.UserID, "login": p.Login, "passkeyId": p.PasskeyID, "name": p.Name}}))
}

// ghrunnerKinds maps the kind of alerts.ghrunner_raised onto the alert kind (KIN-214).
var ghrunnerKinds = map[string]domain.Kind{"suspended": domain.KindGHRunnerSuspended, "problem": domain.KindGHRunnerProblem}

// validGHRunnerKey: the ghrunners context's dedup keys, ghrunner.<kind>:<runner id>:<reason>.
func validGHRunnerKey(key string) bool {
	return strings.HasPrefix(key, "ghrunner.") && len(key) <= domain.MaxDedupKeyBytes
}

// GHRunnerRaised handles alerts.ghrunner_raised {dedupKey, kind, runnerId, nodeId, name, repository, reason}: one
// alert per runner and reason (repeats are grouped), a platform alert for the Owner.
func (h Handlers) GHRunnerRaised(ctx context.Context, d messaging.Delivery) error {
	var p struct {
		DedupKey   string `json:"dedupKey"`
		Kind       string `json:"kind"`
		RunnerID   string `json:"runnerId"`
		NodeID     string `json:"nodeId"`
		Name       string `json:"name"`
		Repository string `json:"repository"`
		Reason     string `json:"reason"`
	}
	if err := decode(d, &p); err != nil {
		return err
	}
	kind, ok := ghrunnerKinds[p.Kind]
	if !ok || !validGHRunnerKey(p.DedupKey) || p.RunnerID == "" || p.Name == "" {
		return messaging.Permanent(errors.New("ghrunner_raised: bad kind, key or runner"))
	}
	return permanent(h.Svc.Raise(ctx, d.Key, domain.Occurrence{Kind: kind, Severity: domain.SeverityWarning,
		DedupKey: p.DedupKey, Subject: clip(p.Name), Details: map[string]string{"runnerId": clip(p.RunnerID),
			"nodeId": clip(p.NodeID), "repository": clip(p.Repository), "reason": clip(p.Reason)}}))
}

// GHRunnerCleared handles alerts.ghrunner_cleared {dedupKey}: the runner recovered, its alert resolves itself.
func (h Handlers) GHRunnerCleared(ctx context.Context, d messaging.Delivery) error {
	var p struct {
		DedupKey string `json:"dedupKey"`
	}
	if err := decode(d, &p); err != nil {
		return err
	}
	if !validGHRunnerKey(p.DedupKey) {
		return messaging.Permanent(errors.New("ghrunner_cleared: bad key"))
	}
	return h.Svc.ResolveKey(ctx, p.DedupKey)
}
