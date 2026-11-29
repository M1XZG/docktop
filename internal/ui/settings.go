package ui

import (
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// settings opens the preferences form. Save applies and writes the config
// file; Apply changes this session only.
func (d *Dashboard) settings() {
	cfg := d.options.Config
	cfg.ReadOnly = d.options.ReadOnly && !d.lockedReadOnly || cfg.ReadOnly
	if cfg.Shell == "" {
		cfg.Shell = d.options.Shell
	}
	cfg.RefreshSeconds = time.Duration(atomic.LoadInt64(&d.refresh)).Seconds()
	if _, ok := themes[cfg.Theme]; ok {
		cfg.Colors = themes[cfg.Theme]
	} else {
		cfg.Colors = paletteFor(cfg)
	}

	form := tview.NewForm().SetItemPadding(0)
	form.SetBorderPadding(1, 1, 2, 2)
	status := tview.NewTextView().SetDynamicColors(true)
	path, _ := ConfigPath()
	hint := fmt.Sprintf("[%s]Tab or ↑↓ move · Enter or Space selects · Esc closes\nSaved to %s · flags override for one run[-]", hex(d.muted), tview.Escape(path))
	status.SetText(hint)

	number := func(text string, _ rune) bool {
		_, err := strconv.ParseFloat(text, 64)
		return text == "" || text == "." || err == nil
	}
	hexOnly := func(text string, _ rune) bool {
		if len(text) > 7 {
			return false
		}
		for i, r := range text {
			if !(r == '#' && i == 0) && !strings.ContainsRune("0123456789abcdefABCDEF", r) {
				return false
			}
		}
		return true
	}
	format := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

	form.AddInputField("Refresh (seconds)", format(cfg.RefreshSeconds), 8, number, nil)
	sortIndex := 0
	for i, s := range sorts {
		if s == cfg.Sort {
			sortIndex = i
		}
	}
	form.AddDropDown("Default sort", sorts, sortIndex, nil)
	form.AddCheckbox("Reverse sort", cfg.Reverse, nil)
	form.AddCheckbox("Running containers only", cfg.RunningOnly, nil)
	form.AddCheckbox("Read-only (no actions/shell)", cfg.ReadOnly, nil)
	form.AddInputField("Shell command", cfg.Shell, 20, nil, nil)
	form.AddCheckbox("Show System row", !cfg.HideSystemRow, nil)
	form.AddInputField("Gauge warning at %", format(cfg.WarnPercent), 6, number, nil)
	form.AddInputField("Gauge critical at %", format(cfg.CriticalPercent), 6, number, nil)
	form.AddCheckbox("Square borders", cfg.SquareBorders, nil)

	names := append(append([]string{}, themeNames...), Custom)
	themeIndex := len(names) - 1
	for i, n := range names {
		if n == cfg.Theme {
			themeIndex = i
		}
	}
	palette := cfg.Colors
	colourFields := palette.fields()
	inputs := make([]*tview.InputField, len(colourFields))
	syncing := false
	theme := tview.NewDropDown().SetLabel("Theme").SetOptions(names, nil).SetCurrentOption(themeIndex)
	form.AddFormItem(theme)
	swatch := func(label, value string) string {
		if c, err := parseHex(value); err == nil {
			return fmt.Sprintf("  [%s]██[-] %s", hex(c), label)
		}
		return "  ?? " + label
	}
	for i, f := range colourFields {
		i, label := i, f.Label
		inputs[i] = tview.NewInputField().SetLabel(swatch(label, *f.Value)).SetText(*f.Value).SetFieldWidth(8).SetAcceptanceFunc(hexOnly)
		inputs[i].SetChangedFunc(func(text string) {
			inputs[i].SetLabel(swatch(label, text))
			if !syncing {
				syncing = true
				theme.SetCurrentOption(len(names) - 1)
				syncing = false
			}
		})
		form.AddFormItem(inputs[i])
	}
	theme.SetSelectedFunc(func(name string, _ int) {
		p, ok := themes[name]
		if !ok || syncing {
			return
		}
		syncing = true
		for i, f := range p.fields() {
			inputs[i].SetText(*f.Value)
		}
		syncing = false
	})

	read := func() (Config, error) {
		next := d.options.Config
		text := func(label string) string { return form.GetFormItemByLabel(label).(*tview.InputField).GetText() }
		check := func(label string) bool { return form.GetFormItemByLabel(label).(*tview.Checkbox).IsChecked() }
		var err error
		if next.RefreshSeconds, err = strconv.ParseFloat(text("Refresh (seconds)"), 64); err != nil ||
			next.RefreshSeconds < MinRefresh || next.RefreshSeconds > MaxRefresh {
			return next, fmt.Errorf("refresh must be between %g and %g seconds", MinRefresh, MaxRefresh)
		}
		_, next.Sort = form.GetFormItemByLabel("Default sort").(*tview.DropDown).GetCurrentOption()
		next.Reverse, next.RunningOnly = check("Reverse sort"), check("Running containers only")
		next.ReadOnly = check("Read-only (no actions/shell)")
		next.Shell = strings.TrimSpace(text("Shell command"))
		if next.Shell == "" {
			return next, fmt.Errorf("shell command cannot be empty")
		}
		next.HideSystemRow, next.SquareBorders = !check("Show System row"), check("Square borders")
		warn, e1 := strconv.ParseFloat(text("Gauge warning at %"), 64)
		crit, e2 := strconv.ParseFloat(text("Gauge critical at %"), 64)
		if e1 != nil || e2 != nil || warn <= 0 || crit > 100 || warn >= crit {
			return next, fmt.Errorf("gauge thresholds need 0 < warning < critical ≤ 100")
		}
		next.WarnPercent, next.CriticalPercent = warn, crit
		_, next.Theme = theme.GetCurrentOption()
		chosen := Palette{}
		for i, f := range chosen.fields() {
			value := strings.ToLower(inputs[i].GetText())
			if _, err := parseHex(value); err != nil {
				return next, fmt.Errorf("%s: %v", colourFields[i].Label, err)
			}
			if !strings.HasPrefix(value, "#") {
				value = "#" + value
			}
			*f.Value = value
		}
		if next.Theme == Custom {
			next.Colors = chosen
		}
		return next, nil
	}
	submit := func(save bool) {
		next, err := read()
		if err != nil {
			status.SetText(fmt.Sprintf("[%s]%s[-]", hex(d.critical), tview.Escape(err.Error())))
			return
		}
		d.applyConfig(next)
		d.message = "Settings applied for this session"
		if save {
			if err := SaveConfig(next); err != nil {
				d.message = "Could not save settings: " + err.Error()
			} else {
				d.message = "Settings saved to " + path
			}
		}
		d.closeOverlay()
		d.render()
	}
	form.AddButton("Save", func() { submit(true) })
	form.AddButton("Apply", func() { submit(false) })
	form.AddButton("Defaults", func() {
		def := DefaultConfig()
		form.GetFormItemByLabel("Refresh (seconds)").(*tview.InputField).SetText(format(def.RefreshSeconds))
		form.GetFormItemByLabel("Default sort").(*tview.DropDown).SetCurrentOption(0)
		for _, label := range []string{"Reverse sort", "Running containers only", "Read-only (no actions/shell)", "Square borders"} {
			form.GetFormItemByLabel(label).(*tview.Checkbox).SetChecked(false)
		}
		form.GetFormItemByLabel("Show System row").(*tview.Checkbox).SetChecked(true)
		form.GetFormItemByLabel("Gauge warning at %").(*tview.InputField).SetText(format(def.WarnPercent))
		form.GetFormItemByLabel("Gauge critical at %").(*tview.InputField).SetText(format(def.CriticalPercent))
		theme.SetCurrentOption(0)
		status.SetText(hint)
	})
	form.AddButton("Cancel", d.closeOverlay)

	form.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		item, button := form.GetFocusedItemIndex()
		if item >= 0 {
			if dd, ok := form.GetFormItem(item).(*tview.DropDown); ok && dd.IsOpen() {
				return event
			}
		}
		switch event.Key() {
		case tcell.KeyDown:
			return tcell.NewEventKey(tcell.KeyTab, 0, tcell.ModNone)
		case tcell.KeyUp:
			return tcell.NewEventKey(tcell.KeyBacktab, 0, tcell.ModNone)
		case tcell.KeyRight:
			if button >= 0 {
				return tcell.NewEventKey(tcell.KeyTab, 0, tcell.ModNone)
			}
		case tcell.KeyLeft:
			if button >= 0 {
				return tcell.NewEventKey(tcell.KeyBacktab, 0, tcell.ModNone)
			}
		}
		return event
	})

	field := tcell.StyleDefault.Background(d.border).Foreground(d.text)
	form.SetBackgroundColor(d.bg)
	// Input fields only pass the background to their inner text area, so
	// their outer box would otherwise clear to the terminal's black.
	for i := 0; i < form.GetFormItemCount(); i++ {
		if input, ok := form.GetFormItem(i).(*tview.InputField); ok {
			input.SetBackgroundColor(d.bg)
		}
	}
	form.SetLabelColor(d.text).SetFieldStyle(field).SetButtonStyle(field).
		SetButtonActivatedStyle(tcell.StyleDefault.Background(d.accent).Foreground(d.bg))
	theme.SetListStyles(field, tcell.StyleDefault.Background(d.accent).Foreground(d.bg))
	status.SetBackgroundColor(d.bg)
	status.SetBorderPadding(0, 0, 2, 2)
	// tview's Flex never clears its own area, so it gets no padding; the form
	// and status line paint every cell inside the border.
	box := tview.NewFlex().SetDirection(tview.FlexRow).AddItem(form, 0, 1, true).AddItem(status, 3, 0, false)
	box.SetBorder(true).SetBorderColor(d.border).SetTitle(" Settings ").SetTitleColor(d.accent).SetBackgroundColor(d.bg)
	d.showOverlay(box, 68, 29)
}

// applyConfig makes a new configuration live without restarting.
func (d *Dashboard) applyConfig(next Config) {
	next.Filter = d.options.Config.Filter
	d.options.Config = next
	atomic.StoreInt64(&d.refresh, int64(next.RefreshSeconds*float64(time.Second)))
	d.options.ReadOnly = next.ReadOnly || d.lockedReadOnly
	d.options.Shell = next.Shell
	d.gridWidth = -1
	d.applyTheme()
	d.rebuildList()
}
