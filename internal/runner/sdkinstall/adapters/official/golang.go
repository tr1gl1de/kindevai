package official

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/sdkinstall/domain"
)

// goRelease is one release in go.dev's index (https://go.dev/dl/?mode=json&include=all).
type goRelease struct {
	Version string `json:"version"` // go1.27.5
	Stable  bool   `json:"stable"`
	Files   []struct {
		Filename string `json:"filename"`
		Kind     string `json:"kind"` // archive | installer | source
		SHA256   string `json:"sha256"`
	} `json:"files"`
}

// goReleases is the index, asked once per client.
func (c *Client) goReleases(ctx context.Context) ([]goRelease, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.goIndex != nil {
		return c.goIndex, nil
	}
	b, err := c.small(ctx, domain.SDKGo, c.GoBase+"?mode=json&include=all", maxIndex)
	if err != nil {
		return nil, err
	}
	var rs []goRelease
	if err := json.Unmarshal(b, &rs); err != nil || len(rs) == 0 {
		return nil, domain.Fail(domain.ErrDownload, "go.dev's index of releases is not one")
	}
	c.goIndex = rs
	return rs, nil
}

// goSum is the checksum the index gives for the release's own file name.
func goSum(rs []goRelease, rel domain.Release) (string, bool) {
	for _, r := range rs {
		if r.Version != rel.Tag() {
			continue
		}
		for _, f := range r.Files {
			if f.Filename == rel.File() && f.Kind == "archive" && sha256RE.MatchString(f.SHA256) {
				return f.SHA256, true
			}
		}
	}
	return "", false
}

func (c *Client) goPublished(ctx context.Context, pf domain.Platform) ([]domain.Published, error) {
	rs, err := c.goReleases(ctx)
	if err != nil {
		return nil, err
	}
	var out []domain.Published
	for _, r := range rs {
		v, ok := protocol.ParseVersion(strings.TrimPrefix(r.Version, "go")) // no release candidates
		if !ok || !r.Stable {
			continue
		}
		if _, ok := goSum(rs, domain.Release{SDK: domain.SDKGo, Version: v, Platform: pf}); ok {
			out = append(out, domain.Published{Version: v, Stable: true})
		}
	}
	return out, nil
}

func (c *Client) goChecksum(ctx context.Context, rel domain.Release) (string, error) {
	rs, err := c.goReleases(ctx)
	if err != nil {
		return "", err
	}
	sum, ok := goSum(rs, rel)
	if !ok {
		return "", domain.Fail(domain.ErrVerification, "go.dev's index has no SHA-256 of %s", rel.File())
	}
	return sum, nil
}
