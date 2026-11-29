package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"
)

type Runc struct {
	args     []string
	previous map[string]runcEvent
}

func NewRunc(root string) (*Runc, error) {
	if runtime.GOOS != "linux" {
		return nil, fmt.Errorf("runC is available on Linux only")
	}
	if _, err := exec.LookPath("runc"); err != nil {
		return nil, fmt.Errorf("runC binary is required: %w", err)
	}
	args := []string{}
	if root != "" {
		args = append(args, "--root", root)
	}
	return &Runc{args: args, previous: map[string]runcEvent{}}, nil
}
func (r *Runc) Name() string                           { return "runC" }
func (r *Runc) Close()                                 {}
func (r *Runc) System(context.Context) (System, error) { return LocalSystem() }
func (r *Runc) cli(ctx context.Context, args ...string) ([]byte, error) {
	return run(ctx, "runc", append(append([]string{}, r.args...), args...)...)
}

type runcState struct {
	ID, Status, Bundle, Rootfs, Owner string
	Pid                               int
	Created                           time.Time
}
type runcEvent struct {
	Type string
	At   time.Time `json:"-"`
	Data struct {
		CPU struct {
			Usage      struct{ Total, Kernel, User uint64 }
			Throttling struct{ Periods, ThrottledPeriods, ThrottledTime uint64 }
		}
		Memory struct {
			Usage struct{ Usage, Limit uint64 }
			Swap  *struct{ Usage uint64 }
			Cache uint64
			Raw   map[string]uint64
		}
		Pids  struct{ Current, Limit uint64 }
		Blkio struct {
			Bytes []struct {
				Op    string
				Value uint64
			} `json:"ioServiceBytesRecursive"`
		}
	}
}

func runcMetrics(s, previous runcEvent) Metrics {
	m := Metrics{At: s.At, Memory: s.Data.Memory.Usage.Usage, MemoryRaw: s.Data.Memory.Usage.Usage,
		MemoryLimit: unlimited(s.Data.Memory.Usage.Limit), MemoryAvailable: true, PIDs: s.Data.Pids.Current,
		PIDsLimit: unlimited(s.Data.Pids.Limit), DiskAvailable: s.Data.Blkio.Bytes != nil}
	memoryBreakdown(&m, s.Data.Memory.Raw)
	if sw := s.Data.Memory.Swap; sw != nil && !m.SwapAvailable && sw.Usage >= s.Data.Memory.Usage.Usage {
		// cgroup v1 reports memory+swap combined; v2 reports swap alone.
		m.Swap, m.SwapAvailable = sw.Usage-s.Data.Memory.Usage.Usage, true
	}
	t, pt := s.Data.CPU.Throttling, previous.Data.CPU.Throttling
	throttle(&m, t.Periods, t.ThrottledPeriods, t.ThrottledTime, pt.Periods, pt.ThrottledPeriods, !previous.At.IsZero())
	cache := s.Data.Memory.Raw["total_inactive_file"]
	if cache == 0 {
		cache = s.Data.Memory.Raw["inactive_file"]
	}
	if cache <= m.Memory {
		m.Memory -= cache
	}
	if !previous.At.IsZero() && s.Data.CPU.Usage.Total >= previous.Data.CPU.Usage.Total && s.At.After(previous.At) {
		seconds := s.At.Sub(previous.At).Seconds()
		u, p := s.Data.CPU.Usage, previous.Data.CPU.Usage
		m.CPU = Rate(u.Total, p.Total, seconds) / 1e7
		m.CPUAvailable = true
		if u.User >= p.User && u.Kernel >= p.Kernel && u.User+u.Kernel > 0 {
			m.CPUUser, m.CPUKernel, m.CPUSplit = Rate(u.User, p.User, seconds)/1e7, Rate(u.Kernel, p.Kernel, seconds)/1e7, true
		}
	}
	for _, b := range s.Data.Blkio.Bytes {
		switch strings.ToLower(b.Op) {
		case "read":
			m.Read += b.Value
		case "write":
			m.Write += b.Value
		}
	}
	return m
}

func (r *Runc) Snapshot(ctx context.Context) ([]Container, error) {
	data, err := r.cli(ctx, "list", "--format", "json")
	if err != nil {
		return nil, err
	}
	var list []runcState
	if err = json.Unmarshal(data, &list); err != nil {
		return nil, err
	}
	result := make([]Container, len(list))
	next := map[string]runcEvent{}
	var wg sync.WaitGroup
	var mu sync.Mutex
	slots := make(chan struct{}, 6)
	for i, s := range list {
		image := s.Rootfs
		if image == "" {
			image = "OCI bundle (runC)"
		}
		result[i] = Container{ID: s.ID, Name: s.ID, Image: image, Group: s.Bundle, State: s.Status, Status: s.Status, Created: s.Created}
		if s.Status != "running" && s.Status != "paused" {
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
			if e := validID(id); e != nil {
				result[i].Metrics.Error = e.Error()
				return
			}
			b, e := r.cli(ctx, "events", "--stats", id)
			var s runcEvent
			if e == nil {
				e = json.Unmarshal(b, &s)
			}
			if e == nil && s.Type != "stats" {
				e = fmt.Errorf("runC did not return a stats event")
			}
			if e != nil {
				result[i].Metrics.Error = e.Error()
				return
			}
			s.At = time.Now()
			result[i].Metrics = runcMetrics(s, r.previous[id])
			mu.Lock()
			next[id] = s
			mu.Unlock()
		}(i, s.ID)
	}
	wg.Wait()
	r.previous = next
	return result, nil
}
func (r *Runc) Inspect(ctx context.Context, id string) (Details, error) {
	if err := validID(id); err != nil {
		return Details{}, err
	}
	b, err := r.cli(ctx, "state", id)
	if err != nil {
		return Details{}, err
	}
	var s runcState
	if err = json.Unmarshal(b, &s); err != nil {
		return Details{}, err
	}
	return Details{ID: id, Image: s.Rootfs, Created: s.Created.Format(time.RFC3339), PID: s.Pid,
		Mounts: []string{"OCI bundle: " + s.Bundle}, Command: "Managed directly by runC"}, nil
}
func (r *Runc) Actions(c Container) []string {
	switch c.State {
	case "running":
		return []string{"stop", "pause"}
	case "paused":
		return []string{"unpause"}
	case "created":
		return []string{"start", "delete"}
	case "stopped":
		return []string{"delete"}
	}
	return nil
}
func (r *Runc) Action(ctx context.Context, id, action string) error {
	if err := validID(id); err != nil {
		return err
	}
	args := []string{}
	switch action {
	case "stop":
		args = []string{"kill", id, "TERM"}
	case "unpause":
		args = []string{"resume", id}
	case "start", "pause", "delete":
		args = []string{action, id}
	default:
		return fmt.Errorf("runC does not support %q", action)
	}
	_, err := r.cli(ctx, args...)
	return err
}
func (r *Runc) Logs(context.Context, string) (string, error) {
	return "", fmt.Errorf("runC has no managed log store; view the workload's log files outside docktop")
}
func (r *Runc) Processes(ctx context.Context, id string) (string, error) {
	if err := validID(id); err != nil {
		return "", err
	}
	b, err := r.cli(ctx, "ps", id)
	return Clean(string(b)), err
}
func (r *Runc) Shell(ctx context.Context, id, shell string) (*exec.Cmd, error) {
	if err := validID(id); err != nil {
		return nil, err
	}
	return exec.CommandContext(ctx, "runc", append(append([]string{}, r.args...), "exec", "--tty", id, shell)...), nil
}
