package domain

import (
	"slices"
	"testing"
)

func TestParseDf(t *testing.T) {
	t.Parallel()
	busybox := "Filesystem           1024-blocks    Used Available Capacity Mounted on\n/dev/sda1             10485760 9437184   1048576  90% /var/lib/docker\n"
	total, avail, err := ParseDf([]byte(busybox))
	if err != nil || total != 10<<30 || avail != 1<<30 {
		t.Fatalf("df = %d %d %v", total, avail, err)
	}
	for _, bad := range []string{"", "Filesystem\n", "h\n/dev x y z w v\n", "h\n/dev 10 5 20 1% /\n", "h\n/dev -1 0 0 0% /\n"} {
		if _, _, err := ParseDf([]byte(bad)); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestNeedsPrune(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		total, avail int64
		want         bool
	}{
		{100 << 30, 50 << 30, false},
		{100 << 30, 14 << 30, true}, // below 15%
		{10 << 30, 1 << 30, true},   // below 2 GiB
		{10 << 30, 3 << 30, false},
		{0, 0, false},
	} {
		if got := NeedsPrune(c.total, c.avail); got != c.want {
			t.Errorf("NeedsPrune(%d, %d) = %v", c.total, c.avail, got)
		}
	}
}

// The prune talks only to the sidecar's own daemon, never the host's.
func TestPruneCmdTargetsTheSidecarDaemon(t *testing.T) {
	t.Parallel()
	c := PruneCmd()
	if i := slices.Index(c, "--host"); i < 0 || c[i+1] != DockerHost {
		t.Fatalf("prune %v", c)
	}
}
