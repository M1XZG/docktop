package ui

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/M1XZG/docktop/internal/engine"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

type Options struct {
	Config         Config
	Refresh        time.Duration
	ReadOnly       bool
	Shell, Version string
}

type Dashboard struct {
	app                                  *tview.Application
	backend                              engine.Backend
	options                              Options
	ctx                                  context.Context
	pages                                *tview.Pages
	header, footer, info, content        *tview.TextView
	table                                *tview.Table
	body, chartRows, right, root         *tview.Flex
	cpu, memory, network, disk           *chart
	containers, visible                  []engine.Container
	histories                            map[string]*history
	selectedID, tab, message             string
	details                              engine.Details
	host                                 engine.Host
	system                               systemView
	rawSystem                            engine.System
	headerRows, gridWidth                int
	colKey, colValue                     []int
	detailErr                            string
	detailAt                             time.Time
	detailGeneration, contentGeneration  int
	lastWidth                            int
	overlay, zoom                        bool
	accent, text, muted, bg, border      tcell.Color
	secondary, memColour, warn, critical tcell.Color
	refresh                              int64
	lockedReadOnly                       bool
}

func New(backend engine.Backend, options Options) *Dashboard {
	if options.Refresh <= 0 {
		options.Refresh = 2 * time.Second
	}
	if options.Shell == "" {
		if runtime.GOOS == "windows" {
			options.Shell = "cmd"
		} else {
			options.Shell = "/bin/sh"
		}
	}
	d := &Dashboard{app: tview.NewApplication(), backend: backend, options: options,
		histories: map[string]*history{}, tab: "details", refresh: int64(options.Refresh),
		lockedReadOnly: options.ReadOnly && !options.Config.ReadOnly}
	d.header = tview.NewTextView().SetDynamicColors(true)
	d.footer = tview.NewTextView().SetDynamicColors(true)
	d.info = tview.NewTextView().SetDynamicColors(true)
	d.info.SetBorder(true).SetTitle(" Selected container ")
	d.content = tview.NewTextView().SetDynamicColors(false).SetScrollable(true).SetWrap(false)
	d.content.SetBorder(true).SetTitle(" Details  [1] / logs [2] / processes [3] ")
	d.table = tview.NewTable().SetSelectable(true, false).SetFixed(1, 0)
	d.table.SetBorder(true).SetTitle(" Containers ")
	d.table.SetSelectedFunc(func(_, _ int) { d.menu() })
	d.table.SetSelectionChangedFunc(func(row, _ int) {
		if row > 0 && row <= len(d.visible) {
			d.selectContainer(d.visible[row-1].ID)
		}
	})
	d.cpu = newChart("CPU")
	d.memory = newChart("Memory")
	d.network = newChart("Network")
	d.disk = newChart("Disk I/O")
	first := tview.NewFlex().AddItem(d.cpu, 0, 1, false).AddItem(d.memory, 0, 1, false)
	second := tview.NewFlex().AddItem(d.network, 0, 1, false).AddItem(d.disk, 0, 1, false)
	d.chartRows = tview.NewFlex().SetDirection(tview.FlexRow).AddItem(first, 0, 1, false).AddItem(second, 0, 1, false)
	d.right = tview.NewFlex().SetDirection(tview.FlexRow).AddItem(d.info, 7, 0, false).AddItem(d.chartRows, 0, 2, false).AddItem(d.content, 0, 1, false)
	d.body = tview.NewFlex().AddItem(d.table, 0, 4, true).AddItem(d.right, 0, 6, false)
	d.root = tview.NewFlex().SetDirection(tview.FlexRow).AddItem(d.header, 2, 0, false).AddItem(d.body, 0, 1, true).AddItem(d.footer, 2, 0, false)
	d.pages = tview.NewPages().AddPage("dashboard", d.root, true, true)
	d.applyTheme()
	d.app.SetRoot(d.pages, true).SetFocus(d.table).EnableMouse(true)
	d.app.SetInputCapture(d.input)
	d.app.SetBeforeDrawFunc(func(screen tcell.Screen) bool {
		w, h := screen.Size()
		if w != d.lastWidth {
			d.lastWidth = w
			d.render()
			if w < 95 {
				d.body.SetDirection(tview.FlexRow)
				d.body.ResizeItem(d.table, 8, 0)
			} else {
				d.body.SetDirection(tview.FlexColumn)
				d.body.ResizeItem(d.table, 0, 4)
			}
		}
		if w < 80 || h < 34 {
			screen.Clear()
			tview.Print(screen, "docktop needs at least 80 columns x 34 rows.", 0, 0, w, tview.AlignLeft, d.text)
			tview.Print(screen, "Resize the terminal or press q to quit.", 0, 2, w, tview.AlignLeft, d.muted)
			return true
		}
		return false
	})
	d.render()
	return d
}

func (d *Dashboard) Run(ctx context.Context) error {
	d.ctx = ctx
	if h, ok := d.backend.(engine.HostInfo); ok {
		go func() {
			request, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			if host, err := h.HostInfo(request); err == nil {
				d.app.QueueUpdateDraw(func() { d.host = host; d.render() })
			}
		}()
	}
	go d.poll(ctx)
	return d.app.Run()
}

func (d *Dashboard) poll(ctx context.Context) {
	for {
		request, cancel := context.WithTimeout(ctx, 12*time.Second)
		items, err := d.backend.Snapshot(request)
		cancel()
		var system engine.System
		systemErr := engine.ErrSystemUnavailable
		if r, ok := d.backend.(engine.SystemReporter); ok {
			request, cancel = context.WithTimeout(ctx, 5*time.Second)
			system, systemErr = r.System(request)
			cancel()
		}
		if ctx.Err() != nil {
			return
		}
		d.app.QueueUpdateDraw(func() {
			if systemErr == nil {
				d.applySystem(system)
			}
			if err != nil {
				d.message = "Connection error: " + engine.Clean(err.Error())
			} else {
				d.message = ""
				d.applySnapshot(items)
			}
			d.render()
		})
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Duration(atomic.LoadInt64(&d.refresh))):
		}
	}
}

func (d *Dashboard) applySnapshot(items []engine.Container) {
	d.containers = items
	ids := map[string]bool{}
	for _, c := range items {
		ids[c.ID] = true
		h := d.histories[c.ID]
		if h == nil {
			h = &history{}
			d.histories[c.ID] = h
		}
		if c.Metrics.At.IsZero() {
			*h = history{}
		} else {
			h.add(c.Metrics)
		}
	}
	for id := range d.histories {
		if !ids[id] {
			delete(d.histories, id)
		}
	}
	d.rebuildList()
	if d.ctx != nil && !d.overlay && time.Since(d.detailAt) > 10*time.Second {
		d.loadDetails()
	}
	if d.ctx != nil && remoteTab(d.tab) && !d.overlay {
		d.loadContent()
	}
}

func (d *Dashboard) rebuildList() {
	d.visible = nil
	query := strings.ToLower(d.options.Config.Filter)
	for _, c := range d.containers {
		if d.options.Config.RunningOnly && c.State != "running" {
			continue
		}
		if query != "" && !strings.Contains(strings.ToLower(c.Name+" "+c.ID+" "+c.Image+" "+c.Group), query) {
			continue
		}
		d.visible = append(d.visible, c)
	}
	sort.SliceStable(d.visible, func(i, j int) bool {
		a, b := d.visible[i], d.visible[j]
		if d.options.Config.Reverse {
			a, b = b, a
		}
		switch d.options.Config.Sort {
		case "cpu":
			if a.Metrics.CPU != b.Metrics.CPU {
				return a.Metrics.CPU > b.Metrics.CPU
			}
		case "memory":
			if a.Metrics.Memory != b.Metrics.Memory {
				return a.Metrics.Memory > b.Metrics.Memory
			}
		case "network":
			pa, pb := d.histories[a.ID].latest(), d.histories[b.ID].latest()
			if pa.Rx+pa.Tx != pb.Rx+pb.Tx {
				return pa.Rx+pa.Tx > pb.Rx+pb.Tx
			}
		case "state":
			if a.State != b.State {
				return a.State < b.State
			}
		}
		return a.Name < b.Name
	})
	chosen := d.selectedID
	if len(d.visible) == 0 {
		chosen = ""
	} else {
		found := false
		for _, c := range d.visible {
			if c.ID == chosen {
				found = true
				break
			}
		}
		if !found {
			chosen = d.visible[0].ID
		}
	}
	d.selectContainer(chosen)
	d.table.Clear()
	headers := []string{"NAME", "STATE", "CPU", "RAM", "NET", "PIDS"}
	for col, s := range headers {
		d.table.SetCell(0, col, tview.NewTableCell(s).SetTextColor(d.accent).SetSelectable(false))
	}
	selected := 1
	for i, c := range d.visible {
		cpu, ram, pids, net := "—", "—", "—", "—"
		if c.Metrics.CPUAvailable {
			cpu = fmt.Sprintf("%.1f%%", c.Metrics.CPU)
		}
		if c.Metrics.MemoryAvailable {
			ram = engine.Bytes(float64(c.Metrics.Memory))
			pids = fmt.Sprint(c.Metrics.PIDs)
		}
		if c.Metrics.NetworkAvailable && len(d.histories[c.ID].points) > 1 {
			p := d.histories[c.ID].latest()
			net = compactRate(p.Rx + p.Tx)
		}
		values := []string{c.Name, c.State, cpu, ram, net, pids}
		for col, v := range values {
			cell := tview.NewTableCell(engine.Clean(v)).SetTextColor(d.text)
			if col == 0 {
				cell.SetMaxWidth(24).SetExpansion(1)
			}
			if col == 1 && c.State == "running" {
				cell.SetTextColor(d.accent)
			}
			d.table.SetCell(i+1, col, cell)
		}
		if c.ID == d.selectedID {
			selected = i + 1
		}
	}
	if len(d.visible) > 0 {
		d.table.Select(selected, 0)
	}
	d.table.SetTitle(fmt.Sprintf(" Containers %d/%d · sort: %s ", len(d.visible), len(d.containers), d.options.Config.Sort))
}

func (d *Dashboard) selected() (engine.Container, bool) {
	for _, c := range d.visible {
		if c.ID == d.selectedID {
			return c, true
		}
	}
	return engine.Container{}, false
}
func (d *Dashboard) selectContainer(id string) {
	if id == d.selectedID {
		return
	}
	d.selectedID = id
	d.details = engine.Details{}
	d.detailErr = ""
	d.detailAt = time.Time{}
	d.content.SetText("")
	if d.ctx != nil && id != "" {
		d.loadDetails()
		if remoteTab(d.tab) {
			d.loadContent()
		}
	}
	d.renderSelected()
}

func (d *Dashboard) loadDetails() {
	id := d.selectedID
	if id == "" {
		return
	}
	d.detailGeneration++
	generation := d.detailGeneration
	d.detailAt = time.Now()
	go func() {
		ctx, cancel := context.WithTimeout(d.ctx, 5*time.Second)
		defer cancel()
		info, err := d.backend.Inspect(ctx, id)
		if d.ctx.Err() != nil {
			return
		}
		d.app.QueueUpdateDraw(func() {
			if d.selectedID != id || generation != d.detailGeneration {
				return
			}
			d.details = info
			d.detailErr = ""
			if err != nil {
				d.detailErr = engine.Clean(err.Error())
			}
			d.renderSelected()
		})
	}()
}
func (d *Dashboard) loadContent() {
	id, tab := d.selectedID, d.tab
	if id == "" || !remoteTab(tab) {
		return
	}
	d.contentGeneration++
	generation := d.contentGeneration
	go func() {
		ctx, cancel := context.WithTimeout(d.ctx, 5*time.Second)
		defer cancel()
		var text string
		var err error
		if tab == "logs" {
			text, err = d.backend.Logs(ctx, id)
		} else {
			text, err = d.backend.Processes(ctx, id)
		}
		if err != nil {
			text = "Unavailable: " + engine.Clean(err.Error()) + "\n" + text
		}
		if d.ctx.Err() != nil {
			return
		}
		d.app.QueueUpdateDraw(func() {
			if id != d.selectedID || tab != d.tab || generation != d.contentGeneration {
				return
			}
			if text == "" {
				text = "No output yet."
			}
			if d.content.GetText(false) != text {
				d.content.SetText(text)
				if tab == "logs" {
					d.content.ScrollToEnd()
				}
			}
		})
	}()
}

func (d *Dashboard) applySystem(s engine.System) {
	d.system = deriveSystem(s, d.rawSystem)
	d.rawSystem = s
}

func (d *Dashboard) render() {
	d.renderHeader()
	keys := " ↑↓ select  Enter actions  1-4 tabs  z zoom  / filter  s sort  a active  t theme  o settings  ? help  q quit"
	if d.lastWidth > 0 && d.lastWidth < len([]rune(keys))+1 {
		keys = " ↑↓ move  Enter menu  1-4 tabs  / filter  s sort  o settings  ? help  q quit"
	}
	d.footer.SetText(keys + "\n " + safe(d.message))
	d.renderSelected()
}

func (d *Dashboard) renderSelected() {
	c, ok := d.selected()
	if !ok {
		d.info.SetText(" No containers match. Press a to include stopped containers or / to change the filter.")
		for _, g := range []*chart{d.cpu, d.memory, d.network, d.disk} {
			g.first = nil
			g.second = nil
			g.caption = "No selection"
			g.note = ""
		}
		d.content.SetText("")
		return
	}
	h := d.histories[c.ID]
	p := h.latest()
	group := ""
	if c.Group != "" {
		group = " · " + c.Group
	}
	status := c.Status
	if c.Metrics.Error != "" {
		status += " · metrics unavailable"
	}
	d.info.SetText(fmt.Sprintf("[::b]%s[::-]%s\n%s\nImage: %s\nID: %s\nHealth: %s · PID %d · restarts %d",
		safe(c.Name), safe(group), safe(status), safe(c.Image), safe(short(c.ID, 24)), safe(value(d.details.Health, "not configured")), d.details.PID, d.details.Restarts))
	d.cpu.first = h.series("cpu")
	d.cpu.second = nil
	d.cpu.minimum = 100
	m := c.Metrics
	d.cpu.caption = "Waiting for a second CPU sample"
	if m.CPUAvailable {
		d.cpu.caption = fmt.Sprintf("%.1f%%  (100%% = one core)", m.CPU)
		if m.CPUSplit {
			d.cpu.caption = fmt.Sprintf("%.1f%%  user %.1f · sys %.1f", m.CPU, m.CPUUser, m.CPUKernel)
		}
	}
	d.cpu.note = fmt.Sprintf("%d samples · newest on the right", len(h.points))
	if m.ThrottleQuota {
		d.cpu.note = fmt.Sprintf("Throttled %.1f%% of periods · %s total", m.Throttled, time.Duration(m.ThrottledTime).Round(time.Millisecond))
	}
	d.memory.first = h.series("memory")
	d.memory.second = nil
	d.memory.minimum = 0
	d.memory.caption = "Memory unavailable"
	if c.Metrics.MemoryAvailable {
		d.memory.caption = fmt.Sprintf("%s / %s (%.1f%%)", engine.Bytes(float64(m.Memory)), engine.Bytes(float64(m.MemoryLimit)), engine.Percent(m.Memory, m.MemoryLimit))
		if m.MemoryLimit == 0 || (d.host.Memory > 0 && m.MemoryLimit >= d.host.Memory) {
			d.memory.caption = engine.Bytes(float64(m.Memory)) + " / no limit"
			if d.host.Memory > 0 {
				d.memory.caption += fmt.Sprintf(" (%.1f%% of host)", engine.Percent(m.Memory, d.host.Memory))
			}
		}
	}
	d.memory.note = "Working set (excludes inactive cache)"
	if m.BreakdownOK {
		d.memory.note = "anon " + engine.Bytes(float64(m.Anon)) + " · cache " + engine.Bytes(float64(m.File))
		if m.FaultsAvailable && len(h.points) > 1 {
			d.memory.note += fmt.Sprintf(" · %.0f maj faults/s", p.MajorFaults)
		}
	}
	d.network.first = h.series("rx")
	d.network.second = h.series("tx")
	d.network.minimum = 1
	d.network.caption = "Network unavailable (e.g. host networking)"
	d.network.note = ""
	if c.Metrics.NetworkAvailable {
		d.network.caption = "RX " + engine.Bytes(p.Rx) + "/s  TX " + engine.Bytes(p.Tx) + "/s"
		d.network.note = fmt.Sprintf("%.0f / %.0f pkt/s · err %s · drop %s", p.RxPackets, p.TxPackets,
			engine.Count(m.RxErrors+m.TxErrors), engine.Count(m.RxDropped+m.TxDropped))
	}
	d.disk.first = h.series("read")
	d.disk.second = h.series("write")
	d.disk.minimum = 1
	d.disk.caption = "Disk counters unavailable"
	d.disk.note = ""
	if c.Metrics.DiskAvailable {
		d.disk.caption = "R " + engine.Bytes(p.Read) + "/s  W " + engine.Bytes(p.Write) + "/s"
		d.disk.note = "Total R " + engine.Bytes(float64(m.Read)) + " / W " + engine.Bytes(float64(m.Write))
		if m.OpsAvailable {
			d.disk.note += fmt.Sprintf(" · %.0f / %.0f IOPS", p.ReadOps, p.WriteOps)
		}
	}
	if c.State != "running" && c.State != "paused" {
		for _, g := range []*chart{d.cpu, d.memory, d.network, d.disk} {
			g.first = nil
			g.second = nil
			g.caption = "Container is " + c.State
			g.note = ""
		}
	}
	if d.tab == "stats" {
		d.content.SetText(engine.Clean(statsText(c, p, d.host)))
	}
	if d.tab == "details" {
		text := fmt.Sprintf("Command: %s\nCreated: %s\nStarted: %s\nRestart policy: %s\nPorts:\n  %s\nNetworks:\n  %s\nMounts:\n  %s",
			value(d.details.Command, "loading…"), value(d.details.Created, c.Created.Format(time.RFC3339)),
			value(d.details.Started, "—"), value(d.details.RestartPolicy, "—"),
			strings.Join(d.details.Ports, "\n  "), strings.Join(d.details.Networks, "\n  "), strings.Join(d.details.Mounts, "\n  "))
		if len(d.details.Limits) > 0 {
			text += "\nLimits:\n  " + strings.Join(d.details.Limits, "\n  ")
		}
		if len(d.details.Runtime) > 0 {
			text += "\nRuntime:\n  " + strings.Join(d.details.Runtime, "\n  ")
		}
		if d.detailErr != "" {
			text += "\nInspect: " + d.detailErr
		}
		if c.Metrics.Error != "" {
			text += "\nMetrics: " + c.Metrics.Error
		}
		d.content.SetText(engine.Clean(text))
	}
	d.content.SetTitle(" " + strings.Title(d.tab) + " · 1 details / 2 logs / 3 processes / 4 stats · z zoom · Tab scroll ")
}

func remoteTab(tab string) bool { return tab == "logs" || tab == "processes" }

func compactRate(v float64) string {
	units := []string{"B", "K", "M", "G", "T"}
	unit := 0
	for v >= 1024 && unit < len(units)-1 {
		v /= 1024
		unit++
	}
	if unit == 0 || v >= 100 {
		return fmt.Sprintf("%.0f%s/s", v, units[unit])
	}
	return fmt.Sprintf("%.1f%s/s", v, units[unit])
}

func statsText(c engine.Container, p point, host engine.Host) string {
	m := c.Metrics
	if c.State != "running" && c.State != "paused" {
		return "Live statistics are only collected while the container is running."
	}
	if m.Error != "" {
		return "Metrics unavailable: " + m.Error
	}
	var b strings.Builder
	row := func(label, value string) { fmt.Fprintf(&b, "  %-15s %s\n", label, value) }
	bytes := func(v uint64) string { return engine.Bytes(float64(v)) }
	b.WriteString("CPU\n")
	if m.CPUAvailable {
		usage := fmt.Sprintf("%.1f%% (100%% = one core)", m.CPU)
		if m.OnlineCPUs > 0 {
			usage += fmt.Sprintf(", %.1f%% of %d online CPUs", m.CPU/float64(m.OnlineCPUs), m.OnlineCPUs)
		}
		row("Usage", usage)
	} else {
		row("Usage", "waiting for a second sample")
	}
	if m.CPUSplit {
		row("User / kernel", fmt.Sprintf("%.1f%% / %.1f%%", m.CPUUser, m.CPUKernel))
	}
	if m.ThrottleQuota {
		row("Throttled", fmt.Sprintf("%.1f%% of recent periods, %s in total", m.Throttled, time.Duration(m.ThrottledTime).Round(time.Millisecond)))
	} else {
		row("Throttled", "no CPU quota set")
	}
	b.WriteString("\nMemory\n")
	if m.MemoryAvailable {
		row("Working set", bytes(m.Memory))
		limit := "none"
		if m.MemoryLimit > 0 && (host.Memory == 0 || m.MemoryLimit < host.Memory) {
			limit = fmt.Sprintf("%s (%.1f%% used)", bytes(m.MemoryLimit), engine.Percent(m.Memory, m.MemoryLimit))
		}
		row("Limit", limit)
		if host.Memory > 0 {
			row("Share of host", fmt.Sprintf("%.2f%% of %s", engine.Percent(m.Memory, host.Memory), bytes(host.Memory)))
		}
		row("Raw usage", bytes(m.MemoryRaw)+" (includes reclaimable cache)")
	} else {
		row("Usage", "not reported")
	}
	if m.BreakdownOK {
		row("Anonymous", bytes(m.Anon))
		row("File cache", bytes(m.File))
	}
	if m.SwapAvailable {
		row("Swap", bytes(m.Swap))
	} else {
		row("Swap", "not reported by this runtime")
	}
	if m.FaultsAvailable {
		row("Page faults", fmt.Sprintf("%s total, %s major (%.1f major/s)", engine.Count(m.PageFaults), engine.Count(m.MajorFaults), p.MajorFaults))
	}
	b.WriteString("\nProcesses\n")
	limit := "unlimited"
	if m.PIDsLimit > 0 {
		limit = fmt.Sprintf("%d (%.1f%% used)", m.PIDsLimit, engine.Percent(m.PIDs, m.PIDsLimit))
	}
	row("PIDs", fmt.Sprintf("%d, limit %s", m.PIDs, limit))
	b.WriteString("\nNetwork\n")
	if !m.NetworkAvailable {
		row("Interfaces", "not available (host networking, or the runtime does not report it)")
	} else {
		row("Receive", fmt.Sprintf("%s/s, %.0f packets/s", engine.Bytes(p.Rx), p.RxPackets))
		row("Transmit", fmt.Sprintf("%s/s, %.0f packets/s", engine.Bytes(p.Tx), p.TxPackets))
		line := "  %-12s %11s %11s %11s %11s %9s %9s\n"
		fmt.Fprintf(&b, line, "Interface", "RX", "TX", "RX packets", "TX packets", "RX e/d", "TX e/d")
		ifaces := m.Interfaces
		if len(ifaces) > 1 {
			ifaces = append(append([]engine.Interface{}, ifaces...), engine.Interface{Name: "total", Rx: m.Rx, Tx: m.Tx,
				RxPackets: m.RxPackets, TxPackets: m.TxPackets, RxErrors: m.RxErrors, TxErrors: m.TxErrors, RxDropped: m.RxDropped, TxDropped: m.TxDropped})
		}
		for _, n := range ifaces {
			fmt.Fprintf(&b, line, short(n.Name, 12), bytes(n.Rx), bytes(n.Tx), engine.Count(n.RxPackets), engine.Count(n.TxPackets),
				fmt.Sprintf("%d/%d", n.RxErrors, n.RxDropped), fmt.Sprintf("%d/%d", n.TxErrors, n.TxDropped))
		}
	}
	b.WriteString("\nBlock I/O\n")
	if !m.DiskAvailable {
		row("Counters", "not reported")
	} else {
		row("Read", fmt.Sprintf("%s/s, %s in total", engine.Bytes(p.Read), bytes(m.Read)))
		row("Write", fmt.Sprintf("%s/s, %s in total", engine.Bytes(p.Write), bytes(m.Write)))
	}
	if m.OpsAvailable {
		row("Operations", fmt.Sprintf("%.0f read / %.0f write per second (%s / %s in total)", p.ReadOps, p.WriteOps, engine.Count(m.ReadOps), engine.Count(m.WriteOps)))
	} else {
		row("Operations", "not reported by this runtime (common on cgroup v2)")
	}
	return b.String()
}

func safe(s string) string { return tview.Escape(engine.Clean(s)) }
func value(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}
func short(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func (d *Dashboard) input(event *tcell.EventKey) *tcell.EventKey {
	if event.Key() == tcell.KeyCtrlC {
		d.app.Stop()
		return nil
	}
	if d.overlay {
		if event.Key() == tcell.KeyEscape {
			d.closeOverlay()
			return nil
		}
		return event
	}
	switch event.Key() {
	case tcell.KeyTab:
		if d.app.GetFocus() == d.table {
			d.app.SetFocus(d.content)
		} else {
			d.app.SetFocus(d.table)
		}
		return nil
	case tcell.KeyEscape:
		d.options.Config.Filter = ""
		d.rebuildList()
		d.render()
		return nil
	}
	switch event.Rune() {
	case 'j', 'k':
		if len(d.visible) == 0 {
			return nil
		}
		row, _ := d.table.GetSelection()
		if event.Rune() == 'j' {
			row++
		} else {
			row--
		}
		if row < 1 {
			row = 1
		}
		if row > len(d.visible) {
			row = len(d.visible)
		}
		d.table.Select(row, 0)
		return nil
	case 'q':
		d.app.Stop()
	case '?', 'h':
		d.help()
	case '/', 'f':
		d.filter()
	case 'a':
		d.options.Config.RunningOnly = !d.options.Config.RunningOnly
		d.rebuildList()
		d.render()
	case 's':
		for i, name := range sorts {
			if name == d.options.Config.Sort {
				d.options.Config.Sort = sorts[(i+1)%len(sorts)]
				break
			}
		}
		d.rebuildList()
		d.render()
	case 'r':
		d.options.Config.Reverse = !d.options.Config.Reverse
		d.rebuildList()
		d.render()
	case 't':
		names := append(append([]string{}, themeNames...), Custom)
		next := names[0]
		for i, name := range names {
			if name == d.options.Config.Theme {
				next = names[(i+1)%len(names)]
			}
		}
		d.options.Config.Theme = next
		d.applyTheme()
		d.message = "Theme: " + next
		d.render()
	case 'o':
		d.settings()
	case 'S':
		if err := SaveConfig(d.options.Config); err != nil {
			d.message = err.Error()
		} else {
			d.message = "Saved preferences"
		}
		d.render()
	case '1', '2', '3', '4', 'l', 'p':
		d.tab = "details"
		switch event.Rune() {
		case '2', 'l':
			d.tab = "logs"
		case '3', 'p':
			d.tab = "processes"
		case '4':
			d.tab = "stats"
		}
		d.content.SetText("Loading…")
		d.content.ScrollToBeginning()
		d.renderSelected()
		if d.ctx != nil && remoteTab(d.tab) {
			d.loadContent()
		}
	case 'z':
		d.zoom = !d.zoom
		if d.zoom {
			d.right.ResizeItem(d.chartRows, 0, 0)
		} else {
			d.right.ResizeItem(d.chartRows, 0, 2)
		}
		d.renderSelected()
	case 'e':
		d.shell()
	default:
		return event
	}
	return nil
}

func (d *Dashboard) closeOverlay() {
	d.pages.RemovePage("overlay")
	d.overlay = false
	d.app.SetFocus(d.table)
}
func centered(p tview.Primitive, width, height int) tview.Primitive {
	row := tview.NewFlex().AddItem(nil, 0, 1, false).AddItem(p, width, 0, true).AddItem(nil, 0, 1, false)
	return tview.NewFlex().SetDirection(tview.FlexRow).AddItem(nil, 0, 1, false).AddItem(row, height, 0, true).AddItem(nil, 0, 1, false)
}
func (d *Dashboard) showOverlay(p tview.Primitive, width, height int) {
	d.overlay = true
	d.pages.AddPage("overlay", centered(p, width, height), true, true)
	d.app.SetFocus(p)
}
func (d *Dashboard) help() {
	text := "Arrow keys / j,k   Select container\nEnter              Container actions\n/ or f             Filter name, image, ID, Compose project\nEsc                Clear filter / close popup\ns / r              Cycle sort / reverse sort\n a                  Running-only toggle\n1 / 2 / 3 / 4      Details / logs / processes / stats\n z                  Zoom detail pane over the charts\n e                  Interactive shell (default /bin/sh)\nTab                Focus detail pane for scrolling\nPgUp / PgDn        Scroll focused pane\n t                  Cycle colour themes        \n o                  Settings (themes, colours, refresh…)\n S                  Save current preferences\n q / Ctrl+C         Quit\n\nCPU 100% means one core; multicore use can exceed 100%.\nRX/TX and disk rates use unrounded counter deltas.\nHistory stays with each container when selection changes.\nDeletion never forces removal or deletes attached volumes."
	view := tview.NewTextView().SetText(text).SetTextColor(d.text).SetBackgroundColor(d.bg)
	view.SetBorder(true).SetBorderColor(d.border).SetTitle(" Help · Esc to close ")
	d.showOverlay(view, 64, 24)
}
func (d *Dashboard) filter() {
	input := tview.NewInputField().SetLabel("Filter: ").SetText(d.options.Config.Filter)
	input.SetBackgroundColor(d.bg).SetBorder(true).SetBorderColor(d.border).SetTitle(" Filter · Enter to finish ")
	input.SetChangedFunc(func(text string) { d.options.Config.Filter = text; d.rebuildList(); d.render() })
	input.SetDoneFunc(func(key tcell.Key) {
		if key == tcell.KeyEnter {
			d.closeOverlay()
		}
	})
	d.showOverlay(input, 60, 3)
}
func (d *Dashboard) menu() {
	c, ok := d.selected()
	if !ok {
		return
	}
	list := tview.NewList().ShowSecondaryText(false).SetMainTextColor(d.text).SetSelectedBackgroundColor(d.accent).SetSelectedTextColor(d.bg)
	list.SetBackgroundColor(d.bg).SetBorder(true).SetBorderColor(d.border).SetTitle(" " + safe(c.Name) + " · Esc to close ")
	if !d.options.ReadOnly {
		for _, action := range d.backend.Actions(c) {
			action := action
			list.AddItem(action, "", 0, func() { d.closeOverlay(); d.confirm(c, action) })
		}
		list.AddItem("shell", "", 0, func() { d.closeOverlay(); d.shell() })
	}
	list.AddItem("logs", "", 0, func() {
		d.closeOverlay()
		d.tab = "logs"
		d.content.SetText("Loading…")
		d.renderSelected()
		if d.ctx != nil {
			d.loadContent()
		}
	})
	list.AddItem("processes", "", 0, func() {
		d.closeOverlay()
		d.tab = "processes"
		d.content.SetText("Loading…")
		d.renderSelected()
		if d.ctx != nil {
			d.loadContent()
		}
	})
	list.AddItem("cancel", "", 0, d.closeOverlay)
	d.showOverlay(list, 48, list.GetItemCount()+2)
}
func (d *Dashboard) confirm(c engine.Container, action string) {
	text := fmt.Sprintf("%s container %s?\nID: %s", strings.Title(action), safe(c.Name), safe(short(c.ID, 24)))
	if action == "delete" {
		text += "\nAttached volumes are kept. Running containers are not force-deleted."
	}
	modal := tview.NewModal().SetText(text).AddButtons([]string{"Cancel", strings.Title(action)}).SetBackgroundColor(d.bg)
	modal.SetDoneFunc(func(index int, _ string) {
		d.closeOverlay()
		if index != 1 || d.options.ReadOnly || d.ctx == nil {
			return
		}
		d.message = action + " requested for " + c.Name
		d.render()
		go func() {
			ctx, cancel := context.WithTimeout(d.ctx, 20*time.Second)
			defer cancel()
			err := d.backend.Action(ctx, c.ID, action)
			if d.ctx.Err() != nil {
				return
			}
			d.app.QueueUpdateDraw(func() {
				if err != nil {
					d.message = engine.Clean(err.Error())
				} else {
					d.message = action + " completed for " + c.Name
					d.detailAt = time.Time{}
				}
				d.render()
			})
		}()
	})
	d.showOverlay(modal, 60, 9)
}
func (d *Dashboard) shell() {
	c, ok := d.selected()
	if !ok {
		return
	}
	if d.options.ReadOnly {
		d.message = "Shell access is disabled in read-only mode"
		d.render()
		return
	}
	if c.State != "running" {
		d.message = "Shell requires a running container"
		d.render()
		return
	}
	if d.ctx == nil {
		return
	}
	cmd, err := d.backend.Shell(d.ctx, c.ID, d.options.Shell)
	if err != nil {
		d.message = err.Error()
		d.render()
		return
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	d.app.Suspend(func() { err = cmd.Run() })
	if err != nil {
		d.message = "Shell: " + engine.Clean(err.Error())
	} else {
		d.message = "Returned from shell"
	}
	d.render()
}
func (d *Dashboard) applyTheme() {
	p := paletteFor(d.options.Config)
	d.bg, d.text, d.muted = mustHex(p.Background), mustHex(p.Text), mustHex(p.Muted)
	d.accent, d.border, d.secondary = mustHex(p.Accent), mustHex(p.Border), mustHex(p.Secondary)
	d.memColour, d.warn, d.critical = mustHex(p.Memory), mustHex(p.Warning), mustHex(p.Critical)
	if d.options.Config.SquareBorders {
		tview.Borders.TopLeft, tview.Borders.TopRight = '┌', '┐'
		tview.Borders.BottomLeft, tview.Borders.BottomRight = '└', '┘'
	} else {
		tview.Borders.TopLeft, tview.Borders.TopRight = '╭', '╮'
		tview.Borders.BottomLeft, tview.Borders.BottomRight = '╰', '╯'
	}
	for _, box := range []*tview.Box{d.header.Box, d.footer.Box, d.info.Box, d.content.Box, d.table.Box, d.cpu.Box, d.memory.Box, d.network.Box, d.disk.Box} {
		box.SetBackgroundColor(d.bg).SetBorderColor(d.border).SetTitleColor(d.accent)
	}
	for _, v := range []*tview.TextView{d.header, d.footer, d.info, d.content} {
		v.SetTextColor(d.text)
	}
	d.table.SetSelectedStyle(tcell.StyleDefault.Foreground(d.bg).Background(d.accent))
	for _, g := range []*chart{d.cpu, d.memory, d.network, d.disk} {
		g.a = d.accent
		g.b = d.secondary
		g.grid = d.muted
	}
	d.memory.a = d.memColour
	d.root.SetBackgroundColor(d.bg)
	d.body.SetBackgroundColor(d.bg)
	d.chartRows.SetBackgroundColor(d.bg)
}
