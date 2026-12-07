package controlplane

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/connection/domain"
)

// outputTimeout bounds one artifact upload (50 MiB over a slow link); continueTimeout is how long the runner waits
// for the Control Plane's "100 Continue" before it sends the body anyway.
const (
	outputTimeout   = 15 * time.Minute
	continueTimeout = 10 * time.Second
)

// OutputRefusedError is a refused upload: the HTTP status and the Control Plane's code (KB KIN-A-29).
type OutputRefusedError struct {
	Status int
	Code   string
}

func (e *OutputRefusedError) Error() string {
	return fmt.Sprintf("the Control Plane refused the artifact (HTTP %d %s)", e.Status, e.Code)
}

// UploadOutput POSTs one agent artifact of size bytes to protocol.OutputsPath with the attempt's upload token
// (KIN-132): the same verified TLS, no proxy and no redirects as every Control Plane call. The request asks for
// "100 Continue", so a refusal the Control Plane decides before reading (token, manifest, size, attempt) is read
// as such and the body is never sent (KIN-131 follow-up). A refusal is an *OutputRefusedError; anything else is a
// network failure.
func (c *Client) UploadOutput(ctx context.Context, server domain.ServerURL, token, name, sha256 string, size int64,
	body io.Reader) (protocol.OutputStored, error) {
	ctx, cancel := context.WithTimeout(ctx, outputTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, server.Endpoint(protocol.OutputsPath), io.NopCloser(body))
	if err != nil {
		return protocol.OutputStored{}, err
	}
	req.ContentLength = size
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Expect", "100-continue")
	req.Header.Set(protocol.OutputNameHeader, url.QueryEscape(name))
	req.Header.Set(protocol.OutputSHA256Header, sha256)
	hc := c.http(server)
	hc.Timeout = 0                  // bounded by ctx
	defer hc.CloseIdleConnections() // a client per upload: its connections go with it
	if tr, ok := hc.Transport.(*http.Transport); ok {
		tr.ExpectContinueTimeout = continueTimeout
	}
	resp, err := hc.Do(req)
	if err != nil {
		return protocol.OutputStored{}, fmt.Errorf("uploading the artifact: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != http.StatusCreated {
		var r protocol.OutputRefused
		_ = json.Unmarshal(b, &r) // httpx errors share the "error" field
		return protocol.OutputStored{}, &OutputRefusedError{Status: resp.StatusCode, Code: r.Error}
	}
	var out protocol.OutputStored
	if err := json.Unmarshal(b, &out); err != nil {
		return protocol.OutputStored{}, fmt.Errorf("reading the stored artifact: %w", err)
	}
	return out, nil
}
