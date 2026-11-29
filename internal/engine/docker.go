package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"
)

type Docker struct {
	http          *http.Client
	transport     *http.Transport
	prefix, label string
	args          []string
	previous      map[string]dockerStats
	local         bool
}

func NewDocker(ctx context.Context, dockerContext string) (*Docker, error) {
	args := []string{}
	label := "Docker"
	if dockerContext != "" {
		args = append(args, "--context", dockerContext)
		label += " / " + dockerContext
	}
	if _, err := exec.LookPath("docker"); err != nil {
		return nil, fmt.Errorf("Docker CLI is required: %w", err)
	}
	t := dockerTransport(args)
	d := &Docker{http: &http.Client{Transport: t, Timeout: 25 * time.Second}, transport: t, args: args, label: label, previous: map[string]dockerStats{}}
	var version struct {
		APIVersion string `json:"ApiVersion"`
	}
	if err := d.request(ctx, http.MethodGet, "/version", &version); err != nil {
		d.Close()
		return nil, fmt.Errorf("cannot connect to Docker (check your context and daemon): %w", err)
	}
	var major, minor int
	if _, err := fmt.Sscanf(version.APIVersion, "%d.%d", &major, &minor); err != nil || major != 1 || minor < 41 {
		d.Close()
		return nil, fmt.Errorf("Docker API 1.41 or newer is required, got %q", version.APIVersion)
	}
	d.prefix = fmt.Sprintf("/v%d.%d", major, minor)
	d.local = localEndpoint(dockerEndpoint(ctx, dockerContext))
	return d, nil
}

// dockerEndpoint resolves the daemon address the CLI will use, following the
// same precedence: an explicit context, then DOCKER_HOST, then the active context.
func dockerEndpoint(ctx context.Context, dockerContext string) string {
	if dockerContext == "" {
		if host := os.Getenv("DOCKER_HOST"); host != "" {
			return host
		}
	}
	args := []string{"context", "inspect", "--format", "{{.Endpoints.docker.Host}}"}
	if dockerContext != "" {
		args = append(args, dockerContext)
	}
	out, err := exec.CommandContext(ctx, "docker", args...).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// System describes this machine only when the engine runs on it; a remote
// engine's host cannot be measured through the Docker API.
func (d *Docker) System(context.Context) (System, error) {
	if !d.local {
		return System{}, fmt.Errorf("%w for a remote engine", ErrSystemUnavailable)
	}
	return LocalSystem()
}

func (d *Docker) Name() string { return d.label }
func (d *Docker) Close()       { d.transport.CloseIdleConnections() }

func (d *Docker) request(ctx context.Context, method, path string, result interface{}) error {
	req, err := http.NewRequestWithContext(ctx, method, "http://localhost"+d.prefix+path, nil)
	if err != nil {
		return err
	}
	resp, err := d.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		var body struct{ Message string }
		_ = json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&body)
		return fmt.Errorf("%s: %s", resp.Status, Clean(body.Message))
	}
	if result != nil {
		return json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(result)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	return nil
}

type dockerContainer struct {
	ID                   string `json:"Id"`
	Names                []string
	Image, State, Status string
	Created              int64
	Labels               map[string]string
}

type dockerCPU struct {
	CPUUsage struct {
		Total  uint64   `json:"total_usage"`
		CPUs   []uint64 `json:"percpu_usage"`
		Kernel uint64   `json:"usage_in_kernelmode"`
		User   uint64   `json:"usage_in_usermode"`
	} `json:"cpu_usage"`
	System     uint64 `json:"system_cpu_usage"`
	Online     uint64 `json:"online_cpus"`
	Throttling struct {
		Periods   uint64 `json:"periods"`
		Throttled uint64 `json:"throttled_periods"`
		Time      uint64 `json:"throttled_time"`
	} `json:"throttling_data"`
}

type dockerBlkio []struct {
	Op    string
	Value uint64
}

func (b dockerBlkio) sum() (read, write uint64) {
	for _, x := range b {
		switch strings.ToLower(x.Op) {
		case "read":
			read += x.Value
		case "write":
			write += x.Value
		}
	}
	return read, write
}

type dockerStats struct {
	Read   time.Time `json:"read"`
	CPU    dockerCPU `json:"cpu_stats"`
	Memory struct {
		Usage, Limit uint64
		Stats        map[string]uint64
	} `json:"memory_stats"`
	Networks map[string]struct {
		Rx        uint64 `json:"rx_bytes"`
		Tx        uint64 `json:"tx_bytes"`
		RxPackets uint64 `json:"rx_packets"`
		TxPackets uint64 `json:"tx_packets"`
		RxErrors  uint64 `json:"rx_errors"`
		TxErrors  uint64 `json:"tx_errors"`
		RxDropped uint64 `json:"rx_dropped"`
		TxDropped uint64 `json:"tx_dropped"`
	}
	Blkio struct {
		Bytes dockerBlkio `json:"io_service_bytes_recursive"`
		Ops   dockerBlkio `json:"io_serviced_recursive"`
	} `json:"blkio_stats"`
	Pids struct{ Current, Limit uint64 } `json:"pids_stats"`
}

func dockerMetrics(s dockerStats, previous dockerStats) Metrics {
	m := Metrics{At: s.Read, Memory: s.Memory.Usage, MemoryRaw: s.Memory.Usage, MemoryLimit: s.Memory.Limit,
		MemoryAvailable: s.Memory.Limit > 0, NetworkAvailable: len(s.Networks) > 0,
		DiskAvailable: s.Blkio.Bytes != nil, OpsAvailable: s.Blkio.Ops != nil,
		PIDs: s.Pids.Current, PIDsLimit: unlimited(s.Pids.Limit)}
	if m.At.IsZero() {
		m.At = time.Now()
	}
	memoryBreakdown(&m, s.Memory.Stats)
	cache := s.Memory.Stats["total_inactive_file"]
	if cache == 0 {
		cache = s.Memory.Stats["inactive_file"]
	}
	if cache <= m.Memory {
		m.Memory -= cache
	}
	cpus := s.CPU.Online
	if cpus == 0 {
		cpus = uint64(len(s.CPU.CPUUsage.CPUs))
	}
	m.OnlineCPUs = cpus
	if !previous.Read.IsZero() && s.CPU.System > previous.CPU.System && s.CPU.CPUUsage.Total >= previous.CPU.CPUUsage.Total && cpus > 0 {
		scale := float64(cpus) * 100 / float64(s.CPU.System-previous.CPU.System)
		m.CPU = float64(s.CPU.CPUUsage.Total-previous.CPU.CPUUsage.Total) * scale
		m.CPUAvailable = true
		u, k := s.CPU.CPUUsage, previous.CPU.CPUUsage
		if u.User >= k.User && u.Kernel >= k.Kernel && u.User+u.Kernel > 0 {
			m.CPUUser = float64(u.User-k.User) * scale
			m.CPUKernel = float64(u.Kernel-k.Kernel) * scale
			m.CPUSplit = true
		}
	}
	t, pt := s.CPU.Throttling, previous.CPU.Throttling
	throttle(&m, t.Periods, t.Throttled, t.Time, pt.Periods, pt.Throttled, !previous.Read.IsZero())
	names := make([]string, 0, len(s.Networks))
	for name := range s.Networks {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		n := s.Networks[name]
		m.Interfaces = append(m.Interfaces, Interface{Name: name, Rx: n.Rx, Tx: n.Tx, RxPackets: n.RxPackets, TxPackets: n.TxPackets,
			RxErrors: n.RxErrors, TxErrors: n.TxErrors, RxDropped: n.RxDropped, TxDropped: n.TxDropped})
		m.Rx += n.Rx
		m.Tx += n.Tx
		m.RxPackets += n.RxPackets
		m.TxPackets += n.TxPackets
		m.RxErrors += n.RxErrors
		m.TxErrors += n.TxErrors
		m.RxDropped += n.RxDropped
		m.TxDropped += n.TxDropped
	}
	m.Read, m.Write = s.Blkio.Bytes.sum()
	m.ReadOps, m.WriteOps = s.Blkio.Ops.sum()
	return m
}

func (d *Docker) HostInfo(ctx context.Context) (Host, error) {
	var info struct {
		Name, ServerVersion string
		NCPU, Images        int
		MemTotal            uint64
	}
	err := d.request(ctx, "GET", "/info", &info)
	return Host{Name: info.Name, Version: info.ServerVersion, CPUs: info.NCPU, Memory: info.MemTotal, Images: info.Images}, err
}

func (d *Docker) Snapshot(ctx context.Context) ([]Container, error) {
	var list []dockerContainer
	if err := d.request(ctx, "GET", "/containers/json?all=1", &list); err != nil {
		return nil, err
	}
	containers := make([]Container, len(list))
	next := map[string]dockerStats{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	slots := make(chan struct{}, 6)
	for i, item := range list {
		name := item.ID
		if len(item.Names) > 0 {
			name = strings.TrimPrefix(item.Names[0], "/")
		}
		containers[i] = Container{ID: item.ID, Name: name, Image: item.Image, State: item.State, Status: item.Status,
			Group: item.Labels["com.docker.compose.project"], Created: time.Unix(item.Created, 0)}
		if item.State != "running" && item.State != "paused" {
			continue
		}
		wg.Add(1)
		go func(i int, id string) {
			defer wg.Done()
			select {
			case slots <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-slots }()
			var s dockerStats
			if err := d.request(ctx, "GET", "/containers/"+url.PathEscape(id)+"/stats?stream=false&one-shot=true", &s); err != nil {
				containers[i].Metrics.Error = err.Error()
				return
			}
			containers[i].Metrics = dockerMetrics(s, d.previous[id])
			mu.Lock()
			next[id] = s
			mu.Unlock()
		}(i, item.ID)
	}
	wg.Wait()
	d.previous = next
	return containers, nil
}

type dockerInspect struct {
	ID           string `json:"Id"`
	Created      string
	RestartCount int
	Path         string
	Args         []string
	Platform     string
	Driver       string
	Config       struct {
		Image, User, WorkingDir string
	}
	State struct {
		Status    string
		Pid       int
		ExitCode  int
		OOMKilled bool
		StartedAt string
		Health    *struct {
			Status        string
			FailingStreak int
			Log           []struct {
				ExitCode int
				Output   string
			}
		}
	}
	HostConfig struct {
		RestartPolicy                         struct{ Name string }
		NanoCpus, CpuShares, CpuQuota         int64
		CpuPeriod                             int64
		CpusetCpus                            string
		Memory, MemoryReservation, MemorySwap int64
		PidsLimit                             *int64
		OomKillDisable                        *bool
		Privileged, ReadonlyRootfs            bool
		NetworkMode                           string
		CapAdd                                []string
		LogConfig                             struct{ Type string }
	}
	Mounts []struct {
		Source, Destination string
		RW                  bool
	}
	NetworkSettings struct {
		Networks map[string]struct{ IPAddress string }
		Ports    map[string][]struct{ HostIP, HostPort string }
	}
}

func dockerLimits(x dockerInspect) []string {
	h := x.HostConfig
	cpu := "unlimited"
	switch {
	case h.NanoCpus > 0:
		cpu = fmt.Sprintf("%.2f CPUs", float64(h.NanoCpus)/1e9)
	case h.CpuQuota > 0:
		period := h.CpuPeriod
		if period <= 0 {
			period = 100000
		}
		cpu = fmt.Sprintf("%.2f CPUs (quota %d / period %d µs)", float64(h.CpuQuota)/float64(period), h.CpuQuota, period)
	}
	if h.CpusetCpus != "" {
		cpu += ", pinned to CPUs " + h.CpusetCpus
	}
	if h.CpuShares > 0 && h.CpuShares != 1024 {
		cpu += fmt.Sprintf(", weight %d shares", h.CpuShares)
	}
	memory := "unlimited"
	if h.Memory > 0 {
		memory = Bytes(float64(h.Memory))
	}
	if h.MemoryReservation > 0 {
		memory += ", soft limit " + Bytes(float64(h.MemoryReservation))
	}
	swap := "default (same as memory limit)"
	switch {
	case h.MemorySwap < 0:
		swap = "unlimited"
	case h.MemorySwap > 0 && h.Memory > 0:
		swap = Bytes(float64(h.MemorySwap-h.Memory)) + " beyond memory"
	case h.Memory == 0:
		swap = "unlimited"
	}
	pids := "unlimited"
	if h.PidsLimit != nil && *h.PidsLimit > 0 {
		pids = fmt.Sprint(*h.PidsLimit)
	}
	oom := "enabled"
	if h.OomKillDisable != nil && *h.OomKillDisable {
		oom = "disabled"
	}
	return []string{"CPU: " + cpu, "Memory: " + memory, "Swap: " + swap, "PIDs: " + pids, "OOM killer: " + oom}
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func dockerRuntime(x dockerInspect) []string {
	user := x.Config.User
	if user == "" {
		user = "image default (usually root)"
	}
	lines := []string{"User: " + user, "Working dir: " + value(x.Config.WorkingDir, "/"),
		"Network mode: " + value(x.HostConfig.NetworkMode, "default"), "Log driver: " + value(x.HostConfig.LogConfig.Type, "default"),
		"Platform: " + value(x.Platform, "unknown") + ", storage " + value(x.Driver, "unknown"),
		"Privileged: " + yesNo(x.HostConfig.Privileged), "Read-only root filesystem: " + yesNo(x.HostConfig.ReadonlyRootfs)}
	if len(x.HostConfig.CapAdd) > 0 {
		lines = append(lines, "Added capabilities: "+strings.Join(x.HostConfig.CapAdd, ", "))
	}
	if x.State.Status != "running" && x.State.Status != "paused" {
		lines = append(lines, fmt.Sprintf("Last exit code: %d", x.State.ExitCode))
	}
	if x.State.OOMKilled {
		lines = append(lines, "OOM killed: yes, the kernel killed this container for exceeding its memory limit")
	}
	if h := x.State.Health; h != nil {
		line := fmt.Sprintf("Health checks: %s, failing streak %d", h.Status, h.FailingStreak)
		if n := len(h.Log); n > 0 {
			out := strings.TrimSpace(strings.SplitN(Clean(h.Log[n-1].Output), "\n", 2)[0])
			if len(out) > 100 {
				out = out[:100] + "…"
			}
			line += fmt.Sprintf("; last exit %d", h.Log[n-1].ExitCode)
			if out != "" {
				line += ": " + out
			}
		}
		lines = append(lines, line)
	}
	return lines
}

func value(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

func (d *Docker) Inspect(ctx context.Context, id string) (Details, error) {
	var x dockerInspect
	err := d.request(ctx, "GET", "/containers/"+url.PathEscape(id)+"/json", &x)
	if err != nil {
		return Details{}, err
	}
	info := Details{ID: id, Image: x.Config.Image, Created: x.Created, Started: x.State.StartedAt,
		PID: x.State.Pid, Restarts: x.RestartCount, RestartPolicy: x.HostConfig.RestartPolicy.Name,
		Command: strings.Join(append([]string{x.Path}, x.Args...), " "),
		Limits:  dockerLimits(x), Runtime: dockerRuntime(x)}
	if x.State.Health != nil {
		info.Health = x.State.Health.Status
	}
	for _, m := range x.Mounts {
		mode := "ro"
		if m.RW {
			mode = "rw"
		}
		info.Mounts = append(info.Mounts, m.Source+" -> "+m.Destination+" ("+mode+")")
	}
	for name, n := range x.NetworkSettings.Networks {
		info.Networks = append(info.Networks, name+" "+n.IPAddress)
	}
	for port, bindings := range x.NetworkSettings.Ports {
		if len(bindings) == 0 {
			info.Ports = append(info.Ports, port+" (not published)")
		}
		for _, b := range bindings {
			info.Ports = append(info.Ports, b.HostIP+":"+b.HostPort+" -> "+port)
		}
	}
	sort.Strings(info.Networks)
	sort.Strings(info.Ports)
	return info, nil
}

func (d *Docker) Actions(c Container) []string {
	switch c.State {
	case "running":
		return []string{"stop", "restart", "pause"}
	case "paused":
		return []string{"unpause"}
	case "created", "exited":
		return []string{"start", "delete"}
	case "dead":
		return []string{"delete"}
	}
	return nil
}

func (d *Docker) Action(ctx context.Context, id, action string) error {
	if err := validID(id); err != nil {
		return err
	}
	method, path := "POST", "/containers/"+url.PathEscape(id)+"/"+action
	switch action {
	case "start", "pause", "unpause":
	case "stop", "restart":
		path += "?t=10"
	case "delete":
		method, path = "DELETE", "/containers/"+url.PathEscape(id)+"?force=false&v=false"
	default:
		return fmt.Errorf("unsupported action %q", action)
	}
	return d.request(ctx, method, path, nil)
}

func (d *Docker) cli(ctx context.Context, id string, args ...string) (string, error) {
	if err := validID(id); err != nil {
		return "", err
	}
	b, err := run(ctx, "docker", append(append(append([]string{}, d.args...), args...), id)...)
	return Clean(string(b)), err
}
func (d *Docker) Logs(ctx context.Context, id string) (string, error) {
	// Logs written to stderr are also container output, not CLI diagnostics.
	if err := validID(id); err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, "docker", append(append([]string{}, d.args...), "logs", "--tail", "200", "--timestamps", id)...)
	out := &cappedBuffer{limit: 1 << 20}
	cmd.Stdout, cmd.Stderr = out, out
	err := cmd.Run()
	return Clean(out.String()), err
}
func (d *Docker) Processes(ctx context.Context, id string) (string, error) {
	return d.cli(ctx, id, "top")
}
func (d *Docker) Shell(ctx context.Context, id, shell string) (*exec.Cmd, error) {
	if err := validID(id); err != nil {
		return nil, err
	}
	return exec.CommandContext(ctx, "docker", append(append([]string{}, d.args...), "exec", "-it", id, shell)...), nil
}
