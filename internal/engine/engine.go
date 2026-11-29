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
	At               time.Time `json:"at"`
	CPU              float64   `json:"cpu_percent"`
	CPUAvailable     bool      `json:"cpu_available"`
	Memory           uint64    `json:"memory_bytes"`
	MemoryLimit      uint64    `json:"memory_limit_bytes"`
	MemoryAvailable  bool      `json:"memory_available"`
	Rx, Tx           uint64
	Read, Write      uint64
	NetworkAvailable bool   `json:"network_available"`
	DiskAvailable    bool   `json:"disk_available"`
	PIDs             uint64 `json:"pids"`
	Error            string `json:"error,omitempty"`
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
