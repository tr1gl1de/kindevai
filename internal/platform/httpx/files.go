package httpx

import (
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"time"
)

// User file transfers (plan chat attachments KIN-123, card attachments KIN-250): one streamed multipart upload,
// and downloads of untrusted files that never run as a page of this origin.

// Timeouts of one transfer: a 20 MiB file over a slow mobile link takes minutes (the server's own read and write
// timeouts are for JSON requests).
const (
	UploadTimeout   = 15 * time.Minute
	DownloadTimeout = 15 * time.Minute
	// uploadIdle is the longest an upload may send nothing: a stalled client frees its upload slot.
	uploadIdle     = time.Minute
	multipartSlack = 64 << 10 // multipart headers and boundaries around the file
)

var (
	// ErrNotMultipart: the request is not multipart/form-data.
	ErrNotMultipart = errors.New("not a multipart request")
	// ErrFileRequired: the first part is not a file named "file".
	ErrFileRequired = errors.New("file part required")
)

// FilePart returns the upload's file part (the first part, form name "file"), streamed: the body is bounded to
// maxFile plus the multipart overhead (reading past it fails with *http.MaxBytesError), the whole upload to
// UploadTimeout and each read to a minute without data. Nothing is parsed into memory or temp files.
func FilePart(w http.ResponseWriter, r *http.Request, maxFile int64) (*multipart.Part, error) {
	rc := http.NewResponseController(w)
	end := time.Now().Add(UploadTimeout)
	_ = rc.SetWriteDeadline(end) // not every writer supports deadlines (tests); the server's defaults stay then
	r.Body = http.MaxBytesReader(w, &idleReader{r: r.Body, rc: rc, end: end}, maxFile+multipartSlack)
	mr, err := r.MultipartReader()
	if err != nil {
		return nil, ErrNotMultipart
	}
	part, err := mr.NextPart()
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return nil, err
		}
		return nil, ErrFileRequired
	}
	if part.FormName() != "file" || part.FileName() == "" {
		_ = part.Close()
		return nil, ErrFileRequired
	}
	return part, nil
}

// idleReader moves the connection's read deadline before every read: at most uploadIdle without data, never past
// end (the whole upload's bound).
type idleReader struct {
	r   io.ReadCloser
	rc  *http.ResponseController
	end time.Time
}

func (i *idleReader) Read(p []byte) (int, error) {
	at := time.Now().Add(uploadIdle)
	if at.After(i.end) {
		at = i.end
	}
	_ = i.rc.SetReadDeadline(at)
	return i.r.Read(p)
}

func (i *idleReader) Close() error { return i.r.Close() }

// UntrustedFile describes a stored user file being downloaded.
type UntrustedFile struct {
	Name        string
	ContentType string // sniffed when stored
	Inline      bool   // raster images only, for previews (SVG is stored as text)
	SHA256      string // the ETag
	Modified    time.Time
}

// ServeUntrustedFile serves f as an attachment (inline for previews) with nosniff and a sandbox CSP, so a stored
// file never runs as a page of this origin; ranges and conditional requests work.
func ServeUntrustedFile(w http.ResponseWriter, r *http.Request, f UntrustedFile, body io.ReadSeeker) {
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(DownloadTimeout))
	disposition := "attachment"
	if f.Inline {
		disposition = "inline"
	}
	hd := w.Header()
	hd.Set("Content-Type", f.ContentType)
	if cd := mime.FormatMediaType(disposition, map[string]string{"filename": f.Name}); cd != "" {
		hd.Set("Content-Disposition", cd)
	} else {
		hd.Set("Content-Disposition", disposition)
	}
	hd.Set("X-Content-Type-Options", "nosniff")
	hd.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	hd.Set("Cache-Control", "private, no-cache")
	hd.Set("ETag", `"`+f.SHA256+`"`)
	http.ServeContent(w, r, "", f.Modified, body)
}
