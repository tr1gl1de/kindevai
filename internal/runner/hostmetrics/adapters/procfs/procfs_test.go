package procfs

import (
	"errors"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/diskusage"
	"github.com/tr1gl1de/kindevai/internal/runner/hostmetrics/domain"
)

func fixture(t *testing.T, dir string) *Reader {
	t.Helper()
	at := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	return &Reader{FS: os.DirFS(dir), Now: func() time.Time { return at },
		Statfs: func(p string) (diskusage.Usage, error) {
			if p != "/" {
				return diskusage.Usage{}, errors.New("not mounted")
			}
			return diskusage.Usage{MountPoint: "/", TotalBytes: 100 << 30, AvailableBytes: 40 << 30, FreeBytes: 45 << 30}, nil
		}}
}

func TestReadWithPSIAndCgroupV2(t *testing.T) {
	t.Parallel()
	r := fixture(t, "testdata/v2-psi")
	got := r.Read()
	want := domain.Raw{At: time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC),
		CPU: &domain.CPUTimes{Total: 1000, Idle: 820}, Cores: 2,
		Memory: &domain.Memory{Total: 16384 << 10, Available: 8192 << 10, SwapTotal: 2048 << 10, SwapFree: 1024 << 10},
		Pressure: &domain.Pressure{CPU: &domain.PSI{SomeAvg10: 1.5, SomeAvg60: 0.8},
			Memory: &domain.PSI{SomeAvg10: 0.1, SomeAvg60: 0.05, FullAvg60: 0.01},
			IO:     &domain.PSI{SomeAvg60: 2, FullAvg60: 1}},
		Filesystems: []domain.Filesystem{{Mount: "/", Total: 100 << 30, Available: 40 << 30}},
		Disks:       []domain.Counter{{Name: "sda", A: 2000 * 512, B: 4000 * 512}},
		Net:         []domain.Counter{{Name: "eth0", A: 5000, B: 3000}},
		Workloads:   &domain.Cgroup{UsageUsec: 2_000_000, MemoryBytes: 2 << 30},
		AI:          &domain.Cgroup{UsageUsec: 1_000_000, MemoryBytes: 512 << 20}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
	hw := r.Hardware()
	if want := (domain.Hardware{CPUModel: "Test CPU @ 3.00GHz", Cores: 1, Threads: 2, MemoryBytes: 16384 << 10,
		Kernel: "6.8.0-49-generic", CgroupV2: true}); hw != want {
		t.Fatalf("hardware: got %+v, want %+v", hw, want)
	}
}

// No /proc/pressure (kernel without PSI, or PSI off) and cgroup v1: pressure and the cgroup slices are unknown, the
// rest is read as usual and nothing fails.
func TestReadWithoutPSIOnCgroupV1(t *testing.T) {
	t.Parallel()
	r := fixture(t, "testdata/v1-nopsi")
	got := r.Read()
	if got.Pressure != nil || got.Workloads != nil || got.AI != nil {
		t.Fatalf("want unknown pressure and slices, got %+v %+v %+v", got.Pressure, got.Workloads, got.AI)
	}
	if got.CPU == nil || got.Memory == nil || len(got.Filesystems) != 1 || len(got.Disks) != 1 || len(got.Net) != 1 {
		t.Fatalf("want the other sources read, got %+v", got)
	}
	if r.Hardware().CgroupV2 {
		t.Fatal("cgroup v1 host reported as v2")
	}
}

// A machine without /proc at all (macOS): everything is unknown, nothing is 0.
func TestReadWithoutProc(t *testing.T) {
	t.Parallel()
	r := fixture(t, t.TempDir())
	if got := r.Read(); !reflect.DeepEqual(got, domain.Raw{At: got.At}) {
		t.Fatalf("got %+v", got)
	}
	if hw := r.Hardware(); hw != (domain.Hardware{}) {
		t.Fatalf("hardware: got %+v", hw)
	}
}

// The runner in a login session (not its own service) or at the cgroup root: its cgroup holds other processes, so
// the AI share is unknown rather than wrong.
func TestAIOnlyFromTheRunnersOwnService(t *testing.T) {
	t.Parallel()
	for _, self := range []string{"0::/user.slice/user-1000.slice/session-3.scope\n", "0::/\n"} {
		if aiCgroup([]byte(self)) != "" {
			t.Fatalf("%q: want no AI cgroup", self)
		}
	}
	if got := aiCgroup([]byte("0::/system.slice/kindevai-runner.service\n")); got != "system.slice/kindevai-runner.service" {
		t.Fatalf("got %q", got)
	}
}

func BenchmarkRead(b *testing.B) {
	r := &Reader{FS: os.DirFS("testdata/v2-psi"), Now: time.Now,
		Statfs: func(string) (diskusage.Usage, error) { return diskusage.Usage{TotalBytes: 2, AvailableBytes: 1}, nil }}
	b.ReportAllocs()
	for b.Loop() {
		_ = r.Read()
	}
}

// A filesystem beyond the wire's size bound (a >1 PiB pool) is left out rather than sent and refused.
func TestReadDropsFilesystemsBeyondTheBound(t *testing.T) {
	t.Parallel()
	r := fixture(t, "testdata/v2-psi")
	r.Statfs = func(string) (diskusage.Usage, error) {
		return diskusage.Usage{TotalBytes: domain.MaxBytes + 1, AvailableBytes: 1}, nil
	}
	if got := r.Read(); len(got.Filesystems) != 0 {
		t.Fatalf("got %+v", got.Filesystems)
	}
}
