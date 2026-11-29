package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"runtime"
	"time"
)

type Runc struct {
	args     []string
	previous map[string]cpuSample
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
	return &Runc{args: args}, nil
}
func (r *Runc) Name() string                           { return "runC" }
func (r *Runc) Close()                                 {}
func (r *Runc) System(context.Context) (System, error) { return LocalSystem() }
func (r *Runc) cli(ctx context.Context, args ...string) ([]byte, error) {
	return run(ctx, "runc", append(append([]string{}, r.args...), args...)...)
}

type runcState struct {
	ID, Status, Bundle, Rootfs string
	Pid                        int
	Created                    time.Time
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
			Raw   map[string]uint64
		}
		Pids  struct{ Current, Limit uint64 }
		Blkio struct {
			Bytes blockIO `json:"ioServiceBytesRecursive"`
		}
	}
}

func (s *runcEvent) sample() cpuSample {
	u, t := s.Data.CPU.Usage, s.Data.CPU.Throttling
	return cpuSample{at: s.At, total: u.Total, user: u.User, kernel: u.Kernel, periods: t.Periods, throttled: t.ThrottledPeriods}
}

func runcMetrics(s runcEvent, previous cpuSample) Metrics {
	m := Metrics{At: s.At, Memory: s.Data.Memory.Usage.Usage, MemoryRaw: s.Data.Memory.Usage.Usage,
		MemoryLimit: unlimited(s.Data.Memory.Usage.Limit), MemoryAvailable: true, PIDs: s.Data.Pids.Current,
		PIDsLimit: unlimited(s.Data.Pids.Limit), DiskAvailable: s.Data.Blkio.Bytes != nil}
	memoryBreakdown(&m, s.Data.Memory.Raw)
	if sw := s.Data.Memory.Swap; sw != nil && !m.SwapAvailable && sw.Usage >= s.Data.Memory.Usage.Usage {
		// cgroup v1 reports memory+swap combined; v2 reports swap alone.
		m.Swap, m.SwapAvailable = sw.Usage-s.Data.Memory.Usage.Usage, true
	}
	t := s.Data.CPU.Throttling
	throttle(&m, t.Periods, t.ThrottledPeriods, t.ThrottledTime, previous.periods, previous.throttled, !previous.at.IsZero())
	if !previous.at.IsZero() && s.Data.CPU.Usage.Total >= previous.total && s.At.After(previous.at) {
		seconds := s.At.Sub(previous.at).Seconds()
		u := s.Data.CPU.Usage
		m.CPU = Rate(u.Total, previous.total, seconds) / 1e7
		m.CPUAvailable = true
		if u.User >= previous.user && u.Kernel >= previous.kernel && u.User+u.Kernel > 0 {
			m.CPUUser, m.CPUKernel, m.CPUSplit = Rate(u.User, previous.user, seconds)/1e7, Rate(u.Kernel, previous.kernel, seconds)/1e7, true
		}
	}
	m.Read, m.Write = s.Data.Blkio.Bytes.sum()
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
	for i, s := range list {
		image := s.Rootfs
		if image == "" {
			image = "OCI bundle (runC)"
		}
		result[i] = Container{ID: s.ID, Name: s.ID, Image: image, Group: s.Bundle, State: s.Status, Status: s.Status, Created: s.Created}
	}
	return collect(ctx, result, &r.previous, func(id string, prev cpuSample) (Metrics, cpuSample, error) {
		if err := validID(id); err != nil {
			return Metrics{}, cpuSample{}, err
		}
		b, err := r.cli(ctx, "events", "--stats", id)
		var s runcEvent
		if err == nil {
			err = json.Unmarshal(b, &s)
		}
		if err == nil && s.Type != "stats" {
			err = fmt.Errorf("runC did not return a stats event")
		}
		if err != nil {
			return Metrics{}, cpuSample{}, err
		}
		s.At = time.Now()
		return runcMetrics(s, prev), s.sample(), nil
	})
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
