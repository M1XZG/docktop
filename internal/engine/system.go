package engine

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// System holds raw counters for the machine docktop runs on. CPU and network
// figures are cumulative, so callers derive usage and rates from two samples.
type System struct {
	At                     time.Time
	Hostname               string
	CPUs                   int
	CPUBusy, CPUTotal      uint64
	MemTotal, MemAvailable uint64
	SwapTotal, SwapFree    uint64
	Load                   [3]float64
	Uptime                 time.Duration
	Rx, Tx                 uint64
}

// SystemReporter is implemented by backends that can describe the host
// running their containers.
type SystemReporter interface {
	System(context.Context) (System, error)
}

var ErrSystemUnavailable = errors.New("host statistics are unavailable")

// LocalSystem samples this machine. Only Linux is supported.
func LocalSystem() (System, error) {
	if runtime.GOOS != "linux" {
		return System{}, fmt.Errorf("%w on %s", ErrSystemUnavailable, runtime.GOOS)
	}
	return readProc("/proc")
}

func readProc(root string) (System, error) {
	s := System{At: time.Now()}
	s.Hostname, _ = os.Hostname()
	read := func(name string) ([]string, error) {
		f, err := os.Open(filepath.Join(root, name))
		if err != nil {
			return nil, err
		}
		defer f.Close()
		var lines []string
		scanner := bufio.NewScanner(f)
		for scanner.Scan() {
			lines = append(lines, scanner.Text())
		}
		return lines, scanner.Err()
	}
	stat, err := read("stat")
	if err != nil {
		return s, err
	}
	for _, line := range stat {
		fields := strings.Fields(line)
		if len(fields) < 5 || !strings.HasPrefix(fields[0], "cpu") {
			continue
		}
		if fields[0] != "cpu" {
			s.CPUs++
			continue
		}
		// user nice system idle iowait irq softirq steal; guest time is already in user.
		for i, f := range fields[1:] {
			if i >= 8 {
				break
			}
			v, _ := strconv.ParseUint(f, 10, 64)
			s.CPUTotal += v
			if i != 3 && i != 4 {
				s.CPUBusy += v
			}
		}
	}
	mem, err := read("meminfo")
	if err != nil {
		return s, err
	}
	for _, line := range mem {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		v, _ := strconv.ParseUint(fields[1], 10, 64)
		v *= 1024
		switch fields[0] {
		case "MemTotal:":
			s.MemTotal = v
		case "MemAvailable:":
			s.MemAvailable = v
		case "SwapTotal:":
			s.SwapTotal = v
		case "SwapFree:":
			s.SwapFree = v
		}
	}
	if load, err := read("loadavg"); err == nil && len(load) > 0 {
		fields := strings.Fields(load[0])
		for i := 0; i < 3 && i < len(fields); i++ {
			s.Load[i], _ = strconv.ParseFloat(fields[i], 64)
		}
	}
	if up, err := read("uptime"); err == nil && len(up) > 0 {
		if fields := strings.Fields(up[0]); len(fields) > 0 {
			seconds, _ := strconv.ParseFloat(fields[0], 64)
			s.Uptime = time.Duration(seconds) * time.Second
		}
	}
	if dev, err := read("net/dev"); err == nil {
		for _, line := range dev {
			name, counters, ok := strings.Cut(line, ":")
			fields := strings.Fields(counters)
			if !ok || len(fields) < 9 || virtualInterface(strings.TrimSpace(name)) {
				continue
			}
			rx, _ := strconv.ParseUint(fields[0], 10, 64)
			tx, _ := strconv.ParseUint(fields[8], 10, 64)
			s.Rx += rx
			s.Tx += tx
		}
	}
	return s, nil
}

// virtualInterface skips loopback and container plumbing so host NET is not
// double counted with traffic that never leaves the machine.
func virtualInterface(name string) bool {
	if name == "lo" {
		return true
	}
	for _, prefix := range []string{"docker", "br-", "veth", "virbr", "cni", "flannel", "cali", "vxlan", "weave", "kube-ipvs", "tunl"} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

// localEndpoint reports whether a Docker endpoint is a socket on this machine.
func localEndpoint(host string) bool {
	return strings.HasPrefix(host, "unix://") || strings.HasPrefix(host, "npipe://")
}
