package official

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"
	pgperrors "github.com/ProtonMail/go-crypto/openpgp/errors"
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
	if err := verify(c.Keys, sums, sig, time.Now()); err != nil {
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

// OldestNodeSignature is the day Node 20.0.0 came out: the oldest version of the allowed range (domain's Min of
// Node; they move together). No release the runner installs was signed before it.
var OldestNodeSignature = time.Date(2023, 4, 18, 0, 0, 0, 0, time.UTC)

// clockSkew is how far ahead of this machine's clock a signature's time may be.
const clockSkew = 24 * time.Hour

// verify checks the detached OpenPGP signature sig of signed against keys.
//
// A key is judged as it is today: releasers renew their keys' self-signatures, and a release signed before a
// renewal is as genuine as one signed after it. Only a key that has expired since is asked one more question
// (signedInLifetime): had it expired when it signed? A release stays genuine after its releaser's key expires. That
// moment is what the signature itself says, so it is bounded: not before the first release of the allowed range and
// not after now. Whoever holds a pinned key that expired before the range began (a former releaser's) cannot sign
// with a date from the key's lifetime. A revoked key is refused whenever it signed.
func verify(keys openpgp.EntityList, signed, sig []byte, now time.Time) error {
	p, err := packet.NewReader(bytes.NewReader(sig)).Next()
	if err != nil {
		return err
	}
	s, ok := p.(*packet.Signature)
	if !ok || s.CreationTime.IsZero() || s.IssuerKeyId == nil {
		return errors.New("not a signature with a time and an issuer")
	}
	at := s.CreationTime
	if at.Before(OldestNodeSignature) || at.After(now.Add(clockSkew)) {
		return fmt.Errorf("the signature is dated %s, outside %s … now", at.UTC().Format(time.DateOnly), OldestNodeSignature.Format(time.DateOnly))
	}
	if at.After(now) { // within the clock's skew: for the library that is not a signature from the future
		now = at
	}
	_, err = openpgp.CheckDetachedSignature(keys, bytes.NewReader(signed), bytes.NewReader(sig), &packet.Config{Time: func() time.Time { return now }})
	// ErrKeyExpired is the library's answer only after the signature itself matched the key and neither the key
	// nor its identity is revoked as of now.
	if errors.Is(err, pgperrors.ErrKeyExpired) && signedInLifetime(keys, s, now) {
		return nil
	}
	return err
}

// signedInLifetime reports that the one pinned key that made s had been created and had not expired at the time s
// says, by the key's latest self-signatures. The library has no such question: as of that time it refuses a key
// whose self-signature was renewed later, which is what releasers do.
func signedInLifetime(keys openpgp.EntityList, s *packet.Signature, now time.Time) bool {
	ks := keys.KeysByIdUsage(*s.IssuerKeyId, packet.KeyFlagSign)
	if len(ks) != 1 || s.SigExpired(now) {
		return false
	}
	k, at := ks[0], s.CreationTime
	self, _ := k.Entity.PrimarySelfSignature()
	if self == nil || k.Entity.PrimaryKey.KeyExpired(self, at) {
		return false
	}
	return k.PublicKey == k.Entity.PrimaryKey || !k.PublicKey.KeyExpired(k.SelfSignature, at)
}
