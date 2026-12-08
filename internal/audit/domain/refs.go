package domain

import (
	"slices"
	"strings"
)

// RefType is a kind of object an event refers to that the audit view can name (KIN-204).
type RefType string

const (
	RefRunner   RefType = "runner"
	RefTask     RefType = "task"
	RefApproval RefType = "approval"
)

// refDetails are the detail keys whose value is the id of a nameable object.
var refDetails = map[string]RefType{"runnerId": RefRunner, "taskId": RefTask, "approvalId": RefApproval}

// RefKey is how a reference is written in a subject and keyed in the view's names: "<type>:<id>".
func RefKey(t RefType, id string) string { return string(t) + ":" + id }

// Refs lists, per type and sorted without repeats, the runners, tasks and approvals the events refer to: a runner
// actor, a "<type>:<id>" subject and the runnerId/taskId/approvalId details. Other objects are not named.
func Refs(events []Event) map[RefType][]string {
	out := map[RefType][]string{}
	add := func(t RefType, id string) {
		if id != "" {
			out[t] = append(out[t], id)
		}
	}
	for _, e := range events {
		if e.Actor.Type == ActorRunner {
			add(RefRunner, e.Actor.ID)
		}
		if typ, id, ok := strings.Cut(e.Subject, ":"); ok {
			switch t := RefType(typ); t {
			case RefRunner, RefTask, RefApproval:
				add(t, id)
			}
		}
		for k, v := range e.Details {
			if t, ok := refDetails[k]; ok {
				add(t, v)
			}
		}
	}
	for t, ids := range out {
		slices.Sort(ids)
		out[t] = slices.Compact(ids)
	}
	return out
}
