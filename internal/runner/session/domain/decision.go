package domain

import (
	"bytes"
	"encoding/json"
	"fmt"
	"unicode/utf8"
)

// Decision requests on the runner (KIN-480, KB KIN-A-13): when the agent needs the owner to confirm an action or to
// choose between options, it writes DecisionRequestFile at the top of its outbox (named in $DecisionRequestEnv) and
// ends its run. agent-exec takes it out of the artifacts into CollectedDecisionRequest, and the runner sends it with
// the completed attempt's agent report once it passes the Control Plane's report-level bounds (CheckDecisionRequest).
// The file is untrusted: it never chooses the task, step or session — the Control Plane pauses the step it knows,
// checks the question and options and accepts only an answer that is one of them.

// Names of the file, in the outbox and in the collected directory, and the CLI's variable naming it.
const (
	DecisionRequestFile      = ".decision-request.json"
	CollectedDecisionRequest = "decision-request.json"
	DecisionRequestEnv       = "KINDEV_DECISION_REQUEST"
)

// Bounds of the file; they mirror the Control Plane's (protocol.MaxDecisionBytes, the workflow domain).
const (
	DecisionRequestVersion = 1
	MaxDecisionBytes       = 8 << 10
)

// Why a decision request file is not sent.
const (
	DecisionEmpty     = "empty"
	DecisionTooLarge  = "too_large"
	DecisionMalformed = "malformed"
	DecisionVersion   = "version"
)

type decisionFile struct {
	Version     *int              `json:"version"`
	Kind        json.RawMessage   `json:"kind"`
	Question    json.RawMessage   `json:"question"`
	Options     []json.RawMessage `json:"options"`
	Recommended json.RawMessage   `json:"recommended"`
}

// CheckDecisionRequest returns the file as it is sent (compact JSON, HTML-escaped like encoding/json writes it, so its
// size on the wire is the size checked), or the reason it is ignored: size, UTF-8, strict JSON without unknown fields
// or trailing data, version. The question and options are checked by the Control Plane, which fails the attempt with
// the reason when they are not acceptable.
func CheckDecisionRequest(raw []byte) (json.RawMessage, string) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, DecisionEmpty
	}
	if len(raw) > MaxDecisionBytes {
		return nil, DecisionTooLarge
	}
	var f decisionFile
	if !utf8.Valid(raw) || strictJSON(raw, &f) != nil {
		return nil, DecisionMalformed
	}
	if f.Version == nil || *f.Version != DecisionRequestVersion {
		return nil, DecisionVersion
	}
	var compact, out bytes.Buffer
	if err := json.Compact(&compact, raw); err != nil {
		return nil, DecisionMalformed
	}
	json.HTMLEscape(&out, compact.Bytes())
	if out.Len() > MaxDecisionBytes {
		return nil, DecisionTooLarge
	}
	return out.Bytes(), ""
}

// MaskDecisionRequest applies mask to every string of a checked file (decoded, so a secret written with JSON escapes is
// masked too), re-encodes it and checks it again (a mask may change its size).
func MaskDecisionRequest(raw []byte, mask func(string) string) (json.RawMessage, string) {
	b, ok := maskJSON(raw, mask)
	if !ok {
		return nil, DecisionMalformed
	}
	return CheckDecisionRequest(b)
}

// DecisionPrompt tells the CLI how to ask the owner for a decision (the file's path is path).
func DecisionPrompt(path string) string {
	return fmt.Sprintf("\n## Asking the owner for a decision\nWork on your own. Only when you cannot go on without the "+
		"owner (an action that needs their confirmation, or a choice between options of the plan), write $%s (%s) as "+
		"one JSON object and then stop: end your run with a short summary of where you are. The run pauses with your "+
		"session saved; once the owner answered, it is resumed with the answer.\n"+
		"{\"version\":1,\"kind\":\"choice\",\"question\":\"…\",\"options\":[{\"id\":\"a\",\"label\":\"…\",\"detail\":\"…\"},"+
		"{\"id\":\"b\",\"label\":\"…\"}],\"recommended\":\"a\"}\n"+
		"- kind is choice (2 to 6 options; id: lowercase letters, digits, - or _, at most 32) or confirm (no options: "+
		"the owner confirms or denies). recommended (optional) is the option id, or confirm/deny, you suggest.\n"+
		"- plain text only (no markup, no control characters): question at most 2000 characters, label 200, detail "+
		"1000; %d KiB in all; no other fields. One request per run; a file that breaks these rules fails the run.\n",
		DecisionRequestEnv, path, MaxDecisionBytes>>10)
}
