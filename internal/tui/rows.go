package tui

import (
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/gustavofsantos/mem1/internal/memory"
)

const margin = "  "

// row is one thing that can be selected.
type row struct {
	id          string
	level       memory.Importance // stands out at the start of the line above
	left, right string            // line above the body; none when both are empty
	icon        string            // hangs to the left of the body
	title       string            // in bold, above the body
	body        string
	attached    bool // belongs to the row above, with no space between
	quiet       bool // one line of a dense list, such as the tags
}

// rows is a list with one selected row, scrolled to keep it in sight.
type rows struct {
	items  []row
	cursor int
	offset int // first visible line
	// Lines of the selected row that are out of sight, when it is taller
	// than the screen.
	above, below int
	words        []string
	want         string // id to select once it arrives
}

// set replaces the items and keeps the same one selected when it is still
// there.
func (r *rows) set(items []row) {
	id := ""
	if cur := r.current(); cur != nil {
		id = cur.id
	}
	r.items = items
	if r.want != "" && r.selectID(r.want) {
		r.want = ""
		return
	}
	r.selectID(id)
}

func (r *rows) selectID(id string) bool {
	r.cursor = max(0, min(r.cursor, len(r.items)-1))
	// The same id can be there twice: as the memory and as its reference.
	if cur := r.current(); cur != nil && cur.id == id {
		return true
	}
	for i := range r.items {
		if r.items[i].id == id {
			r.cursor = i
			return true
		}
	}
	return false
}

func (r *rows) current() *row {
	if r.cursor >= len(r.items) {
		return nil
	}
	return &r.items[r.cursor]
}

// move handles the arrow keys and reports whether the key was one. They go
// through a row that is taller than the screen before they leave it.
func (r *rows) move(key string) bool {
	switch {
	case key == "up" && r.above > 0:
		r.offset--
		r.above, r.below = r.above-1, r.below+1
	case key == "down" && r.below > 0:
		r.offset++
		r.above, r.below = r.above+1, r.below-1
	case key == "up":
		r.cursor = max(0, r.cursor-1)
	case key == "down":
		r.cursor = max(0, min(r.cursor+1, len(r.items)-1))
	default:
		return false
	}
	return true
}

func (r *rows) render(width, height int, th theme) string {
	r.above, r.below = 0, 0
	if height < 1 {
		return ""
	}
	var lines []string
	first, last := 0, 0 // lines of the selected row
	for i, item := range r.items {
		if i > 0 && !item.attached && !item.quiet {
			lines = append(lines, "")
		}
		if i == r.cursor {
			first = len(lines)
		}
		lines = append(lines, item.render(width, th, i == r.cursor, r.words)...)
		if i == r.cursor {
			last = len(lines)
		}
	}
	r.offset = max(min(first, last-height), min(r.offset, max(first, last-height)))
	r.offset = max(0, min(r.offset, len(lines)-height))
	if last-first > height {
		r.above, r.below = r.offset-first, last-height-r.offset
	}
	return strings.Join(lines[r.offset:min(len(lines), r.offset+height)], "\n")
}

func (r row) render(width int, th theme, selected bool, words []string) []string {
	style := func(s lipgloss.Style) lipgloss.Style { return s }
	if selected {
		style = th.selected
	}
	inner := width - 2*len(margin)
	pad := func(n int) string { return style(th.text).Render(strings.Repeat(" ", max(0, n))) }
	line := func(s string) string { return pad(len(margin)) + s + pad(width-len(margin)-ansi.StringWidth(s)) }

	if r.quiet {
		body := ansi.Truncate(r.body, inner-ansi.StringWidth(r.right)-2, "…")
		gap := inner - ansi.StringWidth(body) - ansi.StringWidth(r.right)
		return []string{line(style(th.text).Render(body) + pad(gap) + style(th.dim).Render(r.right))}
	}
	var out []string
	if r.left != "" || r.right != "" {
		level := ""
		switch r.level {
		case memory.Critical:
			level = style(th.bad.Bold(true)).Render("critical") + pad(2)
		case memory.High:
			level = style(th.accent).Render("high") + pad(2)
		}
		// In a narrow terminal the right side stays, as far as it fits.
		room := inner - ansi.StringWidth(level)
		right := ansi.Truncate(r.right, room, "…")
		left := ansi.Truncate(r.left, max(0, room-ansi.StringWidth(right)-2), "…")
		gap := room - ansi.StringWidth(left) - ansi.StringWidth(right)
		out = append(out, line(level+style(th.dim).Render(left)+pad(gap)+style(th.dim).Render(right)))
	}
	hang := ""
	if r.icon != "" {
		hang = r.icon + " "
	}
	hangWidth := ansi.StringWidth(hang)
	write := func(text string, font lipgloss.Style) {
		for _, text := range wrap(text, inner-hangWidth) {
			out = append(out, line(style(th.dim).Render(hang)+paint(text, font, style(th.dim), style(th.accent), words)))
			hang = strings.Repeat(" ", hangWidth)
		}
	}
	if r.title != "" {
		write(r.title, style(th.text).Bold(true))
		if r.body == "" {
			return out
		}
		out = append(out, line(""))
	}
	write(r.body, style(th.text))
	return out
}

// wrap breaks plain text into lines. Styling after wrapping keeps every
// piece of text inside its own escape sequences.
func wrap(text string, width int) []string {
	text = strings.Map(visible, strings.ReplaceAll(text, "\t", "    "))
	// Breaking only at spaces keeps #tag/sub-tag in one piece when it fits.
	return strings.Split(ansi.Wrap(text, max(1, width), " "), "\n")
}

// visible replaces control characters with a symbol. A draft can have them,
// and they would act on the terminal instead of being seen. The ones that
// change the direction of text reach past their line, so they are left out.
func visible(r rune) rune {
	switch {
	case unicode.Is(unicode.Bidi_Control, r):
		return -1
	case r == '\n' || !unicode.IsControl(r):
		return r
	case r < ' ':
		return '␀' + r
	case r == 0x7f:
		return '␡'
	}
	return unicode.ReplacementChar
}

// paint styles one line: tags and references are quiet, found words stand out.
func paint(line string, text, dim, accent lipgloss.Style, words []string) string {
	type span struct {
		from, to int
		style    lipgloss.Style
	}
	var spans []span
	for _, s := range memory.TagSpans(line) {
		spans = append(spans, span{s[0], s[1], dim})
	}
	for _, m := range memory.RefSpans(line) {
		spans = append(spans, span{m[0], m[1], dim})
	}
	for _, w := range words {
		for _, m := range regexp.MustCompile(`(?i)`+regexp.QuoteMeta(w)).FindAllStringIndex(line, -1) {
			spans = append(spans, span{m[0], m[1], accent})
		}
	}
	sort.SliceStable(spans, func(i, j int) bool { return spans[i].from < spans[j].from })
	var b strings.Builder
	at := 0
	for _, s := range spans {
		if s.from < at {
			continue
		}
		if s.from > at {
			b.WriteString(text.Render(line[at:s.from]))
		}
		b.WriteString(s.style.Render(line[s.from:s.to]))
		at = s.to
	}
	if at < len(line) {
		b.WriteString(text.Render(line[at:]))
	}
	return b.String()
}

// when writes a time as briefly as it stays clear.
func when(t, now time.Time) string {
	t, now = t.Local(), now.Local()
	day := func(t time.Time) time.Time { return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.Local) }
	switch {
	case day(t).Equal(day(now)):
		return t.Format("15:04")
	case day(t).Equal(day(now).AddDate(0, 0, -1)):
		return "yesterday"
	case t.Year() == now.Year():
		return t.Format("Jan 2")
	}
	return t.Format(time.DateOnly)
}

// byline says when a memory applies and when it was written, and marks the
// ones from agents.
func byline(m memory.Memory) string {
	s := when(m.RevisedAt, time.Now())
	if m.Author != memory.Me {
		s += " " + iconAgent
	}
	if label := m.Label(memory.Today()); label != "" {
		s = label + "  " + s
	}
	return s
}
