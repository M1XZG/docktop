package ui

import (
	"math"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

type chart struct {
	*tview.Box
	first, second []float64
	caption, note string
	minimum       float64
	a, b, grid    tcell.Color
}

func newChart(title string) *chart {
	box := tview.NewBox().SetBorder(true).SetTitle(" " + title + " ")
	return &chart{Box: box}
}

func (g *chart) Draw(screen tcell.Screen) {
	g.Box.DrawForSubclass(screen, g)
	x, y, w, h := g.GetInnerRect()
	if w < 2 || h < 3 {
		return
	}
	style := tcell.StyleDefault.Background(g.GetBackgroundColor())
	tview.Print(screen, g.caption, x, y, w, tview.AlignLeft, g.a)
	tview.Print(screen, g.note, x, y+h-1, w, tview.AlignLeft, g.grid)
	y++
	h -= 2
	max := g.minimum
	for _, s := range [][]float64{g.first, g.second} {
		for _, v := range s {
			if v > max {
				max = v
			}
		}
	}
	if max <= 0 {
		max = 1
	}
	for row := 0; row < h; row++ {
		for col := 0; col < w; col++ {
			r := ' '
			if row == h/2 || row == h-1 {
				r = '·'
			}
			screen.SetContent(x+col, y+row, r, nil, style.Foreground(g.grid))
		}
	}
	for index, s := range [][]float64{g.first, g.second} {
		start := 0
		if len(s) > w {
			start = len(s) - w
		}
		offset := w - (len(s) - start)
		color := g.a
		if index == 1 {
			color = g.b
		}
		for i, v := range s[start:] {
			height := math.Max(0, math.Min(float64(h), v/max*float64(h)))
			for row := 0; row < h; row++ {
				level := height - float64(row)
				if level <= 0 {
					break
				}
				part := int(math.Ceil(math.Min(1, level)*8)) - 1
				r := []rune("▁▂▃▄▅▆▇█")[part]
				screen.SetContent(x+offset+i, y+h-row-1, r, nil, style.Foreground(color))
			}
		}
	}
}
