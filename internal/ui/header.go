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
	case percent >= d.options.Config.CriticalPercent:
		colour = d.critical
	case percent >= d.options.Config.WarnPercent:
		colour = d.warn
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

// cell is one slot in the status grid: a key, an optional gauge and a value.
type cell struct {
	key, value string
	bar        bool
	percent    float64
}

// Status grid columns, left to right. Both rows share them so gauges line up.
const (
	colLabel = iota
	colCPU
	colMEM
	colNET
	colLoad
	colCount
	colUptime
	columns
)

// columnPriority decides which columns survive on narrow terminals.
var columnPriority = []int{colLabel, colCPU, colMEM, colUptime, colNET, colLoad, colCount}

const (
	minBar, maxBar, minGap = 6, 24, 2
)

func (d *Dashboard) headerLines(width int) []string {
	if width <= 0 {
		width = 200
	}
	width--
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
	key := func(k string) string { return fmt.Sprintf("[%s]%s[-]", muted, k) }

	title := []string{fmt.Sprintf("[%s::b]DOCKTOP[-::-] %s", accent, safe(d.options.Version)), safe(d.backend.Name())}
	if d.host.Version != "" {
		title = append(title, key("Engine ")+safe(d.host.Version))
	}
	if d.options.ReadOnly {
		title = append(title, fmt.Sprintf("[%s]READ ONLY[-]", hex(d.warn)))
	}
	if failures > 0 {
		title = append(title, fmt.Sprintf("[%s]%d metric errors[-]", hex(d.critical), failures))
	}
	if d.host.Images > 0 {
		title = append(title, key("Images ")+fmt.Sprint(d.host.Images))
	}

	label := func(kind, name string) cell {
		return cell{key: fmt.Sprintf("[%s::b]%s[-::-]", accent, kind), value: tview.Escape(short(engine.Clean(name), 16))}
	}
	share := func(percent float64, cores int) string {
		return fmt.Sprintf("%5.1f%% %s", percent, key(fmt.Sprintf("of %d", cores)))
	}
	var rows [][]cell
	cpus, memTotal := d.host.CPUs, d.host.Memory
	if s := d.system; s.Received && cpus == 0 {
		cpus = s.CPUs
	}
	if s := d.system; s.Received && memTotal == 0 {
		memTotal = s.MemTotal
	}
	if s := d.system; s.Received && !d.options.Config.HideSystemRow {
		used := s.MemTotal - s.MemAvailable
		row := make([]cell, columns)
		row[colLabel] = label("System", s.Hostname)
		row[colCPU] = cell{key: "CPU", bar: true, percent: s.CPU, value: "    …"}
		if s.Rates {
			row[colCPU].value = share(s.CPU, s.CPUs)
			row[colNET] = cell{key: "NET", value: fmt.Sprintf("↓%-8s ↑%s", compactRate(s.Rx), compactRate(s.Tx))}
		}
		row[colMEM] = cell{key: "MEM", bar: true, percent: engine.Percent(used, s.MemTotal),
			value: shortBytes(used) + "/" + shortBytes(s.MemTotal)}
		row[colLoad] = cell{key: "Load", value: fmt.Sprintf("%.2f %.2f %.2f", s.Load[0], s.Load[1], s.Load[2])}
		if s.SwapTotal > 0 {
			row[colCount] = cell{key: "Swap", value: shortBytes(s.SwapTotal-s.SwapFree) + "/" + shortBytes(s.SwapTotal)}
		}
		row[colUptime] = cell{key: "Uptime", value: uptime(s.Uptime)}
		rows = append(rows, row)
	}

	kind := "Engine"
	if fields := strings.Fields(d.backend.Name()); len(fields) > 0 && fields[0] != "DEMO" {
		kind = fields[0]
	}
	name := d.host.Name
	if name == "" {
		name = d.system.Hostname
	}
	row := make([]cell, columns)
	row[colLabel] = label(kind, name)
	row[colCPU] = cell{key: "CPU", value: fmt.Sprintf("%5.1f%%", cpu)}
	if cpus > 0 {
		row[colCPU] = cell{key: "CPU", bar: true, percent: cpu / float64(cpus), value: share(cpu/float64(cpus), cpus)}
	}
	row[colMEM] = cell{key: "MEM", value: shortBytes(uint64(mem))}
	if memTotal > 0 {
		row[colMEM] = cell{key: "MEM", bar: true, percent: mem / float64(memTotal) * 100,
			value: shortBytes(uint64(mem)) + "/" + shortBytes(memTotal)}
	}
	row[colNET] = cell{key: "NET", value: fmt.Sprintf("↓%-8s ↑%s", compactRate(rx), compactRate(tx))}
	row[colLoad] = cell{key: "IO", value: fmt.Sprintf("r%-8s w%s", compactRate(read), compactRate(write))}
	row[colUptime] = cell{key: "Running", value: fmt.Sprintf("%d/%d", running, len(d.containers))}
	rows = append(rows, row)

	grid, shown := d.grid(width, rows)
	if !shown[colUptime] {
		title = append(title[:2], append([]string{fmt.Sprintf("%d/%d %s", running, len(d.containers), key("running"))}, title[2:]...)...)
	}
	return append([]string{" " + fit(width, title)}, grid...)
}

// grid lays the rows out in shared columns. Each column is as wide as its
// widest cell (remembered until the terminal is resized so values do not make
// it jitter), gauges take spare width first and the rest is spread as gaps.
func (d *Dashboard) grid(width int, rows [][]cell) ([]string, []bool) {
	if d.gridWidth != width || len(d.colKey) != columns {
		d.gridWidth = width
		d.colKey, d.colValue = make([]int, columns), make([]int, columns)
	}
	bars := make([]bool, columns)
	for _, row := range rows {
		for c, cl := range row {
			if w := tview.TaggedStringWidth(cl.key); w > d.colKey[c] {
				d.colKey[c] = w
			}
			if w := tview.TaggedStringWidth(cl.value); w > d.colValue[c] {
				d.colValue[c] = w
			}
			bars[c] = bars[c] || cl.bar
		}
	}
	fixed := func(c int) int {
		w := d.colKey[c] + d.colValue[c]
		if d.colKey[c] > 0 && d.colValue[c] > 0 {
			w++
		}
		if bars[c] {
			w++
		}
		return w
	}
	// Admit columns by priority while they fit at the narrowest gauge size.
	include := make([]bool, columns)
	used, count, gauges := 0, 0, 0
	for _, c := range columnPriority {
		if fixed(c) == 0 {
			continue
		}
		extra, g := fixed(c), 0
		if bars[c] {
			g = 1
			extra += minBar
		}
		gap := 0
		if count > 0 {
			gap = minGap
		}
		if used+extra+gap > width {
			continue
		}
		include[c] = true
		used, count, gauges = used+extra+gap, count+1, gauges+g
	}
	barWidth := minBar
	spare := width - used
	if gauges > 0 {
		barWidth += spare / gauges
		if barWidth > maxBar {
			barWidth = maxBar
		}
		spare -= (barWidth - minBar) * gauges
	}
	gaps := make([]int, columns)
	if count > 1 {
		for i, left := 0, spare; i < count-1; i++ {
			share := left / (count - 1 - i)
			gaps[i], left = minGap+share, left-share
		}
	}

	var lines []string
	for _, row := range rows {
		var b strings.Builder
		b.WriteString(" ")
		n := 0
		for c := 0; c < columns; c++ {
			if !include[c] {
				continue
			}
			cl := row[c]
			k := cl.key
			if c != colLabel && cl.key != "" {
				k = fmt.Sprintf("[%s]%s[-]", hex(d.muted), cl.key)
			}
			value := cl.value
			if c == colLabel {
				value = fmt.Sprintf("[%s]%s[-]", hex(d.muted), cl.value)
			}
			if n == count-1 && n > 0 && !bars[c] {
				// The last column hugs the right edge.
				text := k
				if cl.key != "" && cl.value != "" {
					text += " "
				}
				text += value
				b.WriteString(strings.Repeat(" ", fixed(c)-tview.TaggedStringWidth(text)) + text)
				n++
				continue
			}
			b.WriteString(k + strings.Repeat(" ", d.colKey[c]-tview.TaggedStringWidth(cl.key)))
			if d.colKey[c] > 0 && d.colValue[c] > 0 {
				b.WriteString(" ")
			}
			if bars[c] {
				if cl.bar {
					b.WriteString(d.gauge(cl.percent, barWidth))
				} else {
					b.WriteString(strings.Repeat(" ", barWidth))
				}
				b.WriteString(" ")
			}
			b.WriteString(value)
			if n < count-1 {
				b.WriteString(strings.Repeat(" ", d.colValue[c]-tview.TaggedStringWidth(cl.value)+gaps[n]))
			}
			n++
		}
		lines = append(lines, strings.TrimRight(b.String(), " "))
	}
	return lines, include
}

func (d *Dashboard) renderHeader() {
	lines := d.headerLines(d.lastWidth)
	if len(lines) != d.headerRows {
		d.headerRows = len(lines)
		d.root.ResizeItem(d.header, d.headerRows, 0)
	}
	d.header.SetText(strings.Join(lines, "\n"))
}
