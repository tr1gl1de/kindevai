package controlplane

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/connection/domain"
)

// attachmentTimeout bounds one attachment download.
const attachmentTimeout = 15 * time.Minute

// ErrAttachmentRefused: the Control Plane refused the download (token expired, attempt no longer current, gone).
var ErrAttachmentRefused = errors.New("the Control Plane refused the attachment download")

// DownloadAttachment streams attachment id into w (at most max bytes) with its download token (KIN-124): the same
// verified TLS, no proxy and no redirects as every Control Plane call, so the token goes nowhere else.
func (c *Client) DownloadAttachment(ctx context.Context, server domain.ServerURL, id, token string, w io.Writer, max int64) error {
	ctx, cancel := context.WithTimeout(ctx, attachmentTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.Endpoint(protocol.AttachmentPath+url.PathEscape(id)), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	hc := c.http(server)
	hc.Timeout = 0 // bounded by ctx: a large file over a slow link
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("downloading attachment: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%w (HTTP %d)", ErrAttachmentRefused, resp.StatusCode)
	}
	n, err := io.Copy(w, io.LimitReader(resp.Body, max+1))
	switch {
	case err != nil:
		return fmt.Errorf("downloading attachment: %w", err)
	case n > max:
		return fmt.Errorf("attachment larger than %d bytes", max)
	}
	return nil
}
