package tui

import (
	"image/color"

	"charm.land/lipgloss/v2"
)

// theme has no colors of its own. Accents are the terminal's blue, yellow, red
// and green, and the quiet tones are mixed from its foreground and background.
type theme struct {
	fg, bg                            color.Color // nil until the terminal tells
	text, dim, line                   lipgloss.Style
	label, high, critical, fresh, bad lipgloss.Style
	match                             lipgloss.Style
	selected                          func(lipgloss.Style) lipgloss.Style
}

func newTheme(fg, bg color.Color) theme {
	plain := lipgloss.NewStyle()
	th := theme{
		fg: fg, bg: bg,
		text:     plain,
		dim:      plain.Faint(true),
		line:     plain.Faint(true),
		label:    plain.Foreground(lipgloss.Blue).Bold(true),
		high:     plain.Foreground(lipgloss.Yellow).Bold(true),
		critical: plain.Foreground(lipgloss.Red).Bold(true),
		fresh:    plain.Foreground(lipgloss.Green).Bold(true),
		bad:      plain.Foreground(lipgloss.Red),
		match:    plain.Bold(true).Underline(true),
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
