package ui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/gdamore/tcell/v2"
)

// Palette holds a theme's colours as #rrggbb strings so they read well in
// the config file.
type Palette struct {
	Background string `json:"background"`
	Text       string `json:"text"`
	Muted      string `json:"muted"`
	Accent     string `json:"accent"`
	Border     string `json:"border"`
	Secondary  string `json:"secondary"`
	Memory     string `json:"memory"`
	Warning    string `json:"warning"`
	Critical   string `json:"critical"`
}

// Custom is the theme name that uses the colours saved in the config.
const Custom = "custom"

var themeNames = []string{"midnight", "ember", "nord", "dracula", "gruvbox", "solarized", "mono"}

var themes = map[string]Palette{
	"midnight":  {"#10141f", "#dce3ef", "#65728c", "#61d6b4", "#34445e", "#ae8fe8", "#71b8ee", "#e5c07b", "#ef6b73"},
	"ember":     {"#19131b", "#dce3ef", "#65728c", "#f6ae6e", "#62405d", "#ae8fe8", "#71b8ee", "#e5c07b", "#ef6b73"},
	"nord":      {"#2e3440", "#eceff4", "#7b88a1", "#88c0d0", "#4c566a", "#b48ead", "#81a1c1", "#ebcb8b", "#bf616a"},
	"dracula":   {"#282a36", "#f8f8f2", "#6272a4", "#50fa7b", "#44475a", "#bd93f9", "#8be9fd", "#f1fa8c", "#ff5555"},
	"gruvbox":   {"#282828", "#ebdbb2", "#928374", "#b8bb26", "#504945", "#d3869b", "#83a598", "#fabd2f", "#fb4934"},
	"solarized": {"#002b36", "#93a1a1", "#586e75", "#2aa198", "#073642", "#6c71c4", "#268bd2", "#b58900", "#dc322f"},
	"mono":      {"#000000", "#d0d0d0", "#707070", "#f0f0f0", "#444444", "#a0a0a0", "#c0c0c0", "#b0b0b0", "#ffffff"},
}

func ValidTheme(name string) bool {
	_, ok := themes[name]
	return ok || name == Custom
}

// paletteFor resolves a theme name, falling back to midnight for any colour
// a custom palette leaves blank or invalid.
func paletteFor(c Config) Palette {
	if p, ok := themes[c.Theme]; ok {
		return p
	}
	p, base := c.Colors, themes["midnight"]
	for _, f := range []struct {
		v *string
		d string
	}{{&p.Background, base.Background}, {&p.Text, base.Text},
		{&p.Muted, base.Muted}, {&p.Accent, base.Accent}, {&p.Border, base.Border}, {&p.Secondary, base.Secondary},
		{&p.Memory, base.Memory}, {&p.Warning, base.Warning}, {&p.Critical, base.Critical}} {
		if _, err := parseHex(*f.v); err != nil {
			*f.v = f.d
		}
	}
	return p
}

// fields lists the palette in display order for the settings form.
func (p *Palette) fields() []struct {
	Label string
	Value *string
} {
	return []struct {
		Label string
		Value *string
	}{{"Background", &p.Background}, {"Text", &p.Text}, {"Muted text", &p.Muted}, {"Accent", &p.Accent},
		{"Borders", &p.Border}, {"Chart secondary", &p.Secondary}, {"Memory chart", &p.Memory},
		{"Warning", &p.Warning}, {"Critical", &p.Critical}}
}

// parseHex accepts #rrggbb, rrggbb or the #rgb shorthand.
func parseHex(s string) (tcell.Color, error) {
	h := strings.TrimPrefix(strings.TrimSpace(s), "#")
	if len(h) == 3 {
		h = string([]byte{h[0], h[0], h[1], h[1], h[2], h[2]})
	}
	if len(h) != 6 {
		return 0, fmt.Errorf("%q is not a #rrggbb colour", s)
	}
	v, err := strconv.ParseUint(h, 16, 32)
	if err != nil {
		return 0, fmt.Errorf("%q is not a #rrggbb colour", s)
	}
	return tcell.NewHexColor(int32(v)), nil
}

func mustHex(s string) tcell.Color {
	c, _ := parseHex(s)
	return c
}
