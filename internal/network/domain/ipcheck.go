package domain

import (
	"errors"
	"net/netip"
	"time"
)

// CheckMode is the Owner's decision about the egress address check of one runner (KIN-289): whether its AI CLIs start
// only from a confirmed public address. The address itself is the runner's effective expected IPv4 (Resolve).
type CheckMode string

const (
	// CheckUndecided: the Owner did not turn the check on; it is OFF by default (KIN-513, KB KIN-A-20): the runner gets
	// AI work like one with the explicit skip. Every new runner starts here.
	CheckUndecided CheckMode = "undecided"
	// CheckOn: AI CLIs start only while the runner's public address is a required one.
	CheckOn CheckMode = "check"
	// CheckSkip: the Owner's explicit "skip the IPv4 check on this runner".
	CheckSkip CheckMode = "skip"
	// CheckLegacy: a runner from before KIN-289; it works as if skipped until the Owner chooses. Never chosen.
	CheckLegacy CheckMode = "legacy"
)

var (
	// ErrStepUpRequired: setting or lifting the skip needs a fresh confirmation of the Owner's identity.
	ErrStepUpRequired = errors.New("step-up confirmation required")
	// ErrProfileShared: the runner's own profile is assigned elsewhere too; changing its address would change those.
	ErrProfileShared = errors.New("the runner's network profile is shared")
	// ErrAddressLocked: a strict profile of the system level decides the expected address.
	ErrAddressLocked = errors.New("the expected address is set by the strict system profile")
)

// RunnerCheck is the stored decision for one runner (CheckUndecided when there is none).
type RunnerCheck struct {
	RunnerID  string
	Mode      CheckMode
	DecidedBy string
	DecidedAt time.Time
}

// Skips reports whether the runner's AI CLIs start without the check: unless the Owner turned it on, it is off. An unknown
// (corrupt) mode is not a skip: it stays blocked.
func (m CheckMode) Skips() bool { return m == CheckSkip || m == CheckLegacy || m == CheckUndecided }

// NewCheckMode validates a decision the Owner may take.
func NewCheckMode(s string) (CheckMode, error) {
	switch m := CheckMode(s); m {
	case CheckOn, CheckSkip, CheckUndecided:
		return m, nil
	}
	return "", invalid("mode", "check_mode")
}

// NeedsStepUp: setting the explicit skip or lifting it. Turning the check on, or correcting its address, only
// tightens what the runner may do and needs none, like any other edit of a network profile.
func NeedsStepUp(from, to CheckMode) bool {
	return from != to && (from == CheckSkip || to == CheckSkip)
}

// ConfirmableIPv6 is the expected IPv6 for an observed address: its /64, because a host changes the rest of its IPv6
// address regularly (privacy extensions). "" when ip is not an IPv6 address.
func ConfirmableIPv6(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil || !a.Is6() || a.Is4In6() {
		return ""
	}
	return netip.PrefixFrom(a.WithZone(""), 64).Masked().String()
}
