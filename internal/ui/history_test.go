package ui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/M1XZG/docktop/internal/engine"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

func TestHistoryRatesResetAndBound(t *testing.T) {
	h := &history{}
	start := time.Unix(100, 0)
	h.add(engine.Metrics{At: start, Rx: 100, Tx: 50, Read: 20, NetworkAvailable: true, DiskAvailable: true})
	h.add(engine.Metrics{At: start.Add(2 * time.Second), Rx: 1100, Tx: 250, Read: 1020, NetworkAvailable: true, DiskAvailable: true})
	got := h.latest()
	if got.Rx != 500 || got.Tx != 100 || got.Read != 500 {
		t.Fatalf("rates = RX %v TX %v Read %v, want 500, 100, 500", got.Rx, got.Tx, got.Read)
	}
	h.add(engine.Metrics{At: start.Add(3 * time.Second), Rx: 10, NetworkAvailable: true})
	if got := h.latest().Rx; got != 0 {
		t.Fatalf("counter reset produced %v bytes/sec, want 0", got)
	}
	for i := 4; i < historyLimit+10; i++ {
		h.add(engine.Metrics{At: start.Add(time.Duration(i) * time.Second)})
	}
	if len(h.points) != historyLimit {
		t.Fatalf("history length = %d, want %d", len(h.points), historyLimit)
	}
}

func TestHistoryPacketOpsAndFaultRates(t *testing.T) {
	h := &history{}
	start := time.Unix(100, 0)
	h.add(engine.Metrics{At: start, RxPackets: 10, TxPackets: 4, ReadOps: 1, MajorFaults: 2,
		NetworkAvailable: true, OpsAvailable: true, FaultsAvailable: true})
	h.add(engine.Metrics{At: start.Add(2 * time.Second), RxPackets: 30, TxPackets: 8, ReadOps: 9, MajorFaults: 12,
		NetworkAvailable: true, OpsAvailable: true, FaultsAvailable: true})
	if got := h.latest(); got.RxPackets != 10 || got.TxPackets != 2 || got.ReadOps != 4 || got.MajorFaults != 5 {
		t.Fatalf("rates = %+v, want 10 rx pkt/s, 2 tx pkt/s, 4 read IOPS, 5 major faults/s", got)
	}
	h.add(engine.Metrics{At: start.Add(3 * time.Second), RxPackets: 99, ReadOps: 99})
	if got := h.latest(); got.RxPackets != 0 || got.ReadOps != 0 {
		t.Fatalf("unavailable counters produced rates: %+v", got)
	}
}

func TestStatsTabShowsLiveCounters(t *testing.T) {
	demo := &engine.Demo{}
	d := New(demo, Options{Config: Config{Theme: "midnight", Sort: "name"}, Version: "test"})
	d.host, _ = demo.HostInfo(context.Background())
	d.applySnapshot(mustDemoSnapshot(t, demo))
	d.applySnapshot(mustDemoSnapshot(t, demo))
	d.input(tcell.NewEventKey(tcell.KeyRune, '4', tcell.ModNone))
	if d.tab != "stats" {
		t.Fatalf("4 selected tab %q, want stats", d.tab)
	}
	text := d.content.GetText(true)
	for _, want := range []string{"User / kernel", "Throttled", "Anonymous", "Page faults", "limit 512", "eth0", "packets/s", "Operations"} {
		if !strings.Contains(text, want) {
			t.Errorf("stats tab missing %q:\n%s", want, text)
		}
	}
	d.input(tcell.NewEventKey(tcell.KeyRune, 'z', tcell.ModNone))
	if !d.zoom {
		t.Error("z did not zoom the detail pane")
	}
	d.render()
	if header := d.header.GetText(true); !strings.Contains(header, "Engine simulated") || !strings.Contains(header, "of 8") {
		t.Errorf("header missing host context: %q", header)
	}
}

func TestHeaderShowsSystemAndEngineRows(t *testing.T) {
	demo := &engine.Demo{}
	d := New(demo, Options{Config: Config{Theme: "midnight", Sort: "name"}, Version: "test"})
	d.host, _ = demo.HostInfo(context.Background())
	for i := 0; i < 2; i++ {
		items, _ := demo.Snapshot(context.Background())
		d.applySnapshot(items)
		s, _ := demo.System(context.Background())
		d.applySystem(s)
	}
	d.render()
	lines := strings.Split(d.header.GetText(true), "\n")
	if len(lines) != 3 || d.headerRows != 3 {
		t.Fatalf("want title, System and engine rows, got %d: %q", len(lines), lines)
	}
	for _, want := range []string{"System", "demo-host", "of 8", "MEM", "Load", "Swap", "1.0G/4.0G", "Uptime", "2d 14h", "NET", "↓"} {
		if !strings.Contains(lines[1], want) {
			t.Errorf("System row missing %q: %q", want, lines[1])
		}
	}
	if !strings.Contains(lines[2], "Running") || !strings.Contains(lines[2], "5/6") || !strings.Contains(lines[2], "IO") {
		t.Errorf("engine row incomplete: %q", lines[2])
	}
	column := func(line, word string) int {
		i := strings.Index(line, word)
		if i < 0 {
			return -1
		}
		return tview.TaggedStringWidth(line[:i])
	}
	for _, width := range []int{80, 120, 200} {
		rows := d.headerLines(width)
		for _, line := range rows {
			if w := tview.TaggedStringWidth(line); w > width {
				t.Errorf("width %d: line is %d cells: %q", width, w, line)
			}
		}
		for _, word := range []string{"CPU", "MEM"} {
			if a, b := column(rows[1], word), column(rows[2], word); a < 0 || a != b {
				t.Errorf("width %d: %s not aligned (%d vs %d)\n%s\n%s", width, word, a, b, rows[1], rows[2])
			}
		}
		if !strings.Contains(rows[0]+rows[2], "5/6") {
			t.Errorf("width %d: running count dropped:\n%s", width, strings.Join(rows, "\n"))
		}
	}
	wide := d.headerLines(200)
	if a, b := column(wide[1], "Uptime"), column(wide[2], "NET"); a < 150 || b < 50 {
		t.Errorf("wide header not spread across the terminal: Uptime at %d, NET at %d", a, b)
	}
	if !strings.Contains(wide[2], "Running") || tview.TaggedStringWidth(wide[1]) != tview.TaggedStringWidth(wide[2]) ||
		tview.TaggedStringWidth(wide[2]) != 200 {
		t.Errorf("Running should sit under Uptime at the right edge:\n%s\n%s", wide[1], wide[2])
	}
}

func TestDeriveSystemComputesUsageAndRates(t *testing.T) {
	at := time.Unix(100, 0)
	prev := engine.System{At: at, CPUBusy: 100, CPUTotal: 1000, Rx: 1000, Tx: 500}
	cur := engine.System{At: at.Add(2 * time.Second), CPUBusy: 350, CPUTotal: 2000, Rx: 5000, Tx: 900}
	v := deriveSystem(cur, prev)
	if !v.Rates || v.CPU != 25 || v.Rx != 2000 || v.Tx != 200 {
		t.Fatalf("got CPU %.1f rx %.0f tx %.0f rates %v", v.CPU, v.Rx, v.Tx, v.Rates)
	}
	if first := deriveSystem(cur, engine.System{}); first.Rates || first.CPU != 0 {
		t.Fatalf("first sample should not report rates: %+v", first)
	}
}

func TestDashboardDrawsToTerminalScreen(t *testing.T) {
	screen := tcell.NewSimulationScreen("UTF-8")
	d := New(&engine.Demo{}, Options{Config: Config{Theme: "midnight", Sort: "name"}, Version: "test"})
	d.app.SetScreen(screen)
	defer screen.Fini()
	screen.SetSize(120, 40)
	d.applySnapshot(mustDemoSnapshot(t, &engine.Demo{}))
	d.app.ForceDraw()
	text := simulationText(screen)
	_, width, height := screen.GetContents()
	for _, want := range []string{"DOCKTOP", "gateway", "CPU", "Memory", "Network", "Disk I/O", "Selected container", "NET"} {
		if !strings.Contains(strings.ToLower(text), strings.ToLower(want)) {
			t.Errorf("rendered %dx%d screen missing %q", width, height, want)
		}
	}
}

func TestVimKeysMoveContainerSelection(t *testing.T) {
	demo := &engine.Demo{}
	d := New(demo, Options{Config: Config{Theme: "midnight", Sort: "name"}, Version: "test"})
	d.applySnapshot(mustDemoSnapshot(t, demo))
	initial := d.selectedID
	if initial == "" {
		t.Fatal("demo container list is empty")
	}
	d.input(tcell.NewEventKey(tcell.KeyRune, 'j', tcell.ModNone))
	if d.selectedID == initial {
		t.Fatal("j did not select the next container")
	}
	d.input(tcell.NewEventKey(tcell.KeyRune, 'k', tcell.ModNone))
	if d.selectedID != initial {
		t.Fatalf("k returned to %q, want %q", d.selectedID, initial)
	}
}

func simulationText(screen tcell.SimulationScreen) string {
	cells, _, _ := screen.GetContents()
	rendered := make([]rune, 0, len(cells))
	for _, cell := range cells {
		rendered = append(rendered, cell.Runes...)
	}
	return string(rendered)
}

func mustDemoSnapshot(t *testing.T, demo *engine.Demo) []engine.Container {
	t.Helper()
	items, err := demo.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return items
}

func TestSettingsFormSavesAndAppliesLive(t *testing.T) {
	setConfigHome(t)
	d := New(&engine.Demo{}, Options{Config: DefaultConfig(), Version: "test"})
	d.settings()
	if !d.overlay {
		t.Fatal("settings did not open")
	}
	form := settingsForm(t, d)
	form.GetFormItemByLabel("Refresh (seconds)").(*tview.InputField).SetText("5")
	form.GetFormItemByLabel("Show System row").(*tview.Checkbox).SetChecked(false)
	for i := 0; i < form.GetFormItemCount(); i++ {
		if item := form.GetFormItem(i); strings.HasSuffix(item.GetLabel(), " Accent") {
			item.(*tview.InputField).SetText("#ff8800")
			if !strings.Contains(item.GetLabel(), "#ff8800") {
				t.Errorf("swatch did not follow the new colour: %q", item.GetLabel())
			}
		}
	}
	if _, theme := form.GetFormItemByLabel("Theme").(*tview.DropDown).GetCurrentOption(); theme != Custom {
		t.Fatalf("editing a colour should switch to custom, got %q", theme)
	}
	form.GetButton(form.GetButtonIndex("Save")).InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), nil)
	if d.overlay {
		t.Fatal("settings stayed open after Save")
	}
	saved, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if saved.RefreshSeconds != 5 || !saved.HideSystemRow || saved.Theme != Custom || saved.Colors.Accent != "#ff8800" {
		t.Fatalf("saved config wrong: %+v", saved)
	}
	if d.accent.Hex() != 0xff8800 || d.refresh != int64(5*time.Second) {
		t.Fatalf("settings not applied live: accent %06x refresh %v", d.accent.Hex(), time.Duration(d.refresh))
	}
}

func TestSettingsRejectsBadInput(t *testing.T) {
	setConfigHome(t)
	d := New(&engine.Demo{}, Options{Config: DefaultConfig(), Version: "test"})
	d.settings()
	_, page := d.pages.GetFrontPage()
	flex := page.(*tview.Flex).GetItem(1).(*tview.Flex).GetItem(1).(*tview.Flex)
	form, status := flex.GetItem(0).(*tview.Form), flex.GetItem(1).(*tview.TextView)
	form.GetFormItemByLabel("Gauge warning at %").(*tview.InputField).SetText("95")
	form.GetButton(form.GetButtonIndex("Apply")).InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), nil)
	if !d.overlay || !strings.Contains(status.GetText(true), "thresholds") {
		t.Fatalf("bad thresholds should keep the form open with an error: %q", status.GetText(true))
	}
	form.GetFormItemByLabel("Refresh (seconds)").(*tview.InputField).SetText("NaN")
	form.GetButton(form.GetButtonIndex("Apply")).InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), nil)
	if !d.overlay || !strings.Contains(status.GetText(true), "refresh") {
		t.Fatalf("non-finite interval should show a refresh error: %q", status.GetText(true))
	}

}

func TestSettingsRespectSessionOverrides(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Shell, cfg.ReadOnly = "/bin/bash", true
	d := New(&engine.Demo{}, Options{Config: cfg, Shell: "/bin/ash", ReadOnly: true, LockReadOnly: true})
	d.settings()
	form := settingsForm(t, d)
	if shell := form.GetFormItemByLabel("Shell command").(*tview.InputField).GetText(); shell != "/bin/ash" {
		t.Fatalf("settings show %q instead of the active shell", shell)
	}
	press := func(label string) {
		form.GetButton(form.GetButtonIndex(label)).InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), nil)
	}
	press("Defaults")
	press("Apply")
	if !d.options.ReadOnly || d.options.Config.ReadOnly || d.options.Shell != DefaultConfig().Shell {
		t.Fatalf("Defaults should reset preferences without disabling forced read-only: %+v", d.options)
	}
}

func settingsForm(t *testing.T, d *Dashboard) *tview.Form {
	t.Helper()
	_, page := d.pages.GetFrontPage()
	var form *tview.Form
	var find func(p tview.Primitive)
	find = func(p tview.Primitive) {
		switch v := p.(type) {
		case *tview.Form:
			form = v
		case *tview.Flex:
			for i := 0; i < v.GetItemCount(); i++ {
				find(v.GetItem(i))
			}
		}
	}
	find(page)
	if form == nil {
		t.Fatal("no form in settings overlay")
	}
	return form
}

func TestSettingsOverlayHidesTheListBehindIt(t *testing.T) {
	setConfigHome(t)
	screen := tcell.NewSimulationScreen("UTF-8")
	d := New(&engine.Demo{}, Options{Config: DefaultConfig(), Version: "test"})
	d.app.SetScreen(screen)
	defer screen.Fini()
	screen.SetSize(120, 40)
	d.applySnapshot(mustDemoSnapshot(t, &engine.Demo{}))
	d.settings()
	d.app.ForceDraw()
	form := settingsForm(t, d)
	fx, fy, fw, fh := form.GetRect()
	if r, _, _, _ := screen.GetContent(fx-1, fy); r == ' ' {
		t.Fatalf("gap between the border and the form at column %d", fx-1)
	}
	for y := fy; y < fy+fh+3; y++ {
		for x := fx; x < fx+fw; x++ {
			r, _, style, _ := screen.GetContent(x, y)
			if _, bg, _ := style.Decompose(); bg == tcell.ColorDefault || bg == tcell.ColorBlack {
				t.Fatalf("cell %d,%d (%q) is not painted by the overlay", x, y, r)
			}
		}
	}
}

func TestSettingsArrowKeysMoveFocus(t *testing.T) {
	setConfigHome(t)
	d := New(&engine.Demo{}, Options{Config: DefaultConfig(), Version: "test"})
	d.settings()
	form := settingsForm(t, d)
	press := func(key tcell.Key) {
		form.InputHandler()(tcell.NewEventKey(key, 0, tcell.ModNone), func(p tview.Primitive) { d.app.SetFocus(p) })
	}
	press(tcell.KeyDown)
	press(tcell.KeyDown)
	if item, _ := form.GetFocusedItemIndex(); item != 2 {
		t.Fatalf("two Down presses focused item %d, want 2", item)
	}
	press(tcell.KeyUp)
	if item, _ := form.GetFocusedItemIndex(); item != 1 {
		t.Fatalf("Up focused item %d, want 1", item)
	}
}
