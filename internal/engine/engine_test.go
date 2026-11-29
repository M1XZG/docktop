package engine

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPercentAndRate(t *testing.T) {
	if got := Percent(25, 100); got != 25 {
		t.Fatalf("Percent(25,100) = %v, want 25", got)
	}
	if got := Percent(25, 0); got != 0 {
		t.Fatalf("Percent with no limit = %v, want 0", got)
	}
	if got := Rate(3<<20, 1<<20, 2); got != 1<<20 {
		t.Fatalf("rate = %v, want %d", got, 1<<20)
	}
	if got := Rate(1, 2, 1); got != 0 {
		t.Fatalf("counter reset rate = %v, want 0", got)
	}
}

func decodeDockerStats(t *testing.T, payload string) dockerStats {
	t.Helper()
	var s dockerStats
	if err := json.Unmarshal([]byte(payload), &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestDockerMetricsFromRawCounters(t *testing.T) {
	base := decodeDockerStats(t, `{"read":"2026-01-01T00:00:01Z","cpu_stats":{"cpu_usage":{"total_usage":100000000,"usage_in_usermode":60000000,"usage_in_kernelmode":40000000},"system_cpu_usage":1000000000,"online_cpus":4}}`)
	// cgroup v2 shape: no io_serviced_recursive, no swap key, unlimited PIDs.
	next := decodeDockerStats(t, `{"read":"2026-01-01T00:00:02Z",
		"cpu_stats":{"cpu_usage":{"total_usage":350000000,"usage_in_usermode":260000000,"usage_in_kernelmode":90000000},"system_cpu_usage":2000000000,"online_cpus":4,"throttling_data":{"periods":0}},
		"memory_stats":{"usage":90,"limit":100,"stats":{"inactive_file":20,"anon":60,"file":30,"pgfault":500,"pgmajfault":7}},
		"networks":{"eth1":{"rx_bytes":100,"tx_bytes":200,"rx_packets":1,"tx_packets":2,"rx_dropped":3},"eth0":{"rx_bytes":800,"tx_bytes":500,"rx_packets":10,"tx_packets":20,"tx_errors":4}},
		"blkio_stats":{"io_service_bytes_recursive":[{"op":"read","value":12},{"op":"write","value":34}],"io_serviced_recursive":null},
		"pids_stats":{"current":14,"limit":18446744073709551615}}`)

	got := dockerMetrics(next, base.sample())
	if !got.CPUAvailable || got.CPU != 100 {
		t.Errorf("CPU = %v (available %v), want 100%%", got.CPU, got.CPUAvailable)
	}
	if !got.CPUSplit || got.CPUUser != 80 || got.CPUKernel != 20 || got.OnlineCPUs != 4 {
		t.Errorf("CPU split = %v user / %v kernel on %d CPUs (available %v), want 80 / 20 on 4", got.CPUUser, got.CPUKernel, got.OnlineCPUs, got.CPUSplit)
	}
	if got.ThrottleQuota {
		t.Error("throttling should not be reported without a CPU quota")
	}
	if got.Memory != 70 || got.MemoryRaw != 90 || got.MemoryLimit != 100 || !got.MemoryAvailable {
		t.Errorf("memory = %d working / %d raw / %d limit", got.Memory, got.MemoryRaw, got.MemoryLimit)
	}
	if !got.BreakdownOK || got.Anon != 60 || got.File != 30 || got.SwapAvailable {
		t.Errorf("breakdown = anon %d file %d (ok %v), swap available %v", got.Anon, got.File, got.BreakdownOK, got.SwapAvailable)
	}
	if !got.FaultsAvailable || got.PageFaults != 500 || got.MajorFaults != 7 {
		t.Errorf("faults = %d / %d (available %v)", got.PageFaults, got.MajorFaults, got.FaultsAvailable)
	}
	if !got.NetworkAvailable || got.Rx != 900 || got.Tx != 700 || got.RxPackets != 11 || got.TxPackets != 22 || got.RxDropped != 3 || got.TxErrors != 4 {
		t.Errorf("network totals = %+v", got)
	}
	if len(got.Interfaces) != 2 || got.Interfaces[0].Name != "eth0" || got.Interfaces[1].Rx != 100 {
		t.Errorf("interfaces should be sorted with their own counters: %+v", got.Interfaces)
	}
	if !got.DiskAvailable || got.Read != 12 || got.Write != 34 || got.OpsAvailable {
		t.Errorf("disk = %d / %d (available %v), ops available %v", got.Read, got.Write, got.DiskAvailable, got.OpsAvailable)
	}
	if got.PIDs != 14 || got.PIDsLimit != 0 {
		t.Errorf("PIDs = %d / limit %d, want 14 / unlimited (0)", got.PIDs, got.PIDsLimit)
	}
}

func TestDockerThrottlingSwapAndOpsOnCgroupV1(t *testing.T) {
	base := decodeDockerStats(t, `{"read":"2026-01-01T00:00:01Z","cpu_stats":{"throttling_data":{"periods":100,"throttled_periods":10,"throttled_time":5}}}`)
	next := decodeDockerStats(t, `{"read":"2026-01-01T00:00:02Z",
		"cpu_stats":{"throttling_data":{"periods":200,"throttled_periods":35,"throttled_time":900}},
		"memory_stats":{"usage":50,"limit":100,"stats":{"total_rss":20,"total_cache":25,"total_swap":8,"total_pgfault":3,"total_pgmajfault":1}},
		"blkio_stats":{"io_serviced_recursive":[{"op":"Read","value":5},{"op":"Write","value":6},{"op":"Total","value":11}]},
		"pids_stats":{"current":2,"limit":64}}`)
	got := dockerMetrics(next, base.sample())
	if !got.ThrottleQuota || got.Throttled != 25 || got.ThrottledTime != 900 {
		t.Errorf("throttled = %v%% / %d ns (quota %v), want 25%% / 900", got.Throttled, got.ThrottledTime, got.ThrottleQuota)
	}
	if !got.BreakdownOK || got.Anon != 20 || got.File != 25 || !got.SwapAvailable || got.Swap != 8 {
		t.Errorf("v1 breakdown = anon %d file %d swap %d (%v/%v)", got.Anon, got.File, got.Swap, got.BreakdownOK, got.SwapAvailable)
	}
	if !got.OpsAvailable || got.ReadOps != 5 || got.WriteOps != 6 || got.PIDsLimit != 64 {
		t.Errorf("ops = %d / %d (available %v), PID limit %d", got.ReadOps, got.WriteOps, got.OpsAvailable, got.PIDsLimit)
	}
}

func TestDockerLimitsAndRuntimeFromInspect(t *testing.T) {
	var x dockerInspect
	if err := json.Unmarshal([]byte(`{"State":{"Status":"exited","ExitCode":137,"OOMKilled":true,
		"Health":{"Status":"unhealthy","FailingStreak":3,"Log":[{"ExitCode":1,"Output":"connection refused\nmore"}]}},
		"HostConfig":{"NanoCpus":1500000000,"CpusetCpus":"0-1","Memory":536870912,"MemorySwap":-1,"PidsLimit":100,"ReadonlyRootfs":true,"CapAdd":["NET_ADMIN"]}}`), &x); err != nil {
		t.Fatal(err)
	}
	limits := strings.Join(dockerLimits(x), "|")
	for _, want := range []string{"CPU: 1.50 CPUs, pinned to CPUs 0-1", "Memory: 512.0 MiB", "Swap: unlimited", "PIDs: 100", "OOM killer: enabled"} {
		if !strings.Contains(limits, want) {
			t.Errorf("limits %q missing %q", limits, want)
		}
	}
	runtime := strings.Join(dockerRuntime(x), "|")
	for _, want := range []string{"Read-only root filesystem: yes", "Added capabilities: NET_ADMIN", "Last exit code: 137", "OOM killed: yes",
		"unhealthy, failing streak 3; last exit 1: connection refused|"} {
		if !strings.Contains(runtime+"|", want) {
			t.Errorf("runtime %q missing %q", runtime, want)
		}
	}
}

func TestCountAddsThousandsSeparators(t *testing.T) {
	for in, want := range map[uint64]string{0: "0", 999: "999", 1000: "1,000", 1575367: "1,575,367"} {
		if got := Count(in); got != want {
			t.Errorf("Count(%d) = %q, want %q", in, got, want)
		}
	}
}

func TestDockerCPUCounterResetRemainsUnavailable(t *testing.T) {
	base := cpuSample{at: time.Unix(1, 0), total: 10, system: 100}
	for _, counters := range [][2]uint64{{12, 100}, {9, 110}} {
		next := dockerStats{Read: time.Unix(2, 0)}
		next.CPU.Online, next.CPU.CPUUsage.Total, next.CPU.System = 2, counters[0], counters[1]
		if dockerMetrics(next, base).CPUAvailable {
			t.Errorf("CPU available after invalid counter delta: %v", counters)
		}
	}
}

func TestDockerCPUFallsBackToPerCPUUsageCount(t *testing.T) {
	base := dockerStats{Read: time.Unix(1, 0)}
	base.CPU.System = 1_000_000_000
	base.CPU.Online = 0
	base.CPU.CPUUsage.CPUs = []uint64{1, 2}
	next := base
	next.Read = time.Unix(2, 0)
	next.CPU.System = 2_000_000_000
	next.CPU.CPUUsage.Total = 250_000_000
	got := dockerMetrics(next, base.sample())
	if !got.CPUAvailable || got.CPU != 50 {
		t.Fatalf("CPU = %v (available %v), want 50%% from two per-CPU counters", got.CPU, got.CPUAvailable)
	}
}

func TestRuncStatsDecodeAndCalculateMetrics(t *testing.T) {
	const payload = `{"type":"stats","id":"worker","data":{"cpu":{"usage":{"total":500000000,"user":300000000,"kernel":200000000}},"memory":{"usage":{"usage":1000,"limit":10000},"raw":{"total_inactive_file":100}},"pids":{"current":3,"limit":50},"blkio":{"ioServiceBytesRecursive":[{"op":"Read","value":70},{"op":"Write","value":30}]}}}`
	var current runcEvent
	if err := json.Unmarshal([]byte(payload), &current); err != nil {
		t.Fatal(err)
	}
	if current.Type != "stats" || current.Data.Pids.Current != 3 || len(current.Data.Blkio.Bytes) != 2 {
		t.Fatalf("decoded runC event incorrectly: %#v", current)
	}
	current.At = time.Unix(2, 0)
	previous := runcEvent{At: time.Unix(0, 0)}
	previous.Data.CPU.Usage.Total = 100_000_000
	previous.Data.CPU.Usage.User = 100_000_000
	got := runcMetrics(current, previous.sample())
	if !got.CPUSplit || got.CPUUser != 10 || got.CPUKernel != 10 || got.PIDsLimit != 50 {
		t.Errorf("runC split = %v / %v (available %v), PID limit %d", got.CPUUser, got.CPUKernel, got.CPUSplit, got.PIDsLimit)
	}
	if !got.CPUAvailable || got.CPU != 20 {
		t.Errorf("runC CPU = %v (available %v), want 20%%", got.CPU, got.CPUAvailable)
	}
	if got.Memory != 900 || got.MemoryLimit != 10000 || got.PIDs != 3 {
		t.Errorf("runC memory/PIDs = %d / %d / %d", got.Memory, got.MemoryLimit, got.PIDs)
	}
	if !got.DiskAvailable || got.Read != 70 || got.Write != 30 {
		t.Errorf("runC disk = %d / %d (available %v)", got.Read, got.Write, got.DiskAvailable)
	}
}

func TestCappedBufferDrainsStream(t *testing.T) {
	b := &cappedBuffer{limit: 5}
	n, err := io.Copy(b, io.LimitReader(strings.NewReader("firstsecond"), 11))
	if err != nil || n != 11 || b.buf.String() != "first" {
		t.Fatalf("copied %d bytes, retained %q: %v", n, b.buf.String(), err)
	}
}

func TestCancelledSnapshotKeepsBaseline(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	history := map[string]cpuSample{"api": {total: 10}}
	rows, err := collect(ctx, []Container{{ID: "api", State: "paused"}}, &history, func(_ string, prev cpuSample) (Metrics, cpuSample, error) {
		cancel()
		return Metrics{}, cpuSample{total: prev.total + 1}, nil
	})
	if err != context.Canceled || rows != nil || history["api"].total != 10 {
		t.Fatalf("cancelled poll returned %v, %v; baseline now %v", rows, err, history)
	}
}

func TestDemoSystemReadsDoNotAdvanceCPU(t *testing.T) {
	d := &Demo{}
	ctx := context.Background()
	d.Snapshot(ctx)
	a, _ := d.System(ctx)
	b, _ := d.System(ctx)
	if a.CPUBusy == 0 || a.CPUBusy != b.CPUBusy || a.CPUTotal != b.CPUTotal {
		t.Fatalf("repeated reads returned different CPU samples: %v, %v", a, b)
	}
}

func TestIdentifierValidation(t *testing.T) {
	for _, id := range []string{"abc123", "compose_service-1.0", "_internal"} {
		if err := validID(id); err != nil {
			t.Errorf("%q rejected: %v", id, err)
		}
	}
	for _, id := range []string{"", "../etc", "id;touch /tmp/x", "a/b"} {
		if err := validID(id); err == nil {
			t.Errorf("%q should be rejected", id)
		}
	}
}

func TestCleanRemovesTerminalControls(t *testing.T) {
	got := Clean("\x1b[31mred\x1b[0m\x00\x1b]0;title\x07")
	if got != "red" || strings.ContainsAny(got, "\x1b\x00") {
		t.Fatalf("Clean returned %q", got)
	}
}

func TestReadProcParsesHostCounters(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"stat":    "cpu  100 5 50 800 20 3 2 0 7 0\ncpu0 50 2 25 400 10 1 1 0 0 0\ncpu1 50 3 25 400 10 2 1 0 0 0\nintr 1 2\n",
		"meminfo": "MemTotal:       16384000 kB\nMemFree:         1000 kB\nMemAvailable:    8192000 kB\nSwapTotal:       2048000 kB\nSwapFree:        1024000 kB\n",
		"loadavg": "0.50 0.40 0.30 1/200 999\n",
		"uptime":  "90061.52 1000.00\n",
		"net/dev": "Inter-|   Receive\n face |bytes packets errs drop fifo frame compressed multicast|bytes\n" +
			"    lo: 9999 1 0 0 0 0 0 0 9999 1 0 0 0 0 0 0\n  eth0: 1000 10 0 0 0 0 0 0 400 4 0 0 0 0 0 0\n" +
			"wlan0: 24 1 0 0 0 0 0 0 6 1 0 0 0 0 0 0\nveth12ab: 5555 1 0 0 0 0 0 0 5555 1 0 0 0 0 0 0\ndocker0: 7 1 0 0 0 0 0 0 7 1 0 0 0 0 0 0\n",
	}
	if err := os.Mkdir(filepath.Join(root, "net"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s, err := readProc(root)
	if err != nil {
		t.Fatal(err)
	}
	if s.CPUs != 2 || s.CPUTotal != 980 || s.CPUBusy != 160 {
		t.Errorf("cpu: %d CPUs, busy %d of %d", s.CPUs, s.CPUBusy, s.CPUTotal)
	}
	if s.MemTotal != 16384000*1024 || s.MemAvailable != 8192000*1024 || s.SwapTotal-s.SwapFree != 1024000*1024 {
		t.Errorf("memory: %+v", s)
	}
	if s.Load != [3]float64{0.5, 0.4, 0.3} || s.Uptime != 90061*time.Second {
		t.Errorf("load %v uptime %v", s.Load, s.Uptime)
	}
	if s.Rx != 1024 || s.Tx != 406 {
		t.Errorf("net should skip lo, veth and docker0: rx %d tx %d", s.Rx, s.Tx)
	}
}

func TestLocalEndpoint(t *testing.T) {
	for host, want := range map[string]bool{"unix:///var/run/docker.sock": true, "npipe:////./pipe/docker_engine": true,
		"ssh://me@box": false, "tcp://10.0.0.5:2376": false, "": false} {
		if got := localEndpoint(host); got != want {
			t.Errorf("localEndpoint(%q) = %v, want %v", host, got, want)
		}
	}
}
