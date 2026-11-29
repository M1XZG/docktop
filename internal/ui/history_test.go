package ui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/M1XZG/docktop/internal/engine"
	"github.com/gdamore/tcell/v2"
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
	for _, want := range []string{"DOCKTOP", "gateway", "CPU", "Memory", "Network", "Disk I/O", "Selected container"} {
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
