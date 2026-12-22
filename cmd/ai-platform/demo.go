package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"math"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	runnersapp "github.com/tr1gl1de/kindevai/internal/runners/app"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// Demo mode (KIN-154): `ai-platform demo` seeds a new, empty data directory with a reproducible fake dataset and
// serves it. Demo mode is a property of the data directory, never a flag: only the seed writes the marker file, and
// the seed refuses any directory that is not empty, so a real installation cannot be switched to demo mode (or be
// seeded) by accident. A Control Plane serving a demo directory says so on /api/health (the web UI shows a "Demo
// data" banner), makes no outbound GitHub calls (an in-process fake answers pull requests, CI and merges) and keeps
// the dataset still: no scheduler, the seeded online runners are kept online by in-process heartbeats.

// demoMarker is the marker file at the root of a demo data directory.
const demoMarker = "demo.json"

// Demo sign-in. Fake by design: the demo directory holds nothing worth protecting and lives on the presenter's machine.
const (
	demoLogin    = "demo"
	demoPassword = "kindevai-demo"
)

// demoEpoch is the visual suite's pinned "now" (`demo --now`, web/e2e/support/demo.ts), so its screenshots are stable.
// `make demo` seeds relative to the wall clock instead (KIN-183): the dataset covers the 30 days before it started.
var demoEpoch = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

// demoHeartbeatEvery keeps the seeded online runners online (domain.UnreachableAfter is several heartbeats).
const demoHeartbeatEvery = 20 * time.Second

// demoInfo is the marker's content.
type demoInfo struct {
	Version  int       `json:"version"`
	SeededAt time.Time `json:"seededAt"`
	Login    string    `json:"login"`
	// Installation is the ID of the installation the seed created: a marker counts only in that installation's
	// directory, so a demo.json copied into a real data directory neither switches it to demo mode nor lets
	// `demo --remove` delete it. Empty only while the seed has not bootstrapped yet.
	Installation  string   `json:"installation"`
	OnlineRunners []string `json:"onlineRunners"`
	// Tasks are the seeded tasks (KIN-169), for tests and tools. Since KIN-184 the demo runner tells a seeded story
	// from a live run by its plan's author (the demo planner's plans are played), not by this list.
	Tasks []string `json:"tasks,omitempty"`
	// Still are the seeded tasks the seed left in a state the demo runner plays (READY, RUNNING, BLOCKED, VERIFYING):
	// their seeded plans stay as seeded. Any other seeded plan the presenter moves on live — an approved plan approval
	// — is played (KIN-191). A marker from before KIN-191 has none (nil, unlike an empty list): every seeded task
	// counts as still.
	Still []string `json:"still"`
	// Clock is demoClockWall when the seed's "now" was the wall clock (KIN-183) and demoClockPinned for `--now`; a
	// marker from before KIN-183 has none and counts as pinned.
	Clock string `json:"clock,omitempty"`
	// PullRequests is the last pull request number the seed opened per repository (KIN-184): live runs continue after.
	PullRequests map[string]int `json:"pullRequests,omitempty"`
}

// The demo's clocks (demoInfo.Clock).
const (
	demoClockWall   = "wall"
	demoClockPinned = "pinned"
)

// readDemo returns the demo marker of a data directory, or nil for a regular installation.
func readDemo(dataDir string) (*demoInfo, error) {
	b, err := os.ReadFile(filepath.Join(dataDir, demoMarker))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading the demo marker: %w", err)
	}
	var d demoInfo
	if err := json.Unmarshal(b, &d); err != nil {
		return nil, fmt.Errorf("the demo marker %s is not valid: %w", filepath.Join(dataDir, demoMarker), err)
	}
	if d.Version != 1 {
		return nil, fmt.Errorf("the demo marker %s has version %d, want 1", filepath.Join(dataDir, demoMarker), d.Version)
	}
	return &d, nil
}

func writeDemo(dataDir string, d demoInfo) error {
	b, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dataDir, demoMarker), append(b, '\n'), 0o600)
}

// errDemoDirNotEmpty: the seed only ever writes into a new, empty directory.
var errDemoDirNotEmpty = errors.New("the demo seeds only a new, empty data directory")

// checkDemoDir refuses a data directory that exists and is not empty.
func checkDemoDir(dataDir string) error {
	entries, err := os.ReadDir(dataDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("demo: %w", err)
	}
	if len(entries) > 0 {
		return fmt.Errorf("demo: %s is not empty: %w (make demo recreates data/demo)", dataDir, errDemoDirNotEmpty)
	}
	return nil
}

// errDemoMarkerForeign: the marker names another installation than the directory's database.
var errDemoMarkerForeign = errors.New("the demo marker does not belong to this installation")

// checkDemoMarker returns the directory's demo marker if it belongs to installation id (nil: no marker).
func checkDemoMarker(dataDir, id string) (*demoInfo, error) {
	d, err := readDemo(dataDir)
	if err != nil || d == nil {
		return d, err
	}
	if d.Installation == "" || d.Installation != id {
		return nil, fmt.Errorf("%s: %w; remove the file to serve this installation normally", filepath.Join(dataDir, demoMarker),
			errDemoMarkerForeign)
	}
	return d, nil
}

// removeDemoDir deletes a demo data directory: one that does not exist, or whose root holds the demo marker of the
// installation in it (taking its lock first, so a running demo is not deleted under it). A seed that failed before
// bootstrapping left only its marker and is removed too. Any other directory is refused, so a mistyped --data-dir
// or a copied marker never deletes a real installation.
func removeDemoDir(ctx context.Context, dataDir string) error {
	if _, err := os.Stat(dataDir); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	d, err := readDemo(dataDir)
	if err != nil {
		return err
	}
	if d == nil {
		return fmt.Errorf("demo: %s has no %s: %w", dataDir, demoMarker, errNotDemoDir)
	}
	if d.Installation == "" {
		entries, err := os.ReadDir(dataDir)
		if err != nil {
			return err
		}
		if len(entries) != 1 {
			return fmt.Errorf("demo: %s holds more than an unfinished seed's marker: %w", dataDir, errNotDemoDir)
		}
		return os.RemoveAll(dataDir)
	}
	inst, err := bootstrap.Run(ctx, bootstrap.Options{DataDir: dataDir})
	if err != nil {
		return fmt.Errorf("demo: %w", err)
	}
	id := inst.ID
	if err := inst.Close(); err != nil {
		return err
	}
	if id != d.Installation {
		return fmt.Errorf("demo: %s: %w: %w", dataDir, errDemoMarkerForeign, errNotDemoDir)
	}
	return os.RemoveAll(dataDir)
}

// errNotDemoDir: only a directory the seed made is ever removed.
var errNotDemoDir = errors.New("not a demo data directory, refusing to remove it")

// demoCmd seeds a new demo data directory and serves it.
func demoCmd(ctx context.Context, args []string, stdout, stderr io.Writer, ready chan<- net.Addr) error {
	fset := flag.NewFlagSet("demo", flag.ContinueOnError)
	fset.SetOutput(stderr)
	addr := fset.String("addr", "127.0.0.1:8080", "listen address")
	dataDir := fset.String("data-dir", filepath.Join("data", "demo"), "new, empty data directory for the demo dataset")
	nowFlag := fset.String("now", "", "pin the seed's \"now\" (RFC 3339, e.g. "+demoEpoch.Format(time.RFC3339)+
		" for the visual suite); default the wall clock. The dataset covers the 30 days before it")
	seedOnly := fset.Bool("seed-only", false, "seed the directory and exit without serving")
	reset := fset.Bool("reset", false, "first remove the data directory if it is a demo directory (never anything else)")
	remove := fset.Bool("remove", false, "remove the data directory if it is a demo directory, then exit")
	if err := fset.Parse(args); err != nil {
		return err
	}
	if *remove {
		return removeDemoDir(ctx, *dataDir)
	}
	now, clock := time.Now().UTC().Truncate(time.Second), demoClockWall
	if *nowFlag != "" {
		t, err := time.Parse(time.RFC3339, *nowFlag)
		if err != nil {
			return fmt.Errorf("--now: %w", err)
		}
		now, clock = t.UTC(), demoClockPinned
	}
	if !*seedOnly { // fail before seeding; serve checks again (checkDemoServe), as for any demo directory
		err := checkDemoServe(&demoInfo{}, *addr, os.Getenv("KINDEV_PUBLIC_URL"), os.Getenv("KINDEV_TRUSTED_PROXIES"))
		if err != nil {
			return fmt.Errorf("demo: %w", err)
		}
	}
	if *reset {
		if err := removeDemoDir(ctx, *dataDir); err != nil {
			return err
		}
	}
	if err := checkDemoDir(*dataDir); err != nil {
		return err
	}
	logger := slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	if err := seedDemo(ctx, *dataDir, now, clock, logger); err != nil {
		return fmt.Errorf("demo seed: %w", err)
	}
	if *seedOnly {
		fmt.Fprintf(stdout, "Demo data seeded in %s\n", *dataDir)
		return nil
	}
	// localhost, not 127.0.0.1: WebAuthn accepts http://localhost as a secure origin, so passkeys work (KIN-183).
	fmt.Fprintf(stdout, "Kindevai demo: http://%s  sign in as %q, password %q (fake data, no secrets)\n",
		displayAddr(*addr), demoLogin, demoPassword)
	return serve(ctx, []string{"--addr", *addr, "--data-dir", *dataDir}, stderr, ready)
}

// demoClockFor is the clock of views that summarise "the last N days" (the Overview dashboard): the wall clock, or for
// a demo seeded with a pinned "now" that "now", so the visual suite's windows cover the seeded month and its screens
// stay the same on any day (KIN-155). A wall-clock demo (KIN-183) reads as of the wall clock.
func demoClockFor(d *demoInfo) func() time.Time {
	if d == nil || d.Clock == demoClockWall {
		return time.Now
	}
	at := d.SeededAt
	return func() time.Time { return at }
}

// errDemoNotLoopback: the demo listens on this machine only.
var errDemoNotLoopback = errors.New("the demo listens on a loopback address only (its sign-in is public)")

// checkDemoServe is the one rule of every way a demo directory is served (KIN-197): demo mode comes from the data
// directory's marker, not from the command, so `serve` calls it for any directory whose marker it accepted (the
// `demo` command too, before seeding). The demo Owner's password is public, so a demo listens on a loopback address
// only (never a wildcard such as ":8080", "0.0.0.0" or "[::]") and is never published: no public URL and no trusted
// reverse proxies. d nil (not a demo directory) passes.
func checkDemoServe(d *demoInfo, addr, publicURL, trustedProxies string) error {
	switch {
	case d == nil:
		return nil
	case !loopback(addr):
		return fmt.Errorf("--addr %s: %w", addr, errDemoNotLoopback)
	case strings.TrimSpace(publicURL) != "":
		return fmt.Errorf("--public-url (KINDEV_PUBLIC_URL) is set: %w", errDemoNotLoopback)
	case strings.TrimSpace(trustedProxies) != "":
		return fmt.Errorf("--trusted-proxies (KINDEV_TRUSTED_PROXIES) is set: %w", errDemoNotLoopback)
	}
	return nil
}

// checkDemoListener checks the address a demo actually listens on (a "localhost" that resolves elsewhere).
func checkDemoListener(d *demoInfo, a net.Addr) error {
	if d == nil {
		return nil
	}
	if tcp, ok := a.(*net.TCPAddr); ok && tcp.IP.IsLoopback() {
		return nil
	}
	return fmt.Errorf("listening on %s: %w", a, errDemoNotLoopback)
}

// loopback reports a listen address on a loopback IP or localhost.
func loopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// displayAddr is the address to open in a browser: localhost for a loopback or wildcard host, so passkeys work there
// (KIN-183: WebAuthn refuses an IP address, and http://localhost counts as a secure origin).
func displayAddr(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	if ip := net.ParseIP(host); host == "" || ip != nil && (ip.IsLoopback() || ip.IsUnspecified()) {
		host = "localhost"
	}
	return net.JoinHostPort(host, port)
}

// demoGitHub is the in-process GitHub of the demo: pull requests get numbers per repository, CI is what the seed
// set for a head (pending otherwise) and merges succeed unless the seed refused the head. Nothing leaves the process.
type demoGitHub struct {
	mu      sync.Mutex
	numbers map[string]int
	ci      map[string]workflowapp.CIStatus
	refuse  map[string]string // head → why the merge is refused
}

// newDemoGitHub starts the numbers of each repository after last (the seed's pull requests, KIN-184).
func newDemoGitHub(last map[string]int) *demoGitHub {
	numbers := map[string]int{}
	for repo, n := range last {
		numbers[repo] = n
	}
	return &demoGitHub{numbers: numbers, ci: map[string]workflowapp.CIStatus{}, refuse: map[string]string{}}
}

// lastNumbers is the last number opened per repository.
func (g *demoGitHub) lastNumbers() map[string]int {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := make(map[string]int, len(g.numbers))
	for repo, n := range g.numbers {
		out[repo] = n
	}
	return out
}

var (
	_ workflowapp.PullRequests = (*demoGitHub)(nil)
	_ workflowapp.CIChecks     = (*demoGitHub)(nil)
)

func (g *demoGitHub) OpenPullRequest(_ context.Context, r workflowapp.PullRequestRequest) (workflowapp.PullRequest, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.numbers[r.Repository] == 0 {
		g.numbers[r.Repository] = demoFirstPR + 37*len(g.numbers) // plausible, distinct numbers per repository
	}
	g.numbers[r.Repository]++
	n := g.numbers[r.Repository]
	return workflowapp.PullRequest{Number: n, URL: "https://github.com/" + r.Repository + "/pull/" + strconv.Itoa(n), Base: "dev"}, nil
}

func (g *demoGitHub) setCI(head string, st workflowapp.CIStatus) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ci[head] = st
}

// remember takes over the CI results recorded before this process started: the demo's GitHub keeps them in memory only,
// and a CI check left in the queue by the last process would otherwise read "pending" and undo a passed CI (KIN-346).
func (g *demoGitHub) remember(ctx context.Context, sets workflowapp.ChangeSets) error {
	if sets == nil {
		return nil
	}
	arts, err := sets.VerifyingArtifacts(ctx, math.MaxInt32)
	if err != nil {
		return fmt.Errorf("the demo's CI results: %w", err)
	}
	for _, a := range arts {
		if a.CI == workflow.CIPassed && a.CIHeadSHA == a.HeadSHA {
			g.setCI(a.HeadSHA, workflowapp.CIStatus{State: workflow.CIPassed})
		}
	}
	return nil
}

func (g *demoGitHub) refuseMerge(head, why string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.refuse[head] = why
}

func (g *demoGitHub) CIStatus(_ context.Context, _, _, head string) (workflowapp.CIStatus, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if st, ok := g.ci[head]; ok {
		return st, nil
	}
	return workflowapp.CIStatus{State: workflow.CIPending}, nil
}

func (g *demoGitHub) MergePullRequest(_ context.Context, r workflowapp.MergeRequest) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if why, ok := g.refuse[r.HeadSHA]; ok {
		return "", &workflowapp.RefusedMerge{Cause: workflow.CauseConflict, Err: messaging.Permanent(errors.New(why))}
	}
	return demoSHA("merge", r.Repository, strconv.Itoa(r.Number), r.HeadSHA), nil
}

// MergedPullRequest: nobody merges the demo's pull requests on GitHub.
func (g *demoGitHub) MergedPullRequest(context.Context, workflowapp.MergeRequest) (workflowapp.PullRequestMerge, error) {
	return workflowapp.PullRequestMerge{}, nil
}

// CheckPullRequest: the demo's pull requests have nothing failing beyond their check runs.
func (g *demoGitHub) CheckPullRequest(_ context.Context, _ workflowapp.MergeRequest) (workflowapp.PullRequestCheck, error) {
	return workflowapp.PullRequestCheck{Clean: true, HasCI: true}, nil
}

// demoFirstPR is where a repository's numbers start; a marker from before KIN-184 has no seeded numbers, so its live
// runs start at demoLegacyFirstPR, above any number that seed opened.
const (
	demoFirstPR       = 100
	demoLegacyFirstPR = 900
)

// keepDemoRunnersOnline sends the seeded online runners' heartbeats until ctx ends; the returned stop waits.
func keepDemoRunnersOnline(ctx context.Context, tel *runnersapp.Telemetry, ids []string, logger *slog.Logger) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Go(func() {
		t := time.NewTicker(demoHeartbeatEvery)
		defer t.Stop()
		hosts := demoOnlineHosts()
		hwSent := map[string]bool{}
		for {
			for i, id := range ids {
				if err := tel.Heartbeat(ctx, id, "demo"); err != nil && ctx.Err() == nil {
					logger.Warn("demo runner heartbeat", "runner", id, "err", err)
				}
				if i >= len(hosts) {
					continue
				}
				// KIN-143: the CLI limits stay fresh, their resets always ahead; KIN-179: so do the disks.
				snaps, err := demoUsage(id, hosts[i], time.Now(), 2*time.Minute)
				if err == nil {
					err = tel.CLIUsage(ctx, id, "demo", snaps)
				}
				if err == nil {
					err = reportDemoStorage(ctx, tel, id, "demo", hosts[i], time.Now())
				}
				// KIN-218: the Servers pages show a live machine; its hardware goes with each sample until one is stored
				// (a runner sends it on the first sample of a link), on its own so a failed report cannot hold it back.
				if m := demoNodeMetrics(hosts[i], !hwSent[id]); m != nil && tel.Metrics != nil {
					if merr := tel.Metrics.Record(ctx, id, *m); merr == nil {
						hwSent[id] = true
					} else if err == nil {
						err = merr
					}
				}
				if tel.CLIs != nil { // KIN-290: the runner page shows the CLIs signed in, not "unknown"
					tel.CLIs.Record(id, demoCLIStatus(hosts[i]))
				}
				if err != nil && ctx.Err() == nil {
					logger.Warn("demo runner usage", "runner", id, "err", err)
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	})
	return func() { cancel(); wg.Wait() }
}

// demoCLIStatus is what an online demo runner says about its AI CLIs: the installed ones are signed in.
func demoCLIStatus(r demoRunner) protocol.CLIStatus {
	st := protocol.CLIStatus{Layout: protocol.LayoutUser, Installer: true}
	for _, name := range protocol.InstallableCLIs() {
		c := protocol.CLIState{Name: name, Login: protocol.LoginUnknown}
		for _, t := range r.Tools {
			if t.Name == name {
				c.Installed, c.Version, c.Login = true, t.Version, protocol.LoginSignedIn
			}
		}
		st.CLIs = append(st.CLIs, c)
	}
	return st
}

// demoDescription is the line logged when a demo directory is served.
func demoDescription(d *demoInfo) string {
	return "demo mode: fake dataset seeded for " + d.SeededAt.Format(time.DateOnly) + "; sign in as " +
		strings.TrimSpace(d.Login)
}

// stillTasks is the set of seeded tasks whose seeded plans stay as seeded (Still; every seeded task for a marker
// from before KIN-191).
func (d *demoInfo) stillTasks() map[string]bool {
	if d.Still == nil {
		return setOf(d.Tasks)
	}
	return setOf(d.Still)
}

func setOf(ids []string) map[string]bool {
	out := make(map[string]bool, len(ids))
	for _, id := range ids {
		out[id] = true
	}
	return out
}
