package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/runners/terminal/domain"
)

// Audit kinds: one line when a session opens and one when it ends (KB KIN-A-29 §3).
const (
	KindTerminalOpened = "runner.terminal_opened"
	KindTerminalClosed = "runner.terminal_closed"
)

// TopicTerminalOpened is the Alert Center's outbox topic for "Terminal opened on <runner> by <user>" (info alert,
// sent to the Owners over Telegram).
const (
	AdapterAlerts       = "alerts"
	TopicTerminalOpened = "alerts.runner_terminal_opened"
)

// TerminalOpenedEvent is the payload of TopicTerminalOpened.
type TerminalOpenedEvent struct {
	RunnerID  string `json:"runnerId"`
	SessionID string `json:"terminalSession"`
	UserID    string `json:"userId"`
	Login     string `json:"login"`
	At        string `json:"at"`
}

// Transactor runs fn in one transaction (db.Transactor).
type Transactor interface {
	InTx(ctx context.Context, fn func(ctx context.Context) error) error
}

// Outbox queues the alert (messaging.Outbox).
type Outbox interface {
	Enqueue(ctx context.Context, m messaging.Message) error
}

// AuditEvents records sessions in the audit log and raises the open alert, atomically.
type AuditEvents struct {
	Tx     Transactor
	Audit  *auditapp.Service
	Outbox Outbox
}

func subject(runnerID string) string { return "runner:" + runnerID }

// Opened records runner.terminal_opened and queues the alert.
func (e AuditEvents) Opened(ctx context.Context, s domain.Session, recording bool) error {
	return e.Tx.InTx(ctx, func(ctx context.Context) error {
		if err := e.Audit.Record(ctx, auditapp.Entry{Actor: auditapp.User(s.UserID, s.Login), Kind: KindTerminalOpened,
			Subject: subject(s.RunnerID), Details: map[string]string{"runnerId": s.RunnerID, "terminalSession": s.ID,
				"ip": s.ClientIP, "recording": strconv.FormatBool(recording)}}); err != nil {
			return err
		}
		b, err := json.Marshal(TerminalOpenedEvent{RunnerID: s.RunnerID, SessionID: s.ID, UserID: s.UserID,
			Login: s.Login, At: s.OpenedAt.UTC().Format(time.RFC3339)})
		if err != nil {
			return err
		}
		if err := e.Outbox.Enqueue(ctx, messaging.Message{Adapter: AdapterAlerts, Topic: TopicTerminalOpened,
			Key: "terminal-opened/" + s.ID, Payload: b}); err != nil {
			return fmt.Errorf("queueing the terminal alert: %w", err)
		}
		return nil
	})
}

// Closed records runner.terminal_closed with the session's duration, traffic and close reason.
func (e AuditEvents) Closed(ctx context.Context, s domain.Session, reason string, code int, at time.Time) error {
	d := map[string]string{"runnerId": s.RunnerID, "terminalSession": s.ID, "ip": s.ClientIP, "reason": reason,
		"durationSeconds": strconv.FormatInt(int64(at.Sub(s.OpenedAt).Round(time.Second)/time.Second), 10),
		"bytesIn":         strconv.FormatInt(s.BytesIn, 10), "bytesOut": strconv.FormatInt(s.BytesOut, 10)}
	if code >= 0 {
		d["code"] = strconv.Itoa(code)
	}
	return e.Tx.InTx(ctx, func(ctx context.Context) error {
		return e.Audit.Record(ctx, auditapp.Entry{Actor: auditapp.User(s.UserID, s.Login), Kind: KindTerminalClosed,
			Subject: subject(s.RunnerID), Details: d})
	})
}
