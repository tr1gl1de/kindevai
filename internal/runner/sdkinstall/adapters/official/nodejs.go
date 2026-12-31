package official

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/packet"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/sdkinstall/domain"
)

// nodeRelease is one release in nodejs.org's index (https://nodejs.org/dist/index.json).
type nodeRelease struct {
	Version string          `json:"version"` // v26.15.1
	LTS     json.RawMessage `json:"lts"`     // false, or the name of the long-term support line
	Files   []string        `json:"files"`   // linux-x64, osx-arm64-tar, …
}

// nodePublished lists the releases with a build for pf. The index is not signed: it can only make the runner pick
// another genuine release inside the allowed range, whose checksums are signed.
func (c *Client) nodePublished(ctx context.Context, pf domain.Platform) ([]domain.Published, error) {
	b, err := c.small(ctx, domain.SDKNode, c.NodeBase+"index.json", maxIndex)
	if err != nil {
		return nil, err
	}
	var rs []nodeRelease
	if err := json.Unmarshal(b, &rs); err != nil || len(rs) == 0 {
		return nil, domain.Fail(domain.ErrDownload, "nodejs.org's index of releases is not one")
	}
	var out []domain.Published
	for _, r := range rs {
		v, ok := protocol.ParseVersion(strings.TrimPrefix(r.Version, "v")) // no nightlies or alphas
		if !ok || !slices.Contains(r.Files, domain.Release{SDK: domain.SDKNode, Version: v, Platform: pf}.IndexKey()) {
			continue
		}
		out = append(out, domain.Published{Version: v, Stable: bytes.HasPrefix(bytes.TrimSpace(r.LTS), []byte(`"`))})
	}
	return out, nil
}

// nodeChecksum is the SHA-256 of the release's archive from its SHASUMS256.txt, once that file carries a valid
// signature of a pinned release key.
func (c *Client) nodeChecksum(ctx context.Context, rel domain.Release) (string, error) {
	base := c.NodeBase + rel.Tag() + "/SHASUMS256.txt"
	sums, err := c.small(ctx, domain.SDKNode, base, maxChecksums)
	if err != nil {
		return "", err
	}
	sig, err := c.small(ctx, domain.SDKNode, base+".sig", maxSignature)
	if err != nil {
		return "", err
	}
	if err := verify(c.Keys, sums, sig); err != nil {
		return "", domain.Fail(domain.ErrVerification, "SHASUMS256.txt of Node %s has no valid signature of a known release key: %w", rel.Version, err)
	}
	sc := bufio.NewScanner(bytes.NewReader(sums))
	for sc.Scan() {
		if f := strings.Fields(sc.Text()); len(f) == 2 && f[1] == rel.File() && sha256RE.MatchString(f[0]) {
			return f[0], nil
		}
	}
	return "", domain.Fail(domain.ErrVerification, "SHASUMS256.txt of Node %s has no SHA-256 of %s", rel.Version, rel.File())
}

// verify checks the detached OpenPGP signature sig of signed against keys. A key is judged as of the moment it
// signed: a release stays genuine after its releaser's key expires. (The moment is part of what is signed.)
func verify(keys openpgp.EntityList, signed, sig []byte) error {
	at := time.Now
	if p, err := packet.NewReader(bytes.NewReader(sig)).Next(); err == nil {
		if s, ok := p.(*packet.Signature); ok && !s.CreationTime.IsZero() {
			at = func() time.Time { return s.CreationTime }
		}
	}
	_, err := openpgp.CheckDetachedSignature(keys, bytes.NewReader(signed), bytes.NewReader(sig), &packet.Config{Time: at})
	return err
}
