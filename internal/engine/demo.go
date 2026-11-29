package engine

import (
	"context"
	"fmt"
	"math"
	"os/exec"
	"time"
)

type Demo struct {
	Tick    int
	cpuBusy uint64
}

func (d *Demo) Name() string { return "DEMO / simulated metrics" }
func (d *Demo) Close()       {}
func (d *Demo) Snapshot(context.Context) ([]Container, error) {
	d.Tick++
	d.cpuBusy += uint64(d.busyFraction() * 800)
	names := []string{"gateway", "api", "postgres", "redis", "worker", "backup"}
	images := []string{"nginx:alpine", "app:latest", "postgres:17", "redis:7", "worker:latest", "restic:latest"}
	result := make([]Container, len(names))
	for i, name := range names {
		result[i] = Container{ID: fmt.Sprintf("demo-%d", i), Name: name, Image: images[i], Group: "example-stack",
			State: "running", Status: "Up 3 hours (healthy)", Created: time.Now().Add(-3 * time.Hour)}
		if name == "backup" {
			result[i].State, result[i].Status = "exited", "Exited (0)"
			continue
		}
		x := float64(d.Tick + i*9)
		usage := float64(120+i*45) + 40*math.Sin(x/8)
		result[i].Metrics = Metrics{At: time.Unix(int64(d.Tick), 0), CPU: 20 + 18*math.Sin(x/4), CPUAvailable: true,
			Memory: uint64(usage * 1024 * 1024), MemoryLimit: 1024 * 1024 * 1024, MemoryAvailable: true,
			Rx: uint64(d.Tick*130000 + i*42000), Tx: uint64(d.Tick*74000 + i*21000),
			Read: uint64(d.Tick * 52000), Write: uint64(d.Tick * 28000),
			NetworkAvailable: true, DiskAvailable: true, PIDs: uint64(8 + i*3), PIDsLimit: 512, OnlineCPUs: 8}
		m := &result[i].Metrics
		m.MemoryRaw = m.Memory + 48<<20
		m.CPUUser, m.CPUKernel, m.CPUSplit = m.CPU*0.7, m.CPU*0.3, true
		m.Throttled, m.ThrottledTime, m.ThrottleQuota = math.Max(0, 6*math.Sin(x/5)), uint64(d.Tick)*4e7, i == 1
		m.Anon, m.File, m.BreakdownOK = m.Memory, 48<<20, true
		m.PageFaults, m.MajorFaults, m.FaultsAvailable = uint64(d.Tick*900+i*5000), uint64(d.Tick*3+i), true
		m.RxPackets, m.TxPackets = m.Rx/900, m.Tx/700
		m.RxDropped = uint64(d.Tick / 20)
		m.ReadOps, m.WriteOps, m.OpsAvailable = m.Read/4096, m.Write/4096, true
		m.Interfaces = []Interface{{Name: "eth0", Rx: m.Rx, Tx: m.Tx, RxPackets: m.RxPackets, TxPackets: m.TxPackets, RxDropped: m.RxDropped}}
	}
	return result, nil
}
func (d *Demo) Inspect(_ context.Context, id string) (Details, error) {
	return Details{ID: id, Image: "example:latest", Health: "healthy", PID: 1248, RestartPolicy: "unless-stopped",
		Ports: []string{"0.0.0.0:8080 -> 80/tcp"}, Networks: []string{"example-stack 172.18.0.2"},
		Mounts: []string{"example-data -> /data (rw)"}, Command: "/app/server",
		Limits: []string{"CPU: 2.00 CPUs", "Memory: 1.0 GiB", "Swap: default (same as memory limit)", "PIDs: 512", "OOM killer: enabled"},
		Runtime: []string{"User: app", "Working dir: /app", "Network mode: example-stack", "Log driver: json-file",
			"Platform: linux, storage overlay2", "Privileged: no", "Read-only root filesystem: yes",
			"Health checks: healthy, failing streak 0; last exit 0: ok"}}, nil
}
func (d *Demo) HostInfo(context.Context) (Host, error) {
	return Host{Name: "demo-host", Version: "simulated", CPUs: 8, Memory: 16 << 30, Images: 12}, nil
}
func (d *Demo) busyFraction() float64 { return 0.35 + 0.2*math.Sin(float64(d.Tick)/6) }

func (d *Demo) System(context.Context) (System, error) {
	t := uint64(d.Tick)
	busy := d.busyFraction()
	return System{At: time.Unix(int64(d.Tick), 0), Hostname: "demo-host", CPUs: 8,
		CPUBusy: d.cpuBusy, CPUTotal: t * 800, MemTotal: 16 << 30, MemAvailable: 9<<30 + t%40<<24,
		SwapTotal: 4 << 30, SwapFree: 3 << 30, Load: [3]float64{2.4 + busy, 2.1, 1.7},
		Uptime: 62*time.Hour + time.Duration(d.Tick)*time.Second, Rx: t * 2_400_000, Tx: t * 610_000}, nil
}
func (d *Demo) Actions(Container) []string { return nil }
func (d *Demo) Action(context.Context, string, string) error {
	return fmt.Errorf("demo mode cannot change containers")
}
func (d *Demo) Logs(context.Context, string) (string, error) {
	return "DEMO LOGS\n2026-11-29T14:00:01Z server listening on :8080\n2026-11-29T14:00:02Z GET /health 200 1ms\n2026-11-29T14:00:03Z worker completed job 42\n", nil
}
func (d *Demo) Processes(context.Context, string) (string, error) {
	return "DEMO PROCESSES\nPID     USER    COMMAND\n1248    app     /app/server\n1254    app     worker --queue default\n", nil
}
func (d *Demo) Shell(context.Context, string, string) (*exec.Cmd, error) {
	return nil, fmt.Errorf("no shell in demo mode")
}
