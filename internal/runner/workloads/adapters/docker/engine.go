package docker

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/tr1gl1de/kindevai/internal/runner/workloads/domain"
)

var (
	// ErrNotOwned: the runner id is not in the local registry (or not a runner id): nothing is touched.
	ErrNotOwned = errors.New("workload not owned by this agent")
	// ErrForeign: a name the runner needs is taken by an object that is not ours; it is left alone.
	ErrForeign = errors.New("name taken by an object Kindevai does not own")
	// ErrAmbiguous: two objects claim the same role of one runner; the agent refuses to guess.
	ErrAmbiguous = errors.New("several objects claim one role of the runner")
)

// Engine runs the Docker side of managed runners. Every operation selects objects by this node's labels, then
// re-checks the labels of each result and that the runner id is in the agent's local registry (domain.Owner);
// mutations address containers by the ids found that way, never by name or image.
type Engine struct {
	c     *Client
	owner domain.Owner
}

// NewEngine returns an engine for node; known is the local registry of runner ids.
func NewEngine(c *Client, node string, known func(id string) bool) (*Engine, error) {
	if !domain.ValidNodeID(node) || known == nil {
		return nil, fmt.Errorf("%w: node id or registry", domain.ErrInvalidSpec)
	}
	return &Engine{c: c, owner: domain.Owner{Node: node, Known: known}}, nil
}

// Host returns the daemon's cgroup facts for the slice manager and the plan.
func (e *Engine) Host(ctx context.Context) (domain.HostCgroup, error) {
	i, err := e.c.Info(ctx)
	if err != nil {
		return domain.HostCgroup{}, err
	}
	return domain.HostCgroup{Driver: i.CgroupDriver, Version: i.CgroupVersion, SecurityOptions: i.SecurityOptions}, nil
}

// Pull pulls an image by digest only and checks the daemon now has that digest.
func (e *Engine) Pull(ctx context.Context, ref string) error {
	r, err := domain.ParseImageRef(ref)
	if err != nil {
		return err
	}
	// A digest is immutable: an image the daemon already has under it needs no registry round trip.
	if img, err := e.c.InspectImage(ctx, r.Pinned()); err == nil && slices.ContainsFunc(img.RepoDigests, func(d string) bool { return hasDigest(d, r.Digest) }) {
		return nil
	}
	if err := e.c.PullDigest(ctx, r.Repository, r.Digest); err != nil {
		return err
	}
	img, err := e.c.InspectImage(ctx, r.Pinned())
	if err != nil {
		return fmt.Errorf("pulled %s: %w", r.Pinned(), err)
	}
	if !slices.ContainsFunc(img.RepoDigests, func(d string) bool { return hasDigest(d, r.Digest) }) {
		return fmt.Errorf("pulled %s: digest not present", r.Pinned())
	}
	return nil
}

func hasDigest(repoDigest, digest string) bool {
	return len(repoDigest) > len(digest) && repoDigest[len(repoDigest)-len(digest)-1:] == "@"+digest
}

// owned are a runner's objects found by labels and re-checked.
type owned struct {
	containers map[string]ContainerSummary // by role
	volumes    map[string]Volume           // by role (volume-<kind>)
	networks   []Network
}

func (e *Engine) selector(id string) map[string]string {
	return map[string]string{domain.LabelOwner: e.owner.Node, domain.LabelRunner: id}
}

func (e *Engine) mine(id string, labels map[string]string) (string, bool) {
	got, role, ok := e.owner.Owns(labels)
	return role, ok && got == id
}

// claim finds the runner's objects. A runner id outside the registry is refused before any Docker call.
func (e *Engine) claim(ctx context.Context, id string) (owned, error) {
	if !domain.ValidRunnerID(id) || !e.owner.Known(id) {
		return owned{}, fmt.Errorf("%w: %q", ErrNotOwned, id)
	}
	o := owned{containers: map[string]ContainerSummary{}, volumes: map[string]Volume{}}
	cs, err := e.c.ListContainers(ctx, e.selector(id))
	if err != nil {
		return o, err
	}
	for _, c := range cs {
		role, ok := e.mine(id, c.Labels)
		if !ok || (role != domain.RoleRunner && role != domain.RoleDind) ||
			!slices.Contains(c.Names, "/"+domain.ContainerName(id, role)) {
			continue
		}
		if _, dup := o.containers[role]; dup {
			return o, fmt.Errorf("%w: %s %s", ErrAmbiguous, id, role)
		}
		o.containers[role] = c
	}
	vs, err := e.c.ListVolumes(ctx, e.selector(id))
	if err != nil {
		return o, err
	}
	for _, v := range vs {
		role, ok := e.mine(id, v.Labels)
		if kind, isVol := strings.CutPrefix(role, "volume-"); ok && isVol && v.Name == domain.VolumeName(id, kind) {
			o.volumes[role] = v
		}
	}
	ns, err := e.c.ListNetworks(ctx, e.selector(id))
	if err != nil {
		return o, err
	}
	for _, n := range ns {
		if role, ok := e.mine(id, n.Labels); ok && role == domain.NetworkRole && n.Name == domain.NetworkName(id) {
			o.networks = append(o.networks, n)
		}
	}
	return o, nil
}

// Create makes the plan's network, volumes and containers (not started). Existing owned objects are kept, so a
// retry after a partial failure completes the runner; a name taken by anything not ours is ErrForeign.
func (e *Engine) Create(ctx context.Context, p domain.Plan) error {
	o, err := e.claim(ctx, p.ID)
	if err != nil {
		return err
	}
	if err := e.checkPlan(p); err != nil {
		return err
	}
	if p.Network != nil && len(o.networks) == 0 {
		if _, err := e.c.CreateNetwork(ctx, p.Network.Name, p.Network.Labels); errors.Is(err, ErrConflict) {
			return fmt.Errorf("%w: network %s", ErrForeign, p.Network.Name)
		} else if err != nil {
			return fmt.Errorf("creating network %s: %w", p.Network.Name, err)
		}
	}
	for _, v := range p.Volumes {
		if _, ok := o.volumes[domain.VolumeRole(v.Kind)]; ok {
			continue
		}
		got, err := e.c.CreateVolume(ctx, v.Name, v.Labels)
		if err != nil {
			return fmt.Errorf("creating volume %s: %w", v.Name, err)
		}
		// Docker hands back an existing volume of that name as it is: never adopt one without our labels.
		if !maps.Equal(got.Labels, v.Labels) {
			return fmt.Errorf("%w: volume %s", ErrForeign, v.Name)
		}
	}
	for _, c := range p.Containers {
		if _, ok := o.containers[c.Role]; ok {
			continue
		}
		if err := e.createContainer(ctx, c); err != nil {
			return err
		}
	}
	return nil
}

// checkPlan re-checks a plan before any Docker call: every object carries this node's labels for p.ID under its
// deterministic name, images are pinned, and only the dind sidecar is privileged; host paths only in host-socket.
func (e *Engine) checkPlan(p domain.Plan) error {
	bad := func(what string) error { return fmt.Errorf("%w: plan %s", domain.ErrInvalidSpec, what) }
	if p.Network == nil || p.Network.Name != domain.NetworkName(p.ID) ||
		!maps.Equal(p.Network.Labels, domain.Labels(e.owner.Node, p.ID, domain.NetworkRole)) {
		return bad("network")
	}
	for _, v := range p.Volumes {
		if v.Name != domain.VolumeName(p.ID, v.Kind) || !maps.Equal(v.Labels, domain.Labels(e.owner.Node, p.ID, domain.VolumeRole(v.Kind))) {
			return bad("volume " + v.Name)
		}
	}
	if len(p.Containers) == 0 {
		return bad("containers")
	}
	for _, c := range p.Containers {
		if (c.Role != domain.RoleRunner && c.Role != domain.RoleDind) || c.Name != domain.ContainerName(p.ID, c.Role) ||
			!maps.Equal(c.Labels, domain.Labels(e.owner.Node, p.ID, c.Role)) || c.CgroupParent == "" ||
			c.Network != p.Network.Name {
			return bad("container " + c.Name)
		}
		if r, err := domain.ParseImageRef(c.Image); err != nil || r.Pinned() != c.Image {
			return fmt.Errorf("%w: %w", domain.ErrInvalidSpec, domain.ErrImageNotPinned)
		}
		if c.Privileged != (c.Role == domain.RoleDind) || c.CgroupnsPrivate != (c.Role == domain.RoleDind) {
			return bad("privileges of " + c.Name)
		}
		for _, m := range c.Mounts {
			if m.Type == domain.MountBind && p.Mode != domain.ModeHostSocket {
				return bad("bind mount in " + c.Name)
			}
			if m.Type == domain.MountTmpfs && (c.Role != domain.RoleDind || m.Target != domain.DindRunDir || m.Source != "") {
				return bad("tmpfs in " + c.Name)
			}
			if m.Type != domain.MountBind && m.Type != domain.MountVolume && m.Type != domain.MountTmpfs {
				return bad("mount type in " + c.Name)
			}
		}
	}
	return nil
}

func (e *Engine) createContainer(ctx context.Context, c domain.ContainerSpec) error {
	hc := HostConfig{Privileged: c.Privileged, CgroupParent: c.CgroupParent, NanoCPUs: c.NanoCPUs, Memory: c.Memory,
		MemorySwap: c.MemorySwap, RestartPolicy: RestartPolicy{Name: "no"}, NetworkMode: c.Network, GroupAdd: c.GroupAdd}
	if c.CgroupnsPrivate {
		hc.CgroupnsMode = "private"
	}
	if c.Init {
		hc.Init = &c.Init
	}
	for _, m := range c.Mounts {
		hc.Mounts = append(hc.Mounts, MountSpec{Type: m.Type, Source: m.Source, Target: m.Target})
	}
	stop := c.StopTimeout
	id, err := e.c.CreateContainer(ctx, c.Name, CreateContainer{Image: c.Image, Entrypoint: c.Entrypoint, Cmd: c.Cmd,
		Env: c.Env, User: c.User, Labels: c.Labels, StopTimeout: &stop, HostConfig: hc})
	if errors.Is(err, ErrConflict) {
		return fmt.Errorf("%w: container %s", ErrForeign, c.Name)
	} else if err != nil {
		return err
	}
	// The daemon must have kept what confines the container; otherwise remove it (we just created this id).
	got, err := e.c.InspectContainer(ctx, id)
	if err == nil && (got.HostConfig.CgroupParent != c.CgroupParent || (c.CgroupnsPrivate && got.HostConfig.CgroupnsMode != "private") ||
		got.HostConfig.Privileged != c.Privileged || !hasLabels(got.Config.Labels, c.Labels)) {
		err = fmt.Errorf("%w: %s not confined as requested", domain.ErrCgroupUnsupported, c.Name)
	}
	if err != nil {
		_ = e.c.RemoveContainer(context.WithoutCancel(ctx), id)
		return err
	}
	return nil
}

// hasLabels: every label of want is on got (the image's own labels are merged into a container's).
func hasLabels(got, want map[string]string) bool {
	for k, v := range want {
		if w, ok := got[k]; !ok || w != v {
			return false
		}
	}
	return true
}

// Start starts the sidecar, then the runner, and makes the work directory the runner user's.
func (e *Engine) Start(ctx context.Context, p domain.Plan) error {
	o, err := e.claim(ctx, p.ID)
	if err != nil {
		return err
	}
	run, ok := o.containers[domain.RoleRunner]
	if !ok {
		return fmt.Errorf("%w: runner %s has no container", ErrNotFound, p.ID)
	}
	if d, ok := o.containers[domain.RoleDind]; ok {
		if err := e.c.StartContainer(ctx, d.ID); err != nil {
			return fmt.Errorf("starting %s sidecar: %w", p.ID, err)
		}
	}
	if err := e.c.StartContainer(ctx, run.ID); err != nil {
		return fmt.Errorf("starting %s: %w", p.ID, err)
	}
	owner := fmt.Sprintf("%d:%d", domain.RunnerUID, domain.DockerGID)
	prep := [][]string{{"chown", owner, p.WorkDir}}
	if p.ConfigDir != "" { // the registration (KIN-213): the runner user's alone
		prep = append(prep, []string{"chown", owner, p.ConfigDir}, []string{"chmod", "0700", p.ConfigDir})
	}
	for _, cmd := range prep {
		code, out, err := e.c.Exec(ctx, run.ID, cmd, nil, "root", 1<<10)
		if err != nil {
			return err
		}
		if code != 0 {
			return fmt.Errorf("preparing %s directories: exit %d: %s", p.ID, code, out)
		}
	}
	return nil
}

// Stop stops the runner with a grace period, then its sidecar (its nested containers die with it).
func (e *Engine) Stop(ctx context.Context, id string, timeoutSec int) error {
	o, err := e.claim(ctx, id)
	if err != nil {
		return err
	}
	for _, role := range []string{domain.RoleRunner, domain.RoleDind} {
		if c, ok := o.containers[role]; ok {
			if err := e.c.StopContainer(ctx, c.ID, timeoutSec); err != nil && !errors.Is(err, ErrNotFound) {
				return fmt.Errorf("stopping %s %s: %w", id, role, err)
			}
		}
	}
	return nil
}

// Kill kills every container of the runner.
func (e *Engine) Kill(ctx context.Context, id string) error {
	o, err := e.claim(ctx, id)
	if err != nil {
		return err
	}
	for _, role := range []string{domain.RoleRunner, domain.RoleDind} {
		if c, ok := o.containers[role]; ok {
			if err := e.c.KillContainer(ctx, c.ID); err != nil && !errors.Is(err, ErrNotFound) {
				return fmt.Errorf("killing %s %s: %w", id, role, err)
			}
		}
	}
	return nil
}

// Remove removes the runner's containers and network, and with volumes also its volumes (registration data in
// the work volume included). The caller removes the slice afterwards.
func (e *Engine) Remove(ctx context.Context, id string, volumes bool) error {
	o, err := e.claim(ctx, id)
	if err != nil {
		return err
	}
	for _, role := range []string{domain.RoleRunner, domain.RoleDind} {
		if c, ok := o.containers[role]; ok {
			if err := e.c.RemoveContainer(ctx, c.ID); err != nil {
				return fmt.Errorf("removing %s %s: %w", id, role, err)
			}
		}
	}
	if err := e.removeHelpers(ctx, id); err != nil { // a cleanup helper an interrupted removal left (KIN-225)
		return err
	}
	for _, n := range o.networks {
		if err := e.c.RemoveNetwork(ctx, n.ID); err != nil {
			return fmt.Errorf("removing %s network: %w", id, err)
		}
	}
	if volumes {
		for _, v := range o.volumes {
			if err := e.c.RemoveVolume(ctx, v.Name); err != nil {
				return fmt.Errorf("removing volume %s: %w", v.Name, err)
			}
		}
	}
	return nil
}

// RemoveVolume removes one volume of a runner whose containers are gone (e.g. externals before an image update,
// so the new image's externals fill it again).
func (e *Engine) RemoveVolume(ctx context.Context, id, kind string) error {
	o, err := e.claim(ctx, id)
	if err != nil {
		return err
	}
	if v, ok := o.volumes[domain.VolumeRole(kind)]; ok {
		return e.c.RemoveVolume(ctx, v.Name)
	}
	return nil
}

// ContainerState is the observed state of one container of a runner.
type ContainerState struct {
	Role, ContainerID, Image, Status, StartedAt, FinishedAt string
	Running, OOMKilled                                      bool
	ExitCode                                                int
}

// Inspect returns the state of the runner's containers (none: not created).
func (e *Engine) Inspect(ctx context.Context, id string) ([]ContainerState, error) {
	o, err := e.claim(ctx, id)
	if err != nil {
		return nil, err
	}
	var out []ContainerState
	for _, role := range []string{domain.RoleRunner, domain.RoleDind} {
		c, ok := o.containers[role]
		if !ok {
			continue
		}
		i, err := e.c.InspectContainer(ctx, c.ID)
		if errors.Is(err, ErrNotFound) {
			continue
		} else if err != nil {
			return nil, err
		}
		out = append(out, ContainerState{Role: role, ContainerID: i.ID, Image: i.Config.Image, Status: i.State.Status,
			StartedAt: i.State.StartedAt, FinishedAt: i.State.FinishedAt, Running: i.State.Running,
			OOMKilled: i.State.OOMKilled, ExitCode: i.State.ExitCode})
	}
	return out, nil
}

func (e *Engine) container(ctx context.Context, id, role string) (string, error) {
	o, err := e.claim(ctx, id)
	if err != nil {
		return "", err
	}
	c, ok := o.containers[role]
	if !ok {
		return "", fmt.Errorf("%w: %s %s", ErrNotFound, id, role)
	}
	return c.ID, nil
}

// Logs returns the last tail lines (at most maxBytes) of one container of the runner.
func (e *Engine) Logs(ctx context.Context, id, role string, tail, maxBytes int) ([]byte, error) {
	cid, err := e.container(ctx, id, role)
	if err != nil {
		return nil, err
	}
	return e.c.Logs(ctx, cid, tail, maxBytes)
}

// Stats samples one container of the runner.
func (e *Engine) Stats(ctx context.Context, id, role string) (Stats, error) {
	cid, err := e.container(ctx, id, role)
	if err != nil {
		return Stats{}, err
	}
	return e.c.Stats(ctx, cid)
}

// Processes returns the command lines of the processes in one container of the runner.
func (e *Engine) Processes(ctx context.Context, id, role string) ([]string, error) {
	cid, err := e.container(ctx, id, role)
	if err != nil {
		return nil, err
	}
	return e.c.Top(ctx, cid)
}

// ExecSpec is a command for a runner's container; Env may carry a secret (the registration token) and goes only
// into the request body.
type ExecSpec struct {
	Cmd, Env []string
	User     string
}

// Exec runs a command in one container of the runner and returns its exit code and at most maxBytes of output.
func (e *Engine) Exec(ctx context.Context, id, role string, s ExecSpec, maxBytes int) (int, []byte, error) {
	cid, err := e.container(ctx, id, role)
	if err != nil {
		return -1, nil, err
	}
	return e.c.Exec(ctx, cid, s.Cmd, s.Env, s.User, maxBytes)
}

// Object is one Docker object labelled for this node.
type Object struct {
	Kind     string // "container" | "volume" | "network"
	Name     string
	RunnerID string
	Role     string
	State    string // containers only
	// Known: the labels are valid and the registry knows the runner. Unknown objects are reported, never touched.
	Known bool
}

// Inventory lists every object carrying this node's owner label, for reconcile.
func (e *Engine) Inventory(ctx context.Context) ([]Object, error) {
	sel := map[string]string{domain.LabelOwner: e.owner.Node}
	cs, err := e.c.ListContainers(ctx, sel)
	if err != nil {
		return nil, err
	}
	var out []Object
	add := func(kind, name, state string, labels map[string]string) {
		id, role, ok := e.owner.Owns(labels)
		if !ok {
			id, role = labels[domain.LabelRunner], labels[domain.LabelRole]
		}
		out = append(out, Object{Kind: kind, Name: name, RunnerID: id, Role: role, State: state, Known: ok})
	}
	for _, c := range cs {
		name := ""
		if len(c.Names) > 0 {
			name = c.Names[0]
		}
		add("container", name, c.State, c.Labels)
	}
	vs, err := e.c.ListVolumes(ctx, sel)
	if err != nil {
		return nil, err
	}
	for _, v := range vs {
		add("volume", v.Name, "", v.Labels)
	}
	ns, err := e.c.ListNetworks(ctx, sel)
	if err != nil {
		return nil, err
	}
	for _, n := range ns {
		add("network", n.Name, "", n.Labels)
	}
	return out, nil
}

// ForeignContainers counts the containers on the daemon, running or stopped, that carry no Kindevai owner label:
// other applications on the node (KIN-217). The Control Plane refuses host-socket there unless the Owner confirms.
func (e *Engine) ForeignContainers(ctx context.Context) (int, error) {
	cs, err := e.c.ListAll(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, c := range cs {
		if c.Labels[domain.LabelOwner] == "" {
			n++
		}
	}
	return n, nil
}

// Limits of the cleanup helper container (KIN-225).
const (
	cleanupMemory   = 256 << 20
	cleanupNanoCPUs = 1e9
)

// CleanHostDir empties dir, a host-socket runner's own host directory (<root>/<id>), as root from a short-lived
// helper container of image, the runner's image pinned by digest (already on the node): no network, unprivileged,
// only dir bound (at the same path), labelled for this node and runner, removed afterwards. find -delete never
// follows symlinks. Everything is checked before any Docker call (KIN-225).
func (e *Engine) CleanHostDir(ctx context.Context, id, image, dir string) error {
	if !domain.ValidRunnerID(id) || !e.owner.Known(id) {
		return fmt.Errorf("%w: %q", ErrNotOwned, id)
	}
	if r, err := domain.ParseImageRef(image); err != nil || r.Pinned() != image {
		return fmt.Errorf("%w: %w", domain.ErrInvalidSpec, domain.ErrImageNotPinned)
	}
	if !path.IsAbs(dir) || path.Clean(dir) != dir || path.Base(dir) != id || path.Dir(dir) == "/" {
		return fmt.Errorf("%w: cleanup directory %q", domain.ErrInvalidSpec, dir)
	}
	name := domain.ContainerName(id, domain.RoleCleanup)
	if err := e.removeHelpers(ctx, id); err != nil { // one left by an interrupted cleanup
		return err
	}
	cid, err := e.c.CreateContainer(ctx, name, CreateContainer{Image: image, Entrypoint: []string{"find"},
		Cmd: []string{dir, "-mindepth", "1", "-delete"}, User: "0:0", Labels: domain.Labels(e.owner.Node, id, domain.RoleCleanup),
		HostConfig: HostConfig{Mounts: []MountSpec{{Type: domain.MountBind, Source: dir, Target: dir}}, NetworkMode: "none",
			Memory: cleanupMemory, MemorySwap: cleanupMemory, NanoCPUs: cleanupNanoCPUs, RestartPolicy: RestartPolicy{Name: "no"},
			// root only to override file permissions in dir: no other capability, no privilege gain, read-only image.
			CapDrop: []string{"ALL"}, CapAdd: []string{"DAC_OVERRIDE", "FOWNER"}, SecurityOpt: []string{"no-new-privileges"},
			ReadonlyRootfs: true, PidsLimit: 16}})
	if errors.Is(err, ErrConflict) {
		return fmt.Errorf("%w: container %s", ErrForeign, name)
	} else if err != nil {
		return err
	}
	defer func() { _ = e.c.RemoveContainer(context.WithoutCancel(ctx), cid) }()
	if err := e.c.StartContainer(ctx, cid); err != nil {
		return fmt.Errorf("starting the %s cleanup helper: %w", id, err)
	}
	code, err := e.c.WaitContainer(ctx, cid)
	if err != nil {
		return fmt.Errorf("waiting for the %s cleanup helper: %w", id, err)
	}
	if code != 0 {
		return fmt.Errorf("the %s cleanup helper exited with code %d", id, code)
	}
	return nil
}

// removeHelpers removes the runner's cleanup helper containers (ours by labels, registry and name).
func (e *Engine) removeHelpers(ctx context.Context, id string) error {
	cs, err := e.c.ListContainers(ctx, e.selector(id))
	if err != nil {
		return err
	}
	for _, c := range cs {
		if role, ok := e.mine(id, c.Labels); ok && role == domain.RoleCleanup &&
			slices.Contains(c.Names, "/"+domain.ContainerName(id, domain.RoleCleanup)) {
			if err := e.c.RemoveContainer(ctx, c.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

// DindDisk measures the filesystem under the runner's dind sidecar's data volume (total, available bytes).
func (e *Engine) DindDisk(ctx context.Context, id string) (total, avail int64, err error) {
	code, out, err := e.Exec(ctx, id, domain.RoleDind, ExecSpec{Cmd: domain.DfCmd(), User: "root"}, 4<<10)
	if err != nil {
		return 0, 0, err
	}
	if code != 0 {
		return 0, 0, fmt.Errorf("df in the %s sidecar: exit %d", id, code)
	}
	return domain.ParseDf(out)
}

// PruneDind prunes the runner's own inner Docker daemon (inside its sidecar); the host's daemon and every other
// volume stay untouched.
func (e *Engine) PruneDind(ctx context.Context, id string) error {
	code, out, err := e.Exec(ctx, id, domain.RoleDind, ExecSpec{Cmd: domain.PruneCmd(), User: "root"}, 4<<10)
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("pruning the %s sidecar: exit %d: %s", id, code, strings.ToValidUTF8(string(out[:min(len(out), 256)]), ""))
	}
	return nil
}
