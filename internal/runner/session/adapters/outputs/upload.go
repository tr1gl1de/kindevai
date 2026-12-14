//go:build unix

package outputs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"golang.org/x/sys/unix"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

// Refusal is an upload the Control Plane refused: its HTTP status and code.
type Refusal struct {
	Status int
	Code   string
}

func (r *Refusal) Error() string { return fmt.Sprintf("refused (HTTP %d %s)", r.Status, r.Code) }

// Upload sends one artifact of size bytes (its SHA-256 in hex) with the attempt's token; a refusal is a *Refusal,
// any other error a network failure.
type Upload func(ctx context.Context, token, name, sha256 string, size int64, body io.Reader) (protocol.OutputStored, error)

// DefaultBackoff are the waits between the tries of one file (about two minutes in all).
var DefaultBackoff = []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second,
	16 * time.Second, 30 * time.Second, 30 * time.Second, 30 * time.Second}

// Why the files are lost.
const (
	LostNotCollected = "the outbox was not collected (the CLI was stopped, or the collection failed)"
	LostStale        = "the attempt is no longer current"
	LostToken        = "the Control Plane refused the upload token"
)

// Returner uploads what agent-exec collected (the session executor's outputs port).
type Returner struct {
	Upload  Upload
	Limits  domain.OutputLimits
	Backoff []time.Duration // DefaultBackoff when nil
}

// Over reports why the outbox is over its on-disk cap ("" when it is not).
func (r *Returner) Over(outbox string) string { return Over(outbox, r.Limits) }

// OutputLimits are the limits the outbox is collected with.
func (r *Returner) OutputLimits() domain.OutputLimits { return r.Limits }

// Return uploads the collected files of dir after the res.Handled already handled, calling save after each; it
// returns early (not Done) only when ctx ends. The collected directory is untrusted (the agent could write there):
// the manifest is checked, each file is opened without following a link and must be a regular file with a single
// link whose bytes still match the manifest; size and SHA-256 are computed from the file itself.
func (r *Returner) Return(ctx context.Context, dir, token string, res domain.OutputsResult,
	save func(domain.OutputsResult)) domain.OutputsResult {
	if res.Done {
		return res
	}
	finish := func(lost string) domain.OutputsResult {
		res.Lost, res.Done = lost, true
		save(res)
		return res
	}
	d, err := openDir(dir)
	if err != nil {
		return finish(LostNotCollected)
	}
	defer func() { _ = d.Close() }()
	m, err := r.manifest(d)
	if err != nil {
		return finish(LostNotCollected)
	}
	if res.Handled == 0 {
		res.Skipped, res.MoreSkipped = nil, 0
		for _, s := range m.Skipped {
			res.Skip(s.Name, s.Reason)
		}
		res.MoreSkipped += m.MoreSkipped
	}
	for i := res.Handled; i < len(m.Files); i++ {
		f := m.Files[i]
		stored, err := r.one(ctx, d, f, token)
		var ref *Refusal
		switch {
		case ctx.Err() != nil:
			return res // the next runner process goes on from the record
		case err == nil:
			res.Returned = append(res.Returned, domain.ReturnedOutput{ID: stored.ID, Name: stored.Name, Size: f.Size, SHA256: f.SHA256})
		case errors.As(err, &ref) && ref.Status == http.StatusConflict:
			res.Handled = i
			return finish(LostStale)
		case errors.As(err, &ref) && ref.Status == http.StatusUnauthorized:
			res.Handled = i
			return finish(LostToken)
		case errors.As(err, &ref) && ref.Status == http.StatusInsufficientStorage:
			for _, rest := range m.Files[i:] {
				res.Skip(rest.Name, ref.Code)
			}
			res.Handled = len(m.Files)
			return finish("")
		case errors.As(err, &ref) && ref.Code != "":
			res.Skip(f.Name, ref.Code)
		default:
			res.Skip(f.Name, reasonText(err))
		}
		res.Handled = i + 1
		save(res)
	}
	return finish("")
}

func reasonText(err error) string {
	var ref *Refusal
	if errors.As(err, &ref) {
		return fmt.Sprintf("refused (HTTP %d)", ref.Status)
	}
	if errors.Is(err, errChanged) {
		return domain.SkipChanged
	}
	return "upload failed"
}

func (r *Returner) manifest(d *os.File) (domain.Collected, error) {
	var m domain.Collected
	st, err := lstatAt(d, domain.CollectedManifest)
	if err != nil || mode(st) != unix.S_IFREG || st.Size > domain.MaxManifestSize {
		return m, errChanged
	}
	f, err := openAt(d, domain.CollectedManifest, st)
	if err != nil {
		return m, err
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, domain.MaxManifestSize))
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return m, err
	}
	return m, m.Check(r.Limits)
}

// one uploads the collected file f, retrying transient failures with backoff while ctx lasts.
func (r *Returner) one(ctx context.Context, d *os.File, f domain.OutputFile, token string) (protocol.OutputStored, error) {
	st, err := lstatAt(d, f.File)
	if err != nil || mode(st) != unix.S_IFREG || st.Size != f.Size {
		return protocol.OutputStored{}, errChanged
	}
	in, err := openAt(d, f.File, st)
	if err != nil {
		return protocol.OutputStored{}, err
	}
	defer func() { _ = in.Close() }()
	h := sha256.New()
	if n, err := io.Copy(h, io.LimitReader(in, f.Size+1)); err != nil || n != f.Size || hex.EncodeToString(h.Sum(nil)) != f.SHA256 {
		return protocol.OutputStored{}, errChanged
	}
	backoff := r.Backoff
	if backoff == nil {
		backoff = DefaultBackoff
	}
	for try := 0; ; try++ {
		if _, err := in.Seek(0, io.SeekStart); err != nil {
			return protocol.OutputStored{}, err
		}
		stored, err := r.Upload(ctx, token, f.Name, f.SHA256, f.Size, io.LimitReader(in, f.Size))
		if err == nil || !transient(err) || try >= len(backoff) || ctx.Err() != nil {
			return stored, err
		}
		t := time.NewTimer(backoff[try])
		select {
		case <-ctx.Done():
			t.Stop()
			return protocol.OutputStored{}, ctx.Err()
		case <-t.C:
		}
	}
}

// transient: a network failure, a busy or failing Control Plane (not a full quota).
func transient(err error) bool {
	var ref *Refusal
	if !errors.As(err, &ref) {
		return true
	}
	return ref.Status == http.StatusTooManyRequests ||
		ref.Status >= 500 && ref.Status != http.StatusInsufficientStorage
}
