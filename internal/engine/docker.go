package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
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
	return d, nil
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
		Total uint64   `json:"total_usage"`
		CPUs  []uint64 `json:"percpu_usage"`
	} `json:"cpu_usage"`
	System uint64 `json:"system_cpu_usage"`
	Online uint64 `json:"online_cpus"`
}

type dockerStats struct {
	Read   time.Time `json:"read"`
	CPU    dockerCPU `json:"cpu_stats"`
	Memory struct {
		Usage, Limit uint64
		Stats        map[string]uint64
	} `json:"memory_stats"`
	Networks map[string]struct {
		Rx uint64 `json:"rx_bytes"`
		Tx uint64 `json:"tx_bytes"`
	}
	Blkio struct {
		Bytes []struct {
			Op    string
			Value uint64
		} `json:"io_service_bytes_recursive"`
	} `json:"blkio_stats"`
	Pids struct{ Current uint64 } `json:"pids_stats"`
}

func dockerMetrics(s dockerStats, previous dockerStats) Metrics {
	m := Metrics{At: s.Read, Memory: s.Memory.Usage, MemoryLimit: s.Memory.Limit,
		MemoryAvailable: s.Memory.Limit > 0, NetworkAvailable: len(s.Networks) > 0,
		DiskAvailable: s.Blkio.Bytes != nil, PIDs: s.Pids.Current}
	if m.At.IsZero() {
		m.At = time.Now()
	}
	cache := s.Memory.Stats["total_inactive_file"]
	if cache == 0 {
		cache = s.Memory.Stats["inactive_file"]
	}
	if cache <= m.Memory {
		m.Memory -= cache
	}
	if !previous.Read.IsZero() && s.CPU.System > previous.CPU.System && s.CPU.CPUUsage.Total >= previous.CPU.CPUUsage.Total {
		cpus := s.CPU.Online
		if cpus == 0 {
			cpus = uint64(len(s.CPU.CPUUsage.CPUs))
		}
		if cpus > 0 {
			m.CPU = float64(s.CPU.CPUUsage.Total-previous.CPU.CPUUsage.Total) / float64(s.CPU.System-previous.CPU.System) * float64(cpus) * 100
			m.CPUAvailable = true
		}
	}
	for _, n := range s.Networks {
		m.Rx += n.Rx
		m.Tx += n.Tx
	}
	for _, b := range s.Blkio.Bytes {
		switch strings.ToLower(b.Op) {
		case "read":
			m.Read += b.Value
		case "write":
			m.Write += b.Value
		}
	}
	return m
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

func (d *Docker) Inspect(ctx context.Context, id string) (Details, error) {
	var x struct {
		ID           string `json:"Id"`
		Created      string
		RestartCount int
		Path         string
		Args         []string
		Config       struct{ Image string }
		State        struct {
			Pid       int
			StartedAt string
			Health    *struct{ Status string }
		}
		HostConfig struct{ RestartPolicy struct{ Name string } }
		Mounts     []struct {
			Source, Destination string
			RW                  bool
		}
		NetworkSettings struct {
			Networks map[string]struct{ IPAddress string }
			Ports    map[string][]struct{ HostIP, HostPort string }
		}
	}
	err := d.request(ctx, "GET", "/containers/"+url.PathEscape(id)+"/json", &x)
	if err != nil {
		return Details{}, err
	}
	info := Details{ID: id, Image: x.Config.Image, Created: x.Created, Started: x.State.StartedAt,
		PID: x.State.Pid, Restarts: x.RestartCount, RestartPolicy: x.HostConfig.RestartPolicy.Name,
		Command: strings.Join(append([]string{x.Path}, x.Args...), " ")}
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
