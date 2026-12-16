// Package stepupscope builds the target part of step-up scopes ("<action>:<target>", KIN-441) so that a scope is
// always valid (at most 128 characters of [A-Za-z0-9._-]) and splits back into its parts without ambiguity.
package stepupscope

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strconv"
	"strings"
)

// HashPrefix starts a target that stands for input too long or not representable as is; it carries no names.
const HashPrefix = "sha256-"

const maxTarget = 128

var plain = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// Target joins parts with ".". Only the last part may contain a dot (the leading ones are ids), so Split is exact.
// Input that is empty, too long, has a dot in a leading part or other characters, or starts like a digest becomes
// HashPrefix + the first 32 hex digits of the SHA-256 of the parts (length-prefixed, so distinct inputs stay distinct).
func Target(parts ...string) string {
	joined := strings.Join(parts, ".")
	ok := len(joined) <= maxTarget && plain.MatchString(joined) && !strings.HasPrefix(joined, HashPrefix)
	for i, p := range parts {
		if p == "" || (i < len(parts)-1 && strings.Contains(p, ".")) {
			ok = false
		}
	}
	if ok {
		return joined
	}
	h := sha256.New()
	for _, p := range parts {
		_, _ = h.Write([]byte(strconv.Itoa(len(p)) + ":" + p))
	}
	return HashPrefix + hex.EncodeToString(h.Sum(nil))[:32]
}

// Split returns the first part of target and the rest (the second part, which may contain dots); hashed reports a
// digest target, whose parts are not recoverable.
func Split(target string) (first, rest string, hashed bool) {
	if strings.HasPrefix(target, HashPrefix) {
		return "", "", true
	}
	first, rest, _ = strings.Cut(target, ".")
	return first, rest, false
}
