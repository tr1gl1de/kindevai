package protocol

import (
	"net/netip"
	"strings"
)

// The egress address check (KIN-289, KB KIN-A-22): which public address a runner's AI CLIs may leave from, in every
// enforcement mode. The Control Plane delivers the Owner's decision for the runner with runner.config.update
// (NetworkConfig.IPCheck) and the addresses with each profile (NetworkProfile.RequireIPv4/RequireIPv6). The runner
// refuses to start an AI CLI while the check fails and reports what it measured with runner.egress.status.
const (
	// CommandEgressCheck asks the runner to measure and report now (no body). Advertising it says that the runner
	// implements the whole check; the Control Plane never relies on the check of a runner that does not.
	CommandEgressCheck = "egress.check"
	// TypeEgressStatus is runner → server: EgressStatus, fire-and-forget, only when granted.
	TypeEgressStatus = "runner.egress.status"
	// GrantEgressStatus lets a runner send runner.egress.status (Authorized.Capabilities).
	GrantEgressStatus = "egress_status"
)

// NetworkConfig.IPCheck. The check is optional (KIN-513): unless the Owner turned it on, the Control Plane sends
// IPCheckSkip. Absent (an older Control Plane): the runner checks nothing, as before KIN-289. Any other unknown value
// counts as undecided (fail closed).
const (
	IPCheckOn        = "check"     // an AI CLI starts only from a required address
	IPCheckSkip      = "skip"      // the check is off: the default, the Owner's explicit skip and runners from before it
	IPCheckUndecided = "undecided" // the stored decision is unreadable (an unknown mode): no AI CLI starts
)

// Codes of a failed egress address check.
const (
	EgressIPMismatch   = "egress_ip_mismatch"   // the IPv4 is not a required one
	EgressIPUnverified = "egress_ip_unverified" // the IPv4 could not be determined
	EgressIPv6Open     = "egress_ipv6_open"     // traffic can also leave over IPv6, from an address nobody confirmed
	EgressIPNotSet     = "egress_ip_not_set"    // the check is on, but no profile names an address
	EgressUndecided    = "egress_undecided"     // IPCheckUndecided
)

// Bounds of the required addresses and of runner.egress.status.
const (
	MaxEgressAddresses = 8
	MaxEgressRoutes    = 4
)

// EgressStatus is what the runner measured: one entry per way out (AI CLIs with the same proxy share one).
type EgressStatus struct {
	// Check is the NetworkConfig.IPCheck the runner applies.
	Check  string        `json:"check"`
	Routes []EgressRoute `json:"routes"`
}

// EgressRoute is one way out. IPv6 is empty when nothing leaves over IPv6; IPv6Open says traffic can, but the address
// could not be determined. Code is a stable code of why the IPv4 is missing.
type EgressRoute struct {
	CLIs     []string `json:"clis"`
	IPv4     string   `json:"ipv4,omitempty"`
	IPv6     string   `json:"ipv6,omitempty"`
	IPv6Open bool     `json:"ipv6Open,omitempty"`
	Code     string   `json:"code,omitempty"`
}

// Validate checks the bounds of a reported status.
func (s EgressStatus) Validate() error {
	if len(s.Check) > 32 || !shortText(s.Check, 32) {
		return wErr("egress status: check")
	}
	if len(s.Routes) > MaxEgressRoutes {
		return wErr("egress status: too many routes")
	}
	for _, r := range s.Routes {
		if len(r.CLIs) == 0 || len(r.CLIs) > MaxCLIStates {
			return wErr("egress status: clis")
		}
		for _, c := range r.CLIs {
			if !cliNameRe.MatchString(c) {
				return wErr("egress status: cli name")
			}
		}
		if r.IPv4 != "" && !isFamily(r.IPv4, true) || r.IPv6 != "" && !isFamily(r.IPv6, false) {
			return wErr("egress status: address")
		}
		if r.Code != "" && !cliNameRe.MatchString(r.Code) {
			return wErr("egress status: code")
		}
	}
	return nil
}

func isFamily(s string, v4 bool) bool {
	a, err := netip.ParseAddr(s)
	return err == nil && a.Zone() == "" && !a.Is4In6() && a.Is4() == v4
}

// EgressVerdict judges a measured route against the addresses p requires: "" when an AI CLI may leave that way, else
// the code. Both sides use it: the runner before it starts a CLI, the Control Plane on what the runner reports.
// Every entry of RequireIPv4 must match (the runner's own addresses, then what a project or CLI profile adds).
func EgressVerdict(p NetworkProfile, r EgressRoute) string {
	if len(p.RequireIPv4) == 0 {
		return EgressIPNotSet
	}
	if r.IPv4 == "" {
		return EgressIPUnverified
	}
	if !matchAll(p.RequireIPv4, r.IPv4) {
		return EgressIPMismatch
	}
	if r.IPv6Open || r.IPv6 != "" && (len(p.RequireIPv6) == 0 || !matchAll(p.RequireIPv6, r.IPv6)) {
		return EgressIPv6Open
	}
	return ""
}

func matchAll(lists []string, ip string) bool {
	for _, l := range lists {
		if !MatchAddress(l, ip) {
			return false
		}
	}
	return true
}

// MatchAddress reports whether ip is in list: comma-separated addresses and CIDR ranges (a profile's expected IPs).
func MatchAddress(list, ip string) bool {
	a, err := netip.ParseAddr(ip)
	if err != nil || a.Zone() != "" {
		return false
	}
	a = a.Unmap()
	for e := range strings.SplitSeq(list, ",") {
		e = strings.TrimSpace(e)
		if p, err := netip.ParsePrefix(e); err == nil {
			if p.Contains(a) {
				return true
			}
		} else if x, err := netip.ParseAddr(e); err == nil && x == a {
			return true
		}
	}
	return false
}
