package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/M1XZG/docktop/internal/engine"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// systemView is the host summary derived from two raw samples.
type systemView struct {
	engine.System
	CPU      float64
	Rx, Tx   float64
	Rates    bool
	Received bool
}

func deriveSystem(current, previous engine.System) systemView {
	v := systemView{System: current, Received: true}
	if previous.At.IsZero() || !current.At.After(previous.At) {
		return v
	}
	if total := current.CPUTotal - previous.CPUTotal; current.CPUTotal > previous.CPUTotal && current.CPUBusy >= previous.CPUBusy {
		v.CPU = float64(current.CPUBusy-previous.CPUBusy) / float64(total) * 100
	}
	seconds := current.At.Sub(previous.At).Seconds()
	v.Rx = engine.Rate(current.Rx, previous.Rx, seconds)
	v.Tx = engine.Rate(current.Tx, previous.Tx, seconds)
	v.Rates = true
	return v
}

func hex(c tcell.Color) string { return fmt.Sprintf("#%06x", c.Hex()) }

// gauge draws a dtop-style block bar whose colour warns as usage climbs.
func (d *Dashboard) gauge(percent float64, width int) string {
	if percent < 0 {
		percent = 0
	}
	if percent > 100 {
		percent = 100
	}
	filled := int(percent/100*float64(width) + 0.5)
	if percent > 0 && filled == 0 {
		filled = 1
	}
	colour := d.accent
	switch {
	case percent >= 85:
		colour = tcell.NewHexColor(0xef6b73)
	case percent >= 60:
		colour = tcell.NewHexColor(0xe5c07b)
	}
	return fmt.Sprintf("[%s]%s[%s]%s[-]", hex(colour), strings.Repeat("█", filled), hex(d.border), strings.Repeat("█", width-filled))
}

// fit joins segments in priority order, skipping any that would overflow.
func fit(width int, segments []string) string {
	line := ""
	for _, s := range segments {
		if s == "" {
			continue
		}
		next := s
		if line != "" {
			next = line + "  " + s
		}
		if tview.TaggedStringWidth(next) <= width {
			line = next
		}
	}
	return line
}

func uptime(d time.Duration) string {
	days, hours, minutes := int(d.Hours())/24, int(d.Hours())%24, int(d.Minutes())%60
	switch {
	case days > 0:
		return fmt.Sprintf("%dd %dh", days, hours)
	case hours > 0:
		return fmt.Sprintf("%dh %dm", hours, minutes)
	}
	return fmt.Sprintf("%dm", minutes)
}

func shortBytes(v uint64) string {
	return strings.Replace(strings.TrimSuffix(engine.Bytes(float64(v)), "iB"), " ", "", 1)
}

func (d *Dashboard) headerLines(width int) []string {
	if width <= 0 {
		width = 200
	}
	width--
	barWidth, nameWidth := 10, 14
	if width < 110 {
		barWidth, nameWidth = 6, 10
	}
	running, failures := 0, 0
	var cpu, mem, rx, tx, read, write float64
	for _, c := range d.containers {
		if c.State == "running" {
			running++
		}
		cpu += c.Metrics.CPU
		mem += float64(c.Metrics.Memory)
		if c.Metrics.Error != "" {
			failures++
		}
		if h := d.histories[c.ID]; h != nil {
			p := h.latest()
			rx, tx, read, write = rx+p.Rx, tx+p.Tx, read+p.Read, write+p.Write
		}
	}
	accent, muted := hex(d.accent), hex(d.muted)
	label := func(kind, name string) string {
		return fmt.Sprintf("[%s::b]%-6s[-::-] [%s]%-*s[-]", accent, kind, muted, nameWidth, tview.Escape(short(engine.Clean(name), nameWidth)))
	}
	key := func(k string) string { return fmt.Sprintf("[%s]%s[-]", muted, k) }

	title := []string{fmt.Sprintf("[%s::b]DOCKTOP[-::-] %s", accent, safe(d.options.Version)), safe(d.backend.Name())}
	if d.host.Version != "" {
		title = append(title, key("Engine ")+safe(d.host.Version))
	}
	if d.options.ReadOnly {
		title = append(title, "[#e5c07b]READ ONLY[-]")
	}
	if failures > 0 {
		title = append(title, fmt.Sprintf("[#ef6b73]%d metric errors[-]", failures))
	}
	if d.host.Images > 0 {
		title = append(title, key("Images ")+fmt.Sprint(d.host.Images))
	}
	lines := []string{" " + fit(width, title)}

	cpus, memTotal := d.host.CPUs, d.host.Memory
	if s := d.system; s.Received {
		if cpus == 0 {
			cpus = s.CPUs
		}
		if memTotal == 0 {
			memTotal = s.MemTotal
		}
		used := s.MemTotal - s.MemAvailable
		cpuText := "…"
		if s.Rates {
			cpuText = fmt.Sprintf("%.1f%%", s.CPU)
		}
		row := []string{label("System", s.Hostname),
			fmt.Sprintf("%s %s %s %s", key("CPU"), d.gauge(s.CPU, barWidth), cpuText, key(fmt.Sprintf("of %d", s.CPUs))),
			fmt.Sprintf("%s %s %s/%s", key("MEM"), d.gauge(engine.Percent(used, s.MemTotal), barWidth), shortBytes(used), shortBytes(s.MemTotal)),
			fmt.Sprintf("%s %.2f %.2f %.2f", key("Load"), s.Load[0], s.Load[1], s.Load[2]),
		}
		if s.Rates {
			row = append(row, fmt.Sprintf("%s ↓%s ↑%s", key("NET"), compactRate(s.Rx), compactRate(s.Tx)))
		}
		if s.SwapTotal > 0 {
			row = append(row, fmt.Sprintf("%s %s/%s", key("Swap"), shortBytes(s.SwapTotal-s.SwapFree), shortBytes(s.SwapTotal)))
		}
		row = append(row, key("Up ")+uptime(s.Uptime))
		lines = append(lines, " "+fit(width, row))
	}

	kind := "Engine"
	if fields := strings.Fields(d.backend.Name()); len(fields) > 0 && fields[0] != "DEMO" {
		kind = fields[0]
	}
	name := d.host.Name
	if name == "" {
		name = d.system.Hostname
	}
	cpuText := fmt.Sprintf("%s %.1f%%", key("CPU"), cpu)
	if cpus > 0 {
		cpuText = fmt.Sprintf("%s %s %.1f%% %s", key("CPU"), d.gauge(cpu/float64(cpus), barWidth), cpu/float64(cpus), key(fmt.Sprintf("of %d", cpus)))
	}
	memText := fmt.Sprintf("%s %s", key("MEM"), shortBytes(uint64(mem)))
	if memTotal > 0 {
		memText = fmt.Sprintf("%s %s %s/%s", key("MEM"), d.gauge(mem/float64(memTotal)*100, barWidth), shortBytes(uint64(mem)), shortBytes(memTotal))
	}
	row := []string{label(kind, name), fmt.Sprintf("%d/%d %s", running, len(d.containers), key("up")), cpuText, memText,
		fmt.Sprintf("%s ↓%s ↑%s", key("NET"), compactRate(rx), compactRate(tx)),
		fmt.Sprintf("%s r%s w%s", key("IO"), compactRate(read), compactRate(write)),
	}
	return append(lines, " "+fit(width, row))
}

func (d *Dashboard) renderHeader() {
	lines := d.headerLines(d.lastWidth)
	if len(lines) != d.headerRows {
		d.headerRows = len(lines)
		d.root.ResizeItem(d.header, d.headerRows, 0)
	}
	d.header.SetText(strings.Join(lines, "\n"))
}
