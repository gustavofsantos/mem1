package tui

import (
	"image/color"

	"charm.land/lipgloss/v2"
)

// Nerd Font icons. Always follow one with a space: in some patched fonts
// they are wider than one cell.
const (
	iconSearch = "\uf002"
	iconNext   = "\uf054"
	iconDown   = "\uf078"
	iconMore   = "\uf036" // has details
	iconLink   = "\uf0c1"
	iconAgent  = "\U000f06a9"
)

// theme has no colors of its own. Accents are the terminal's yellow and red,
// and the quiet tones are mixed from its foreground and background.
type theme struct {
	fg, bg                       color.Color // nil until the terminal tells
	text, dim, accent, bad, line lipgloss.Style
	selected                     func(lipgloss.Style) lipgloss.Style
}

func newTheme(fg, bg color.Color) theme {
	plain := lipgloss.NewStyle()
	th := theme{
		fg: fg, bg: bg,
		text:     plain,
		dim:      plain.Faint(true),
		accent:   plain.Foreground(lipgloss.Yellow).Bold(true),
		bad:      plain.Foreground(lipgloss.Red),
		line:     plain.Faint(true),
		selected: func(s lipgloss.Style) lipgloss.Style { return s.Reverse(true) },
	}
	if fg != nil && bg != nil {
		th.dim = plain.Foreground(mix(bg, fg, 0.65))
		th.line = plain.Foreground(mix(bg, fg, 0.25))
		shade := mix(bg, fg, 0.10)
		th.selected = func(s lipgloss.Style) lipgloss.Style { return s.Background(shade) }
	}
	return th
}

// mix returns the color that is amount of the way from a to b.
func mix(a, b color.Color, amount float64) color.Color {
	ar, ag, ab, _ := a.RGBA()
	br, bg, bb, _ := b.RGBA()
	channel := func(x, y uint32) uint8 {
		return uint8((float64(x)*(1-amount) + float64(y)*amount) / 257)
	}
	return color.RGBA{channel(ar, br), channel(ag, bg), channel(ab, bb), 255}
}
