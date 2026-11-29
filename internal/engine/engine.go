package engine

import (
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

type Metrics struct {
	At               time.Time   `json:"at"`
	CPU              float64     `json:"cpu_percent"`
	CPUAvailable     bool        `json:"cpu_available"`
	CPUUser          float64     `json:"cpu_user_percent"`
	CPUKernel        float64     `json:"cpu_kernel_percent"`
	CPUSplit         bool        `json:"cpu_split_available"`
	OnlineCPUs       uint64      `json:"online_cpus,omitempty"`
	Throttled        float64     `json:"throttled_percent"`
	ThrottledTime    uint64      `json:"throttled_time_ns"`
	ThrottleQuota    bool        `json:"cpu_quota_enforced"`
	Memory           uint64      `json:"memory_bytes"`
	MemoryRaw        uint64      `json:"memory_usage_bytes"`
	MemoryLimit      uint64      `json:"memory_limit_bytes"`
	MemoryAvailable  bool        `json:"memory_available"`
	Anon             uint64      `json:"memory_anon_bytes"`
	File             uint64      `json:"memory_file_bytes"`
	BreakdownOK      bool        `json:"memory_breakdown_available"`
	Swap             uint64      `json:"swap_bytes"`
	SwapAvailable    bool        `json:"swap_available"`
	PageFaults       uint64      `json:"page_faults"`
	MajorFaults      uint64      `json:"major_page_faults"`
	FaultsAvailable  bool        `json:"page_faults_available"`
	Rx               uint64      `json:"rx_bytes"`
	Tx               uint64      `json:"tx_bytes"`
	RxPackets        uint64      `json:"rx_packets"`
	TxPackets        uint64      `json:"tx_packets"`
	RxErrors         uint64      `json:"rx_errors"`
	TxErrors         uint64      `json:"tx_errors"`
	RxDropped        uint64      `json:"rx_dropped"`
	TxDropped        uint64      `json:"tx_dropped"`
	Interfaces       []Interface `json:"interfaces,omitempty"`
	Read             uint64      `json:"read_bytes"`
	Write            uint64      `json:"write_bytes"`
	ReadOps          uint64      `json:"read_ops"`
	WriteOps         uint64      `json:"write_ops"`
	OpsAvailable     bool        `json:"io_ops_available"`
	NetworkAvailable bool        `json:"network_available"`
	DiskAvailable    bool        `json:"disk_available"`
	PIDs             uint64      `json:"pids"`
	PIDsLimit        uint64      `json:"pids_limit,omitempty"`
	Error            string      `json:"error,omitempty"`
}

type Interface struct {
	Name                 string `json:"name"`
	Rx, Tx               uint64
	RxPackets, TxPackets uint64
	RxErrors, TxErrors   uint64
	RxDropped, TxDropped uint64
}

// Host describes the machine running the containers, when the backend knows it.
type Host struct {
	Name, Version string
	CPUs          int
	Memory        uint64
	Images        int
}

type HostInfo interface {
	HostInfo(context.Context) (Host, error)
}

type Container struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Image   string    `json:"image"`
	State   string    `json:"state"`
	Status  string    `json:"status"`
	Group   string    `json:"group,omitempty"`
	Created time.Time `json:"created"`
	Metrics Metrics   `json:"metrics"`
}

type Details struct {
	ID, Image, Command, Created, Started, Health, RestartPolicy string
	PID, Restarts                                               int
	Ports, Mounts, Networks                                     []string
	// Limits and Runtime are preformatted "label: value" lines.
	Limits, Runtime []string
}

type Backend interface {
	Name() string
	Snapshot(context.Context) ([]Container, error)
	Inspect(context.Context, string) (Details, error)
	Actions(Container) []string
	Action(context.Context, string, string) error
	Logs(context.Context, string) (string, error)
	Processes(context.Context, string) (string, error)
	Shell(context.Context, string, string) (*exec.Cmd, error)
	Close()
}

var identifier = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]*$`)

func validID(id string) error {
	if !identifier.MatchString(id) {
		return fmt.Errorf("invalid container ID")
	}
	return nil
}

func Percent(used, limit uint64) float64 {
	if limit == 0 {
		return 0
	}
	return float64(used) / float64(limit) * 100
}

func Rate(current, previous uint64, seconds float64) float64 {
	if seconds <= 0 || current < previous {
		return 0
	}
	return float64(current-previous) / seconds
}

// memoryBreakdown fills anonymous/file/swap/fault figures from cgroup v1 or v2 keys.
func memoryBreakdown(m *Metrics, raw map[string]uint64) {
	cache := raw["total_inactive_file"]
	if cache == 0 {
		cache = raw["inactive_file"]
	}
	if cache <= m.Memory {
		m.Memory -= cache
	}
	pick := func(keys ...string) (uint64, bool) {
		for _, k := range keys {
			if v, ok := raw[k]; ok {
				return v, true
			}
		}
		return 0, false
	}
	anon, okA := pick("anon", "total_rss", "rss")
	file, okF := pick("file", "total_cache", "cache")
	m.Anon, m.File, m.BreakdownOK = anon, file, okA && okF
	m.Swap, m.SwapAvailable = pick("total_swap", "swap")
	var okP, okM bool
	m.PageFaults, okP = pick("pgfault", "total_pgfault")
	m.MajorFaults, okM = pick("pgmajfault", "total_pgmajfault")
	m.FaultsAvailable = okP && okM
}

func throttle(m *Metrics, periods, throttled, nanos, prevPeriods, prevThrottled uint64, previous bool) {
	m.ThrottleQuota = periods > 0
	m.ThrottledTime = nanos
	if previous && periods > prevPeriods && throttled >= prevThrottled {
		m.Throttled = float64(throttled-prevThrottled) / float64(periods-prevPeriods) * 100
	}
}

func unlimited(limit uint64) uint64 {
	if limit >= 1<<60 {
		return 0
	}
	return limit
}

// Count formats an integer with thousands separators.
func Count(n uint64) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func Bytes(value float64) string {
	if value < 0 {
		value = 0
	}
	units := []string{"B", "KiB", "MiB", "GiB", "TiB", "PiB"}
	unit := 0
	for value >= 1024 && unit < len(units)-1 {
		value /= 1024
		unit++
	}
	if unit == 0 {
		return fmt.Sprintf("%.0f B", value)
	}
	return fmt.Sprintf("%.1f %s", value, units[unit])
}

var ansi = regexp.MustCompile(`\x1b(?:\[[0-?]*[ -/]*[@-~]|\][^\x07\x1b]*(?:\x07|\x1b\\))`)

func Clean(s string) string {
	s = ansi.ReplaceAllString(s, "")
	return strings.Map(func(r rune) rune {
		if (r < 32 && r != '\n' && r != '\t') || (r >= 127 && r <= 159) {
			return -1
		}
		return r
	}, s)
}
