// Package docker is the agent's Docker Engine API adapter for CI workloads (KIN-212, KB KIN-A-31 §3.4): a stdlib
// HTTP client over the daemon's unix socket (Client) and the ownership-guarded operations on a runner's containers,
// volumes and network (Engine). Nothing here restarts the daemon or changes its configuration.
package docker

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// API versions: the client speaks min(daemon's, maxAPI) and refuses a daemon older than minAPI (cgroupns needs 1.41).
const (
	minAPI = "1.41"
	maxAPI = "1.47"
)

var (
	// ErrNotFound: the object does not exist.
	ErrNotFound = errors.New("docker: not found")
	// ErrConflict: a name is taken (by anything, ours or not) or the object is in use.
	ErrConflict = errors.New("docker: conflict")
	// ErrUnsupported: the daemon's API is too old.
	ErrUnsupported = errors.New("docker: daemon API too old")
)

// maxResponse bounds a JSON response body; logs and exec output have their own bounds.
const maxResponse = 8 << 20

// Client talks to one Docker daemon.
type Client struct {
	hc      *http.Client
	version string
}

// Dial connects to the daemon at socketPath and negotiates the API version.
func Dial(ctx context.Context, socketPath string) (*Client, error) {
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socketPath)
		},
		MaxIdleConns: 4, IdleConnTimeout: 30 * time.Second, DisableCompression: true,
	}
	c := &Client{hc: &http.Client{Transport: tr}}
	var v struct {
		APIVersion    string `json:"ApiVersion"`
		MinAPIVersion string `json:"MinAPIVersion"`
	}
	if err := c.do(ctx, http.MethodGet, "/version", nil, nil, &v); err != nil {
		return nil, fmt.Errorf("docker version: %w", err)
	}
	switch {
	case !olderThan(v.APIVersion, maxAPI):
		c.version = maxAPI
	case olderThan(v.APIVersion, minAPI):
		return nil, fmt.Errorf("%w: %s < %s", ErrUnsupported, v.APIVersion, minAPI)
	default:
		c.version = v.APIVersion
	}
	if v.MinAPIVersion != "" && olderThan(c.version, v.MinAPIVersion) {
		return nil, fmt.Errorf("%w: daemon needs API %s", ErrUnsupported, v.MinAPIVersion)
	}
	return c, nil
}

// Close releases idle connections.
func (c *Client) Close() { c.hc.CloseIdleConnections() }

// olderThan compares dotted API versions.
func olderThan(a, b string) bool {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := range max(len(pa), len(pb)) {
		var x, y int
		if i < len(pa) {
			x, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			y, _ = strconv.Atoi(pb[i])
		}
		if x != y {
			return x < y
		}
	}
	return false
}

// APIError is a non-2xx answer; Message is the daemon's text (never a request body).
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string { return fmt.Sprintf("docker: %d: %s", e.Status, e.Message) }

// Unwrap maps statuses to sentinel errors.
func (e *APIError) Unwrap() error {
	switch e.Status {
	case http.StatusNotFound:
		return ErrNotFound
	case http.StatusConflict:
		return ErrConflict
	}
	return nil
}

func (c *Client) url(path string, q url.Values) string {
	u := "http://docker"
	if c.version != "" {
		u += "/v" + c.version
	}
	u += path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	return u
}

// open sends a request and returns the response on 2xx/304; the caller closes the body.
func (c *Client) open(ctx context.Context, method, path string, q url.Values, in any) (*http.Response, error) {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.url(path, q), body)
	if err != nil {
		return nil, err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 == 2 || resp.StatusCode == http.StatusNotModified {
		return resp, nil
	}
	defer resp.Body.Close()
	var m struct {
		Message string `json:"message"`
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	if json.Unmarshal(b, &m) != nil || m.Message == "" {
		m.Message = http.StatusText(resp.StatusCode) // never echo an unknown body: it may repeat the request
	}
	return nil, &APIError{Status: resp.StatusCode, Message: m.Message}
}

// do sends a request and decodes a JSON answer into out (nil: discarded).
func (c *Client) do(ctx context.Context, method, path string, q url.Values, in, out any) error {
	resp, err := c.open(ctx, method, path, q, in)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	r := io.LimitReader(resp.Body, maxResponse)
	if out == nil || resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusNotModified {
		_, _ = io.Copy(io.Discard, r)
		return nil
	}
	if err := json.NewDecoder(r).Decode(out); err != nil {
		return fmt.Errorf("docker: decoding %s %s: %w", method, path, err)
	}
	return nil
}

func labelFilter(labels map[string]string) url.Values {
	var ls []string
	for k, v := range labels {
		ls = append(ls, k+"="+v)
	}
	f, _ := json.Marshal(map[string][]string{"label": ls})
	return url.Values{"filters": {string(f)}}
}

// Info is the part of /info the agent needs.
type Info struct {
	ServerVersion   string   `json:"ServerVersion"`
	CgroupDriver    string   `json:"CgroupDriver"`
	CgroupVersion   string   `json:"CgroupVersion"`
	SecurityOptions []string `json:"SecurityOptions"`
	Architecture    string   `json:"Architecture"`
}

// Info returns the daemon's facts.
func (c *Client) Info(ctx context.Context) (Info, error) {
	var i Info
	return i, c.do(ctx, http.MethodGet, "/info", nil, nil, &i)
}

// PullDigest pulls repository@digest (the caller validated the pin) and fails on any error in the progress stream.
func (c *Client) PullDigest(ctx context.Context, repository, digest string) error {
	resp, err := c.open(ctx, http.MethodPost, "/images/create", url.Values{"fromImage": {repository}, "tag": {digest}}, nil)
	if err != nil {
		return fmt.Errorf("pulling %s@%s: %w", repository, digest, err)
	}
	defer resp.Body.Close()
	dec := json.NewDecoder(resp.Body)
	for {
		var m struct {
			Error string `json:"error"`
		}
		if err := dec.Decode(&m); errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return fmt.Errorf("pulling %s@%s: %w", repository, digest, err)
		}
		if m.Error != "" {
			return fmt.Errorf("pulling %s@%s: %s", repository, digest, m.Error)
		}
	}
}

// ImageInspect is the part of an image the agent checks.
type ImageInspect struct {
	ID          string   `json:"Id"`
	RepoDigests []string `json:"RepoDigests"`
}

// InspectImage inspects an image by reference.
func (c *Client) InspectImage(ctx context.Context, ref string) (ImageInspect, error) {
	var i ImageInspect
	return i, c.do(ctx, http.MethodGet, "/images/"+ref+"/json", nil, nil, &i)
}

// ContainerSummary is one entry of the container list.
type ContainerSummary struct {
	ID     string            `json:"Id"`
	Names  []string          `json:"Names"`
	Image  string            `json:"Image"`
	State  string            `json:"State"`
	Labels map[string]string `json:"Labels"`
}

// ListContainers lists all containers (running or not) carrying every label.
func (c *Client) ListContainers(ctx context.Context, labels map[string]string) ([]ContainerSummary, error) {
	q := labelFilter(labels)
	q.Set("all", "1")
	var out []ContainerSummary
	return out, c.do(ctx, http.MethodGet, "/containers/json", q, nil, &out)
}

// ListAll lists every container of the daemon, running or not (Kindevai's or not; used only to count).
func (c *Client) ListAll(ctx context.Context) ([]ContainerSummary, error) {
	var out []ContainerSummary
	return out, c.do(ctx, http.MethodGet, "/containers/json", url.Values{"all": {"1"}}, nil, &out)
}

// MountSpec is HostConfig.Mounts[i].
type MountSpec struct {
	Type   string `json:"Type"`
	Source string `json:"Source"`
	Target string `json:"Target"`
}

// RestartPolicy is HostConfig.RestartPolicy.
type RestartPolicy struct {
	Name string `json:"Name"`
}

// HostConfig is the subset of HostConfig the agent sets.
type HostConfig struct {
	Mounts        []MountSpec   `json:"Mounts,omitempty"`
	Privileged    bool          `json:"Privileged"`
	CgroupnsMode  string        `json:"CgroupnsMode,omitempty"`
	CgroupParent  string        `json:"CgroupParent"`
	NanoCPUs      int64         `json:"NanoCpus"`
	Memory        int64         `json:"Memory"`
	MemorySwap    int64         `json:"MemorySwap"`
	RestartPolicy RestartPolicy `json:"RestartPolicy"`
	NetworkMode   string        `json:"NetworkMode,omitempty"`
	GroupAdd      []string      `json:"GroupAdd,omitempty"`
	Init          *bool         `json:"Init,omitempty"`
	// The cleanup helper's confinement (KIN-225).
	CapDrop        []string `json:"CapDrop,omitempty"`
	CapAdd         []string `json:"CapAdd,omitempty"`
	SecurityOpt    []string `json:"SecurityOpt,omitempty"`
	ReadonlyRootfs bool     `json:"ReadonlyRootfs,omitempty"`
	PidsLimit      int64    `json:"PidsLimit,omitempty"`
}

// CreateContainer is the create request.
type CreateContainer struct {
	Image       string            `json:"Image"`
	Entrypoint  []string          `json:"Entrypoint,omitempty"`
	Cmd         []string          `json:"Cmd,omitempty"`
	Env         []string          `json:"Env,omitempty"`
	User        string            `json:"User,omitempty"`
	Labels      map[string]string `json:"Labels"`
	StopTimeout *int              `json:"StopTimeout,omitempty"`
	HostConfig  HostConfig        `json:"HostConfig"`
}

// CreateContainer creates a named container and returns its id.
func (c *Client) CreateContainer(ctx context.Context, name string, spec CreateContainer) (string, error) {
	var out struct {
		ID string `json:"Id"`
	}
	if err := c.do(ctx, http.MethodPost, "/containers/create", url.Values{"name": {name}}, spec, &out); err != nil {
		return "", fmt.Errorf("creating container %s: %w", name, err)
	}
	return out.ID, nil
}

// ContainerInspect is the part of an inspected container the agent uses.
type ContainerInspect struct {
	ID    string `json:"Id"`
	Name  string `json:"Name"`
	Image string `json:"Image"`
	State struct {
		Status     string `json:"Status"`
		Running    bool   `json:"Running"`
		OOMKilled  bool   `json:"OOMKilled"`
		ExitCode   int    `json:"ExitCode"`
		Pid        int    `json:"Pid"`
		StartedAt  string `json:"StartedAt"`
		FinishedAt string `json:"FinishedAt"`
		Error      string `json:"Error"`
	} `json:"State"`
	Config struct {
		Image  string            `json:"Image"`
		Labels map[string]string `json:"Labels"`
	} `json:"Config"`
	HostConfig HostConfig `json:"HostConfig"`
}

// InspectContainer inspects a container by id.
func (c *Client) InspectContainer(ctx context.Context, id string) (ContainerInspect, error) {
	var i ContainerInspect
	return i, c.do(ctx, http.MethodGet, "/containers/"+url.PathEscape(id)+"/json", nil, nil, &i)
}

// WaitContainer waits until a container stops and returns its exit code.
func (c *Client) WaitContainer(ctx context.Context, id string) (int, error) {
	var out struct {
		StatusCode int `json:"StatusCode"`
		Error      *struct {
			Message string `json:"Message"`
		} `json:"Error"`
	}
	if err := c.do(ctx, http.MethodPost, "/containers/"+url.PathEscape(id)+"/wait", nil, nil, &out); err != nil {
		return -1, err
	}
	if out.Error != nil && out.Error.Message != "" {
		return -1, fmt.Errorf("waiting for container: %s", out.Error.Message)
	}
	return out.StatusCode, nil
}

// StartContainer starts a container (already running: no error).
func (c *Client) StartContainer(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodPost, "/containers/"+url.PathEscape(id)+"/start", nil, nil, nil)
}

// StopContainer stops a container with a grace period (already stopped: no error).
func (c *Client) StopContainer(ctx context.Context, id string, timeoutSec int) error {
	return c.do(ctx, http.MethodPost, "/containers/"+url.PathEscape(id)+"/stop", url.Values{"t": {strconv.Itoa(timeoutSec)}}, nil, nil)
}

// KillContainer sends SIGKILL (not running: no error).
func (c *Client) KillContainer(ctx context.Context, id string) error {
	err := c.do(ctx, http.MethodPost, "/containers/"+url.PathEscape(id)+"/kill", nil, nil, nil)
	if errors.Is(err, ErrConflict) {
		return nil
	}
	return err
}

// RemoveContainer force-removes a container (anonymous volumes too; named volumes stay).
func (c *Client) RemoveContainer(ctx context.Context, id string) error {
	err := c.do(ctx, http.MethodDelete, "/containers/"+url.PathEscape(id), url.Values{"force": {"1"}, "v": {"1"}}, nil, nil)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}

// Logs returns at most maxBytes of the last tail lines of stdout+stderr (a non-TTY container).
func (c *Client) Logs(ctx context.Context, id string, tail, maxBytes int) ([]byte, error) {
	resp, err := c.open(ctx, http.MethodGet, "/containers/"+url.PathEscape(id)+"/logs",
		url.Values{"stdout": {"1"}, "stderr": {"1"}, "tail": {strconv.Itoa(tail)}}, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return demux(resp.Body, maxBytes)
}

// demux reads Docker's multiplexed stream (8-byte frame headers) keeping the last maxBytes of payload; memory stays
// within 2×maxBytes whatever the frame sizes.
func demux(r io.Reader, maxBytes int) ([]byte, error) {
	if maxBytes <= 0 {
		return nil, errors.New("docker: output bound must be positive")
	}
	var out []byte
	hdr := make([]byte, 8)
	for {
		if _, err := io.ReadFull(r, hdr); errors.Is(err, io.EOF) {
			return out, nil
		} else if err != nil {
			return out, fmt.Errorf("docker: reading stream: %w", err)
		}
		n := int64(binary.BigEndian.Uint32(hdr[4:]))
		if skip := n - int64(maxBytes); skip > 0 { // only the frame's tail can survive
			if _, err := io.CopyN(io.Discard, r, skip); err != nil {
				return out, fmt.Errorf("docker: reading stream: %w", err)
			}
			n = int64(maxBytes)
		}
		var frame bytes.Buffer
		if _, err := io.CopyN(&frame, r, n); err != nil {
			return out, fmt.Errorf("docker: reading stream: %w", err)
		}
		out = append(out, frame.Bytes()...)
		if len(out) > maxBytes {
			out = append([]byte(nil), out[len(out)-maxBytes:]...)
		}
	}
}

// Stats is a one-shot usage sample of a container.
type Stats struct {
	CPUStats struct {
		CPUUsage struct {
			TotalUsage uint64 `json:"total_usage"`
		} `json:"cpu_usage"`
		SystemCPUUsage uint64 `json:"system_cpu_usage"`
		OnlineCPUs     int    `json:"online_cpus"`
	} `json:"cpu_stats"`
	MemoryStats struct {
		Usage uint64 `json:"usage"`
		Limit uint64 `json:"limit"`
	} `json:"memory_stats"`
	PidsStats struct {
		Current uint64 `json:"current"`
	} `json:"pids_stats"`
}

// Stats samples a container once.
func (c *Client) Stats(ctx context.Context, id string) (Stats, error) {
	var s Stats
	return s, c.do(ctx, http.MethodGet, "/containers/"+url.PathEscape(id)+"/stats",
		url.Values{"stream": {"0"}, "one-shot": {"1"}}, nil, &s)
}

// Exec runs cmd in a running container and returns its exit code and at most maxBytes of output. env is sent
// only in the request body (never logged, never in an error).
func (c *Client) Exec(ctx context.Context, id string, cmd, env []string, user string, maxBytes int) (int, []byte, error) {
	var created struct {
		ID string `json:"Id"`
	}
	req := map[string]any{"Cmd": cmd, "Env": env, "User": user, "AttachStdout": true, "AttachStderr": true}
	if err := c.do(ctx, http.MethodPost, "/containers/"+url.PathEscape(id)+"/exec", nil, req, &created); err != nil {
		return -1, nil, fmt.Errorf("exec in %s: %w", id, err)
	}
	resp, err := c.open(ctx, http.MethodPost, "/exec/"+url.PathEscape(created.ID)+"/start", nil, map[string]any{"Detach": false, "Tty": false})
	if err != nil {
		return -1, nil, fmt.Errorf("exec in %s: %w", id, err)
	}
	out, err := demux(resp.Body, maxBytes)
	_ = resp.Body.Close()
	if err != nil {
		return -1, out, err
	}
	// The stream can end before the daemon reaps the process: wait until it reports the exec stopped.
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		var st struct {
			Running  bool `json:"Running"`
			ExitCode int  `json:"ExitCode"`
		}
		if err := c.do(ctx, http.MethodGet, "/exec/"+url.PathEscape(created.ID)+"/json", nil, nil, &st); err != nil {
			return -1, out, fmt.Errorf("exec in %s: %w", id, err)
		}
		if !st.Running {
			return st.ExitCode, out, nil
		}
		select {
		case <-ctx.Done():
			return -1, out, fmt.Errorf("exec in %s: %w", id, ctx.Err())
		case <-tick.C:
		}
	}
}

// Top returns the command lines of a running container's processes (the daemon runs ps; nothing runs inside the
// container, so it works whatever tools the image has).
func (c *Client) Top(ctx context.Context, id string) ([]string, error) {
	var top struct {
		Titles    []string   `json:"Titles"`
		Processes [][]string `json:"Processes"`
	}
	if err := c.do(ctx, http.MethodGet, "/containers/"+url.PathEscape(id)+"/top", nil, nil, &top); err != nil {
		return nil, fmt.Errorf("processes of %s: %w", id, err)
	}
	col := slices.IndexFunc(top.Titles, func(t string) bool { return t == "CMD" || t == "COMMAND" })
	if col < 0 {
		return nil, fmt.Errorf("processes of %s: no command column", id)
	}
	out := make([]string, 0, len(top.Processes))
	for _, p := range top.Processes {
		if col < len(p) {
			out = append(out, p[col])
		}
	}
	return out, nil
}

// Volume is a named volume.
type Volume struct {
	Name   string            `json:"Name"`
	Labels map[string]string `json:"Labels"`
}

// CreateVolume creates a named volume; Docker returns an existing volume of that name unchanged, so the caller
// checks the returned labels.
func (c *Client) CreateVolume(ctx context.Context, name string, labels map[string]string) (Volume, error) {
	var v Volume
	err := c.do(ctx, http.MethodPost, "/volumes/create", nil, map[string]any{"Name": name, "Labels": labels}, &v)
	return v, err
}

// ListVolumes lists volumes carrying every label.
func (c *Client) ListVolumes(ctx context.Context, labels map[string]string) ([]Volume, error) {
	var out struct {
		Volumes []Volume `json:"Volumes"`
	}
	return out.Volumes, c.do(ctx, http.MethodGet, "/volumes", labelFilter(labels), nil, &out)
}

// InspectVolume inspects a volume.
func (c *Client) InspectVolume(ctx context.Context, name string) (Volume, error) {
	var v Volume
	return v, c.do(ctx, http.MethodGet, "/volumes/"+url.PathEscape(name), nil, nil, &v)
}

// RemoveVolume removes a volume (missing: no error).
func (c *Client) RemoveVolume(ctx context.Context, name string) error {
	err := c.do(ctx, http.MethodDelete, "/volumes/"+url.PathEscape(name), nil, nil, nil)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}

// Network is a network.
type Network struct {
	ID     string            `json:"Id"`
	Name   string            `json:"Name"`
	Labels map[string]string `json:"Labels"`
}

// CreateNetwork creates a bridge network (a taken name: ErrConflict).
func (c *Client) CreateNetwork(ctx context.Context, name string, labels map[string]string) (string, error) {
	var out struct {
		ID string `json:"Id"`
	}
	err := c.do(ctx, http.MethodPost, "/networks/create", nil,
		map[string]any{"Name": name, "Driver": "bridge", "Labels": labels, "CheckDuplicate": true}, &out)
	return out.ID, err
}

// ListNetworks lists networks carrying every label.
func (c *Client) ListNetworks(ctx context.Context, labels map[string]string) ([]Network, error) {
	var out []Network
	return out, c.do(ctx, http.MethodGet, "/networks", labelFilter(labels), nil, &out)
}

// RemoveNetwork removes a network by id (missing: no error).
func (c *Client) RemoveNetwork(ctx context.Context, id string) error {
	err := c.do(ctx, http.MethodDelete, "/networks/"+url.PathEscape(id), nil, nil, nil)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}
