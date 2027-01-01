package tui

import (
	"regexp"
	"sort"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/gustavofsantos/mem1/internal/post"
)

const margin = "  "

// row is one thing that can be selected.
type row struct {
	id          string
	left, right string // line above the body; none when both are empty
	note        string // replaces right while the row is selected
	icon        string // hangs to the left of the body
	body        string
	attached    bool // belongs to the row above, with no space between
	quiet       bool // one line of a dense list, such as the tags
}

// rows is a list with one selected row, scrolled to keep it in sight.
type rows struct {
	items  []row
	cursor int
	offset int // first visible line
	words  []string
	want   string // id to select once it arrives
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
	// A thread can hold the same id twice, as a post and as a quote.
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

// move handles the arrow keys and reports whether the key was one.
func (r *rows) move(key string) bool {
	switch key {
	case "up":
		r.cursor = max(0, r.cursor-1)
	case "down":
		r.cursor = max(0, min(r.cursor+1, len(r.items)-1))
	default:
		return false
	}
	return true
}

func (r *rows) render(width, height int, th theme) string {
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
	r.offset = min(r.offset, first)
	r.offset = max(r.offset, min(last-height, first))
	r.offset = max(0, min(r.offset, len(lines)-height))
	return strings.Join(lines[r.offset:min(len(lines), r.offset+height)], "\n")
}

func (r row) render(width int, th theme, selected bool, words []string) []string {
	style := func(s lipgloss.Style) lipgloss.Style { return s }
	right := r.right
	if selected {
		style = th.selected
		if r.note != "" {
			right = r.note
		}
	}
	inner := width - 2*len(margin)
	pad := func(n int) string { return style(th.text).Render(strings.Repeat(" ", max(0, n))) }
	line := func(s string) string { return pad(len(margin)) + s + pad(width-len(margin)-ansi.StringWidth(s)) }

	if r.quiet {
		gap := inner - ansi.StringWidth(r.body) - ansi.StringWidth(right)
		return []string{line(style(th.text).Render(r.body) + pad(gap) + style(th.dim).Render(right))}
	}
	var out []string
	if r.left != "" || right != "" {
		gap := inner - ansi.StringWidth(r.left) - ansi.StringWidth(right)
		out = append(out, line(style(th.dim).Render(r.left)+pad(gap)+style(th.dim).Render(right)))
	}
	hang := ""
	if r.icon != "" {
		hang = r.icon + " "
	}
	hangWidth := ansi.StringWidth(hang)
	for i, text := range wrap(r.body, inner-hangWidth) {
		lead := pad(hangWidth)
		if i == 0 {
			lead = style(th.dim).Render(hang)
		}
		out = append(out, line(lead+paint(text, style(th.text), style(th.dim), style(th.accent), words)))
	}
	return out
}

// wrap breaks plain text into lines. Styling after wrapping keeps every
// piece of text inside its own escape sequences.
func wrap(text string, width int) []string {
	text = strings.ReplaceAll(text, "\t", "    ")
	// Breaking only at spaces keeps #tag/sub-tag in one piece when it fits.
	return strings.Split(ansi.Wrap(text, max(1, width), " "), "\n")
}

// paint styles one line: tags and references are quiet, found words stand out.
func paint(line string, text, dim, accent lipgloss.Style, words []string) string {
	type span struct {
		from, to int
		style    lipgloss.Style
	}
	var spans []span
	for _, s := range post.TagSpans(line) {
		spans = append(spans, span{s[0], s[1], dim})
	}
	for _, m := range refRE.FindAllStringIndex(line, -1) {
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

var refRE = regexp.MustCompile(`!?\[\[[0-9a-z]{6}\]\]`)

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

// byline says when a post was written and marks the ones from agents.
func byline(p post.Post) string {
	s := when(p.CreatedAt, time.Now())
	if p.Author != post.Me {
		s += " " + iconAgent
	}
	return s
}
