package httpapi

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"
)

// JSON-RPC and MCP error codes.
const (
	codeParse          = -32700
	codeInvalidRequest = -32600
	codeNoMethod       = -32601
	codeParams         = -32602
	codeInternal       = -32603
	codeHeaderMismatch = -32020
	codeVersion        = -32022
)

const (
	metaVersion      = "io.modelcontextprotocol/protocolVersion"
	metaCapabilities = "io.modelcontextprotocol/clientCapabilities"
	metaServerInfo   = "io.modelcontextprotocol/serverInfo"
)

// message is one JSON-RPC message from a client.
type message struct {
	ID     json.RawMessage // nil: a notification
	Method string          // "": a response
	Params params
}

type params struct {
	ProtocolVersion string                     `json:"protocolVersion"`
	Name            string                     `json:"name"`
	Arguments       json.RawMessage            `json:"arguments"`
	Meta            map[string]json.RawMessage `json:"_meta"`
}

// parseMessage reads exactly one JSON-RPC 2.0 message. Batches are not part of the protocol revisions served.
func parseMessage(body []byte) (message, int, error) {
	var m message
	if !utf8.Valid(body) || !json.Valid(body) {
		return m, codeParse, errors.New("parse error")
	}
	if b := bytes.TrimSpace(body); len(b) == 0 || b[0] != '{' {
		return m, codeInvalidRequest, errors.New("one JSON-RPC message per request")
	}
	var raw struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Method  string          `json:"method"`
		Params  json.RawMessage `json:"params"`
		Result  json.RawMessage `json:"result"`
		Error   json.RawMessage `json:"error"`
	}
	if err := json.Unmarshal(body, &raw); err != nil || raw.JSONRPC != "2.0" {
		return m, codeInvalidRequest, errors.New("not a JSON-RPC 2.0 message")
	}
	if raw.ID != nil {
		if len(raw.ID) > 200 || !strings.ContainsRune(`"-0123456789`, rune(raw.ID[0])) {
			return m, codeInvalidRequest, errors.New("id must be a string or a number")
		}
		m.ID = raw.ID
	}
	m.Method = raw.Method
	if m.Method == "" {
		if raw.Result == nil && raw.Error == nil {
			return m, codeInvalidRequest, errors.New("method is missing")
		}
		m.ID = nil // a client's response: nothing was asked, it is accepted and dropped
		return m, 0, nil
	}
	if raw.Params != nil && string(raw.Params) != "null" {
		if err := json.Unmarshal(raw.Params, &m.Params); err != nil {
			return m, codeParams, errors.New("invalid params")
		}
	}
	return m, 0, nil
}

// metaString is a string of params._meta.
func (p params) metaString(key string) string {
	var s string
	_ = json.Unmarshal(p.Meta[key], &s)
	return s
}

// headerValue decodes a mirrored header, which may be in the base64 form of the specification.
func headerValue(v string) (string, bool) {
	enc, ok := strings.CutPrefix(v, "=?base64?")
	if !ok {
		return v, true
	}
	if enc, ok = strings.CutSuffix(enc, "?="); !ok {
		return v, true
	}
	b, err := base64.StdEncoding.DecodeString(enc)
	return string(b), err == nil
}
