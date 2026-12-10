package domain

import (
	"bufio"
	"bytes"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// ErrFormat: a /proc file is not in the expected format.
var ErrFormat = errors.New("unexpected format")

func lines(b []byte, fn func(fields []string) bool) {
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 0, 4096), 1<<20)
	for sc.Scan() {
		if !fn(strings.Fields(sc.Text())) {
			return
		}
	}
}

// ParseStat reads /proc/stat: the aggregate "cpu" line (user nice system idle iowait irq softirq steal; guest time
// is already part of user) and the number of "cpuN" lines (online CPUs).
func ParseStat(b []byte) (CPUTimes, int, error) {
	var t CPUTimes
	found, cores, err := false, 0, error(nil)
	lines(b, func(f []string) bool {
		switch {
		case len(f) > 0 && f[0] == "cpu":
			if len(f) < 5 {
				err = ErrFormat
				return false
			}
			for i, v := range f[1:min(len(f), 9)] { // guest and guest_nice are already counted in user and nice
				n, perr := strconv.ParseUint(v, 10, 64)
				if perr != nil {
					err = ErrFormat
					return false
				}
				t.Total += n
				if i == 3 || i == 4 { // idle, iowait
					t.Idle += n
				}
			}
			found = true
		case len(f) > 0 && strings.HasPrefix(f[0], "cpu"):
			cores++
		}
		return true
	})
	if err != nil {
		return CPUTimes{}, 0, err
	}
	if !found {
		return CPUTimes{}, 0, ErrFormat
	}
	return t, cores, nil
}

// ParseMeminfo reads /proc/meminfo. ok=false when MemTotal or MemAvailable is missing (kernels before 3.14):
// memory is then unknown rather than estimated.
func ParseMeminfo(b []byte) (Memory, bool) {
	var m Memory
	seen := 0
	lines(b, func(f []string) bool {
		if len(f) < 2 {
			return true
		}
		n, err := strconv.ParseInt(f[1], 10, 64)
		if err != nil || n < 0 {
			return true
		}
		if len(f) > 2 && f[2] == "kB" {
			n <<= 10
		}
		switch f[0] {
		case "MemTotal:":
			m.Total, seen = n, seen|1
		case "MemAvailable:":
			m.Available, seen = n, seen|2
		case "SwapTotal:":
			m.SwapTotal = n
		case "SwapFree:":
			m.SwapFree = n
		}
		return true
	})
	if seen != 3 || m.Available > m.Total || m.SwapFree > m.SwapTotal || m.Total > MaxBytes || m.SwapTotal > MaxBytes {
		return Memory{}, false
	}
	return m, true
}

// ParsePSI reads one /proc/pressure/<resource> file. ok=false when it has no valid "some" line.
func ParsePSI(b []byte) (PSI, bool) {
	var p PSI
	some, bad := false, false
	lines(b, func(f []string) bool {
		if len(f) < 3 || (f[0] != "some" && f[0] != "full") {
			return true
		}
		a10, ok10 := psiField(f[1], "avg10=")
		a60, ok60 := psiField(f[2], "avg60=")
		if !ok10 || !ok60 {
			bad = true
			return false
		}
		if f[0] == "some" {
			p.SomeAvg10, p.SomeAvg60, some = a10, a60, true
		} else {
			p.FullAvg10, p.FullAvg60 = a10, a60
		}
		return true
	})
	if bad || !some {
		return PSI{}, false
	}
	return p, true
}

func psiField(f, key string) (float64, bool) {
	v, ok := strings.CutPrefix(f, key)
	if !ok {
		return 0, false
	}
	n, err := strconv.ParseFloat(v, 64)
	return n, err == nil && n >= 0 && n <= 100
}

// partition matches partitions of whole disks (sda1, vdb2, nvme0n1p1, mmcblk0p1); skipDisk matches virtual devices
// that are not storage (loop, ram, zram, optical, floppy).
var (
	partition = regexp.MustCompile(`^((s|v|xv|h)d[a-z]+\d+|(nvme\d+n\d+|mmcblk\d+)p\d+)$`)
	skipDisk  = regexp.MustCompile(`^(loop|ram|zram|sr|fd)\d+$`)
)

// sectorBytes: /proc/diskstats counts 512-byte sectors whatever the device's sector size.
const sectorBytes = 512

// ParseDiskstats reads /proc/diskstats: bytes read and written per whole block device (partitions, loop and ram
// devices are skipped), sorted by name, at most MaxDevices.
func ParseDiskstats(b []byte) []Counter {
	out := []Counter{}
	lines(b, func(f []string) bool {
		if len(f) < 10 || !validName(f[2]) || partition.MatchString(f[2]) || skipDisk.MatchString(f[2]) {
			return true
		}
		r, err1 := strconv.ParseUint(f[5], 10, 64)
		w, err2 := strconv.ParseUint(f[9], 10, 64)
		if err1 == nil && err2 == nil {
			out = append(out, Counter{f[2], r * sectorBytes, w * sectorBytes})
		}
		return true
	})
	// Physical disks first, then device-mapper, md and other virtual devices: the cap never cuts a real disk.
	slices.SortFunc(out, func(a, b Counter) int {
		if pa, pb := physical.MatchString(a.Name), physical.MatchString(b.Name); pa != pb {
			if pa {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Name, b.Name)
	})
	return out[:min(len(out), MaxDevices)]
}

// physical matches whole physical disks (SCSI/SATA, virtio, Xen, IDE, NVMe, MMC).
var physical = regexp.MustCompile(`^((s|v|xv|h)d[a-z]+|nvme\d+n\d+|mmcblk\d+)$`)

// ParseNetDev reads /proc/net/dev: bytes received and transmitted per interface; loopback and the veth pairs of
// containers are skipped, sorted by name, at most MaxDevices.
func ParseNetDev(b []byte) []Counter {
	out := []Counter{}
	lines(b, func(f []string) bool {
		if len(f) == 0 {
			return true
		}
		name, rest, ok := strings.Cut(strings.Join(f, " "), ":")
		if !ok {
			return true
		}
		name = strings.TrimSpace(name)
		g := strings.Fields(rest)
		if len(g) < 9 || name == "lo" || strings.HasPrefix(name, "veth") || !validName(name) {
			return true
		}
		rx, err1 := strconv.ParseUint(g[0], 10, 64)
		tx, err2 := strconv.ParseUint(g[8], 10, 64)
		if err1 == nil && err2 == nil {
			out = append(out, Counter{name, rx, tx})
		}
		return true
	})
	return capSorted(out)
}

func capSorted(cs []Counter) []Counter {
	slices.SortFunc(cs, func(a, b Counter) int { return strings.Compare(a.Name, b.Name) })
	return cs[:min(len(cs), MaxDevices)]
}

// localFS are the disk filesystems whose free space matters; network, virtual, overlay and read-only image
// filesystems (squashfs) are left out, and so is WSL2's /mnt/c (9p, reported by runner.storage).
var localFS = map[string]bool{"ext2": true, "ext3": true, "ext4": true, "xfs": true, "btrfs": true, "zfs": true,
	"f2fs": true, "bcachefs": true, "jfs": true, "reiserfs": true}

// ParseMounts reads /proc/self/mounts: the mount points of local disk filesystems, one per device (the first, which
// is the shortest for bind mounts under it), sorted, at most MaxFilesystems.
func ParseMounts(b []byte) []string {
	seen := map[string]bool{}
	out := []string{}
	lines(b, func(f []string) bool {
		if len(f) < 3 || !localFS[f[2]] || seen[f[0]] || !strings.HasPrefix(f[1], "/") || !validName(f[1]) {
			return true
		}
		seen[f[0]] = true
		out = append(out, f[1])
		return true
	})
	slices.Sort(out)
	return out[:min(len(out), MaxFilesystems)]
}

// ParseCPUStat reads a cgroup v2 cpu.stat: usage_usec.
func ParseCPUStat(b []byte) (uint64, bool) {
	var usec uint64
	ok := false
	lines(b, func(f []string) bool {
		if len(f) == 2 && f[0] == "usage_usec" {
			n, err := strconv.ParseUint(f[1], 10, 64)
			usec, ok = n, err == nil
			return false
		}
		return true
	})
	return usec, ok
}

// ParseSelfCgroup reads /proc/self/cgroup: the cgroup v2 path ("0::<path>"); ok=false on cgroup v1 or hybrid
// hosts where the process sits only in v1 hierarchies.
func ParseSelfCgroup(b []byte) (string, bool) {
	for l := range strings.SplitSeq(string(b), "\n") {
		if p, ok := strings.CutPrefix(l, "0::"); ok && strings.HasPrefix(p, "/") {
			return p, true
		}
	}
	return "", false
}

// ParseCPUInfo reads /proc/cpuinfo: the model name (empty when the architecture does not report one), physical
// cores (distinct physical id/core id pairs; the thread count when the kernel does not report them) and threads.
func ParseCPUInfo(b []byte) (model string, cores, threads int) {
	pairs := map[string]bool{}
	phys := ""
	for l := range strings.SplitSeq(string(b), "\n") {
		k, v, ok := strings.Cut(l, ":")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		switch k {
		case "processor":
			threads++
			phys = ""
		case "model name":
			if model == "" {
				model = v
			}
		case "physical id":
			phys = v
		case "core id":
			pairs[phys+"/"+v] = true
		}
	}
	cores = len(pairs)
	if cores == 0 {
		cores = threads
	}
	return model, cores, threads
}
