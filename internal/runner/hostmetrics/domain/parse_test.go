package domain

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestParseStat(t *testing.T) {
	t.Parallel()
	in := "cpu  100 5 50 800 20 0 25 0 0 0\ncpu0 50 2 25 400 10 0 13 0 0 0\ncpu1 50 3 25 400 10 0 12 0 0 0\nintr 1 2\n"
	got, cores, err := ParseStat([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	if want := (CPUTimes{Total: 1000, Idle: 820}); got != want || cores != 2 {
		t.Fatalf("got %+v cores %d, want %+v cores 2", got, cores, want)
	}
	if _, _, err := ParseStat([]byte("intr 1 2\n")); err == nil {
		t.Fatal("no cpu line: want an error")
	}
	if _, _, err := ParseStat([]byte("cpu  a b c d\n")); err == nil {
		t.Fatal("garbage: want an error")
	}
}

func TestParseMeminfo(t *testing.T) {
	t.Parallel()
	in := "MemTotal:       16384 kB\nMemFree:         1024 kB\nMemAvailable:    8192 kB\nSwapTotal:       2048 kB\nSwapFree:        1024 kB\n"
	got, ok := ParseMeminfo([]byte(in))
	if want := (Memory{Total: 16384 << 10, Available: 8192 << 10, SwapTotal: 2048 << 10, SwapFree: 1024 << 10}); !ok || got != want {
		t.Fatalf("got %+v %v, want %+v", got, ok, want)
	}
	// A kernel without MemAvailable (before 3.14): memory is unknown, never guessed.
	if _, ok := ParseMeminfo([]byte("MemTotal: 16384 kB\nMemFree: 1024 kB\n")); ok {
		t.Fatal("no MemAvailable: want unknown")
	}
}

func TestParsePSI(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		in   string
		want PSI
		ok   bool
	}{
		{"some and full", "some avg10=1.50 avg60=0.80 avg300=0.10 total=123\nfull avg10=0.20 avg60=0.10 avg300=0.00 total=45\n",
			PSI{SomeAvg10: 1.5, SomeAvg60: 0.8, FullAvg10: 0.2, FullAvg60: 0.1}, true},
		{"cpu without full (kernel < 5.13)", "some avg10=3.00 avg60=2.00 avg300=1.00 total=9\n", PSI{SomeAvg10: 3, SomeAvg60: 2}, true},
		{"empty", "", PSI{}, false},
		{"garbage", "some avg10=x avg60=y\n", PSI{}, false},
		{"out of range", "some avg10=101.00 avg60=0.00 avg300=0.00 total=0\n", PSI{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := ParsePSI([]byte(tt.in))
			if ok != tt.ok || got != tt.want {
				t.Fatalf("got %+v %v, want %+v %v", got, ok, tt.want, tt.ok)
			}
		})
	}
}

func TestParseDiskstatsKeepsWholeDisks(t *testing.T) {
	t.Parallel()
	in := `   7       0 loop0 10 0 80 0 0 0 0 0 0 0 0
   8       0 sda 100 0 2000 0 50 0 4000 0 0 0 0
   8       1 sda1 90 0 1800 0 40 0 3000 0 0 0 0
 259       0 nvme0n1 10 0 100 0 5 0 300 0 0 0 0
 259       1 nvme0n1p1 10 0 100 0 5 0 300 0 0 0 0
 252       0 dm-0 1 0 8 0 1 0 16 0 0 0 0
   1       0 ram0 0 0 0 0 0 0 0 0 0 0 0
 179       0 mmcblk0 1 0 2 0 1 0 4 0 0 0 0
 179       1 mmcblk0p1 1 0 2 0 1 0 4 0 0 0 0
`
	got := ParseDiskstats([]byte(in))
	want := []Counter{{"mmcblk0", 2 * 512, 4 * 512}, {"nvme0n1", 100 * 512, 300 * 512}, {"sda", 2000 * 512, 4000 * 512},
		{"dm-0", 8 * 512, 16 * 512}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestParseNetDevSkipsLoopbackAndVeth(t *testing.T) {
	t.Parallel()
	in := `Inter-|   Receive                                                |  Transmit
 face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed
    lo:  1000      10    0    0    0     0          0         0     1000      10    0    0    0     0       0          0
  eth0: 5000      50    0    0    0     0          0         0     3000      30    0    0    0     0       0          0
vethab12: 7 1 0 0 0 0 0 0 9 1 0 0 0 0 0 0
docker0: 1 1 0 0 0 0 0 0 2 1 0 0 0 0 0 0
`
	got := ParseNetDev([]byte(in))
	want := []Counter{{"docker0", 1, 2}, {"eth0", 5000, 3000}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestParseMountsKeepsLocalFilesystemsOncePerDevice(t *testing.T) {
	t.Parallel()
	in := `/dev/sdb / ext4 rw,relatime 0 0
proc /proc proc rw 0 0
tmpfs /run tmpfs rw 0 0
/dev/sdb /var/lib/docker ext4 rw 0 0
/dev/nvme0n1p2 /home xfs rw 0 0
drvfs /mnt/c 9p rw 0 0
overlay /var/lib/docker/overlay2/x/merged overlay rw 0 0
/dev/loop0 /snap/core/1 squashfs ro 0 0
`
	got := ParseMounts([]byte(in))
	want := []string{"/", "/home"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestParseCgroup(t *testing.T) {
	t.Parallel()
	usec, ok := ParseCPUStat([]byte("usage_usec 123456\nuser_usec 100000\nsystem_usec 23456\n"))
	if !ok || usec != 123456 {
		t.Fatalf("cpu.stat: got %d %v", usec, ok)
	}
	if _, ok := ParseCPUStat([]byte("user_usec 1\n")); ok {
		t.Fatal("no usage_usec: want unknown")
	}
	if p, ok := ParseSelfCgroup([]byte("0::/system.slice/kindevai-runner.service\n")); !ok || p != "/system.slice/kindevai-runner.service" {
		t.Fatalf("self cgroup: got %q %v", p, ok)
	}
	// cgroup v1 (hierarchies with controllers): no unified path.
	if _, ok := ParseSelfCgroup([]byte("12:cpu,cpuacct:/user.slice\n1:name=systemd:/user.slice/session-1.scope\n")); ok {
		t.Fatal("cgroup v1: want unknown")
	}
}

func TestParseCPUInfo(t *testing.T) {
	t.Parallel()
	in := "processor\t: 0\nmodel name\t: AMD EPYC 7B13\nphysical id\t: 0\ncore id\t\t: 0\n\n" +
		"processor\t: 1\nmodel name\t: AMD EPYC 7B13\nphysical id\t: 0\ncore id\t\t: 0\n\n" +
		"processor\t: 2\nmodel name\t: AMD EPYC 7B13\nphysical id\t: 0\ncore id\t\t: 1\n\n" +
		"processor\t: 3\nmodel name\t: AMD EPYC 7B13\nphysical id\t: 0\ncore id\t\t: 1\n"
	model, cores, threads := ParseCPUInfo([]byte(in))
	if model != "AMD EPYC 7B13" || cores != 2 || threads != 4 {
		t.Fatalf("got %q %d %d", model, cores, threads)
	}
	// ARM without model name or core ids: cores fall back to threads.
	model, cores, threads = ParseCPUInfo([]byte("processor\t: 0\nBogoMIPS\t: 50\n\nprocessor\t: 1\n"))
	if model != "" || cores != 2 || threads != 2 {
		t.Fatalf("arm: got %q %d %d", model, cores, threads)
	}
}

// Physical disks come before device-mapper, md and other virtual block devices, so the cap never cuts them.
func TestParseDiskstatsKeepsPhysicalDisksUnderTheCap(t *testing.T) {
	t.Parallel()
	var in strings.Builder
	for i := range 20 {
		fmt.Fprintf(&in, " 252 %d dm-%d 1 0 1 0 1 0 1 0 0 0 0\n", i, i)
	}
	in.WriteString(" 259 0 nvme0n1 1 0 1 0 1 0 1 0 0 0 0\n   8 0 sda 1 0 1 0 1 0 1 0 0 0 0\n")
	got := ParseDiskstats([]byte(in.String()))
	if len(got) != MaxDevices || got[0].Name != "nvme0n1" || got[1].Name != "sda" {
		t.Fatalf("got %d, first %+v", len(got), got[:2])
	}
}

func TestParseMeminfoRefusesImpossibleSizes(t *testing.T) {
	t.Parallel()
	if _, ok := ParseMeminfo([]byte("MemTotal: 9999999999999999 kB\nMemAvailable: 1 kB\n")); ok {
		t.Fatal("a size beyond MaxBytes: want unknown")
	}
}
