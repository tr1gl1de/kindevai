package domain

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"unicode/utf8"
)

// Tracker actions on the runner (KIN-478, KB KIN-A-29): the agent has no tracker token. To have an issue of its project
// closed, moved or commented it writes TrackerActionsFile at the top of its outbox (named in $TrackerActionsEnv);
// agent-exec takes it out of the artifacts into CollectedTrackerActions, and the runner sends it with the completed
// attempt's agent report once it passes the Control Plane's report-level bounds (CheckTrackerActions). The file is
// untrusted: it never chooses the task, project or repository — the Control Plane checks every action against the
// attempt as it knows it.

// Names of the file, in the outbox and in the collected directory, and the CLI's variable naming it.
const (
	TrackerActionsFile      = ".tracker-actions.json"
	CollectedTrackerActions = "tracker-actions.json"
	TrackerActionsEnv       = "KINDEV_TRACKER_ACTIONS"
)

// Bounds of the file; they mirror the Control Plane's (protocol.MaxTrackerActionsBytes, integrations' domain).
const (
	TrackerActionsVersion  = 1
	MaxTrackerActionsBytes = 16 << 10
	MaxTrackerActions      = 10
	MaxTrackerText         = 4 << 10
)

// Why a tracker actions file is not sent.
const (
	TrackerEmpty     = "empty"
	TrackerTooLarge  = "too_large"
	TrackerMalformed = "malformed"
	TrackerVersion   = "version"
	TrackerTooMany   = "too_many"
)

type trackerFile struct {
	Version *int              `json:"version"`
	Actions []json.RawMessage `json:"actions"`
}

// CheckTrackerActions returns the file as it is sent (compact JSON, HTML-escaped like encoding/json writes it, so its
// size on the wire is the size checked), or the reason it is ignored: the bounds the Control Plane refuses a whole
// report for (size, UTF-8, strict JSON without unknown fields or trailing data, version, number of actions). The
// actions themselves are checked one by one by the Control Plane, which records why it refuses any of them.
func CheckTrackerActions(raw []byte) (json.RawMessage, string) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, TrackerEmpty
	}
	if len(raw) > MaxTrackerActionsBytes { // the file itself, as the escaped form below
		return nil, TrackerTooLarge
	}
	var f trackerFile
	if !utf8.Valid(raw) || strictJSON(raw, &f) != nil {
		return nil, TrackerMalformed
	}
	if f.Version == nil || *f.Version != TrackerActionsVersion {
		return nil, TrackerVersion
	}
	if len(f.Actions) > MaxTrackerActions {
		return nil, TrackerTooMany
	}
	var compact, out bytes.Buffer
	if err := json.Compact(&compact, raw); err != nil {
		return nil, TrackerMalformed
	}
	json.HTMLEscape(&out, compact.Bytes())
	if out.Len() > MaxTrackerActionsBytes {
		return nil, TrackerTooLarge
	}
	return out.Bytes(), ""
}

// strictJSON decodes exactly one JSON value into v: unknown fields and trailing data are errors.
func strictJSON(raw []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	var extra json.RawMessage
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return errors.New("trailing data")
	}
	return nil
}

// TrackerActionsPrompt tells the CLI how to ask for tracker actions (the file's path is path).
func TrackerActionsPrompt(path string) string {
	return fmt.Sprintf("\n## Tracker actions\nYou have no access to the issue tracker. To have an issue of this project "+
		"closed, moved to another stage or commented, write $%s (%s) as one JSON object:\n"+
		"{\"version\":1,\"actions\":[{\"kind\":\"close\",\"issue\":\"KIN-7\",\"commit\":\"<full commit SHA>\",\"text\":\"what you verified\"}]}\n"+
		"- kind is close, stage (with \"stage\": the state's name) or comment (with \"text\").\n"+
		"- close and stage need \"commit\": the full SHA of a commit of this repository that is or will be on its "+
		"integration branch (the action waits until it is merged). An issue other than this task's own needs a commit "+
		"whose message names the issue (e.g. \"KIN-7: …\"), comments included.\n"+
		"- At most %d actions, %d KiB in all, text at most %d KiB of plain text; no other fields. A file that breaks "+
		"these rules is ignored as a whole. The platform checks every action and may refuse it; write the file only "+
		"for actions you mean.\n", TrackerActionsEnv, path, MaxTrackerActions, MaxTrackerActionsBytes>>10, MaxTrackerText>>10)
}

// MaskTrackerActions applies mask to every string of a checked file (object keys and values, decoded, so a secret
// written with JSON escapes is masked too, and masking cannot break the JSON around it), re-encodes it and checks it
// again (a mask may change its size).
func MaskTrackerActions(raw []byte, mask func(string) string) (json.RawMessage, string) {
	b, ok := maskJSON(raw, mask)
	if !ok {
		return nil, TrackerMalformed
	}
	return CheckTrackerActions(b)
}

// maskJSON decodes raw, applies mask to every string (object keys and values) and encodes it again.
func maskJSON(raw []byte, mask func(string) string) ([]byte, bool) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, false
	}
	b, err := json.Marshal(maskStrings(v, mask))
	return b, err == nil
}

func maskStrings(v any, mask func(string) string) any {
	switch t := v.(type) {
	case string:
		return mask(t)
	case []any:
		for i, e := range t {
			t[i] = maskStrings(e, mask)
		}
		return t
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, e := range t {
			out[mask(k)] = maskStrings(e, mask)
		}
		return out
	}
	return v
}
