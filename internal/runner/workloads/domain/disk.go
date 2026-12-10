package domain

import (
	"fmt"
	"strconv"
	"strings"
)

// Disk of a dind runner (KIN-217, RFC KIN-A-31 §3.4): the sidecar's /var/lib/docker is a Kindevai-owned volume of
// that runner alone. Between jobs, when the filesystem under it runs low, the agent prunes the sidecar's inner
// daemon — never the host's daemon, never another volume.

// DindDataDir is the sidecar's Docker data root (its own volume, VolumeDocker).
const DindDataDir = "/var/lib/docker"

// Prune thresholds: the inner daemon is pruned when the filesystem holding its volume has less than
// PruneFreePercent free, or less than PruneFreeBytes.
const (
	PruneFreePercent = 15
	PruneFreeBytes   = 2 << 30
)

// DfCmd measures the filesystem of the sidecar's data root (POSIX output, 1024-byte blocks; busybox and GNU df).
func DfCmd() []string { return []string{"df", "-P", "-k", DindDataDir} }

// ParseDf reads DfCmd's output: total and available bytes.
func ParseDf(out []byte) (total, avail int64, err error) {
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) < 2 {
		return 0, 0, fmt.Errorf("df: unexpected output")
	}
	f := strings.Fields(lines[len(lines)-1])
	if len(f) < 6 {
		return 0, 0, fmt.Errorf("df: unexpected output")
	}
	t, err1 := strconv.ParseInt(f[1], 10, 64)
	a, err2 := strconv.ParseInt(f[3], 10, 64)
	if err1 != nil || err2 != nil || t <= 0 || a < 0 || a > t || t > MaxBytes>>10 {
		return 0, 0, fmt.Errorf("df: unexpected numbers")
	}
	return t << 10, a << 10, nil
}

// NeedsPrune reports whether the filesystem under a dind volume runs low.
func NeedsPrune(total, avail int64) bool {
	return total > 0 && (avail < PruneFreeBytes || avail*100 < total*PruneFreePercent)
}

// PruneCmd removes everything the sidecar's inner daemon does not use now: stopped containers, unused images,
// networks, volumes and the build cache. It talks only to the sidecar's own daemon (its unix socket).
func PruneCmd() []string {
	return []string{"docker", "--host", DockerHost, "system", "prune", "--all", "--force", "--volumes"}
}
