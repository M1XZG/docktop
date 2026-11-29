package engine

import (
	"encoding/json"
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

func TestDockerMetricsFromRawCounters(t *testing.T) {
	base := dockerStats{Read: time.Unix(1, 0)}
	base.CPU.System = 1_000_000_000
	base.CPU.CPUUsage.Total = 100_000_000
	base.CPU.Online = 4
	next := dockerStats{Read: time.Unix(2, 0)}
	next.CPU.System = 2_000_000_000
	next.CPU.CPUUsage.Total = 350_000_000
	next.CPU.Online = 4
	next.Memory.Usage = 90
	next.Memory.Limit = 100
	next.Memory.Stats = map[string]uint64{"total_inactive_file": 20}
	next.Networks = map[string]struct {
		Rx uint64 `json:"rx_bytes"`
		Tx uint64 `json:"tx_bytes"`
	}{"eth0": {Rx: 900, Tx: 700}}
	next.Blkio.Bytes = []struct {
		Op    string
		Value uint64
	}{{Op: "Read", Value: 12}, {Op: "Write", Value: 34}}

	got := dockerMetrics(next, base)
	if !got.CPUAvailable || got.CPU != 100 {
		t.Errorf("CPU = %v (available %v), want 100%%", got.CPU, got.CPUAvailable)
	}
	if got.Memory != 70 || got.MemoryLimit != 100 || !got.MemoryAvailable {
		t.Errorf("working set = %d / %d (available %v), want 70 / 100", got.Memory, got.MemoryLimit, got.MemoryAvailable)
	}
	if !got.NetworkAvailable || got.Rx != 900 || got.Tx != 700 {
		t.Errorf("network counters = %d / %d (available %v)", got.Rx, got.Tx, got.NetworkAvailable)
	}
	if !got.DiskAvailable || got.Read != 12 || got.Write != 34 {
		t.Errorf("disk counters = %d / %d (available %v)", got.Read, got.Write, got.DiskAvailable)
	}
}

func TestDockerCPUCounterResetRemainsUnavailable(t *testing.T) {
	got := dockerMetrics(dockerStats{Read: time.Now()}, dockerStats{Read: time.Now().Add(-time.Second)})
	if got.CPUAvailable {
		t.Fatal("CPU should be unavailable when the system counter did not advance")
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
	got := dockerMetrics(next, base)
	if !got.CPUAvailable || got.CPU != 50 {
		t.Fatalf("CPU = %v (available %v), want 50%% from two per-CPU counters", got.CPU, got.CPUAvailable)
	}
}

func TestRuncStatsDecodeAndCalculateMetrics(t *testing.T) {
	const payload = `{"type":"stats","id":"worker","data":{"cpu":{"usage":{"total":500000000}},"memory":{"usage":{"usage":1000,"limit":10000},"raw":{"total_inactive_file":100}},"pids":{"current":3},"blkio":{"ioServiceBytesRecursive":[{"op":"Read","value":70},{"op":"Write","value":30}]}}}`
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
	got := runcMetrics(current, previous)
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
