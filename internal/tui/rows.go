package tui

import (
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/gustavofsantos/mem1/internal/memory"
)

// Every screen has the same columns: what stands out, in the margin; labels
// and text; the values of the labels; and the same margin on the right.
const (
	margin      = 4
	valueColumn = 17
)

// row is one thing that can be selected.
type row struct {
	id      string // of a memory, or a tag after #
	heading string // above the row, after an empty line
	count   int    // next to the heading
	memory  memory.Memory
	block   func(width int, th theme, selected bool) []string // in place of one line
	text    string                                            // one line, cut where it does not fit
	matched []int                                             // runes of text that the filter found
	right   string
}

func (r *row) isTag() bool { return strings.HasPrefix(r.id, "#") }

// gone reports whether the row is only there so that the others do not move.
func (r *row) gone() bool { return r.memory.Deleted }

// rows is a list with one selected row, scrolled to keep it in sight.
type rows struct {
	items  []row
	cursor int
	offset int // first visible line
	// Lines of the selected row that are out of sight, when it is taller
	// than the screen.
	above, below int
	hidden       int    // rows out of sight after the visible ones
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
	// The same id can be there twice: a memory can refer to one that refers to it.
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

// skip leaves a row that is gone for the next one, or else the one before.
func (r *rows) skip() {
	for i := r.cursor; i < len(r.items); i++ {
		if !r.items[i].gone() {
			r.cursor = i
			return
		}
	}
	for i := r.cursor - 1; i >= 0; i-- {
		if !r.items[i].gone() {
			r.cursor = i
			return
		}
	}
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

// render draws the rows that fit. No row looks selected while the keys go
// somewhere else.
func (r *rows) render(width, height int, th theme, active bool) string {
	r.above, r.below, r.hidden = 0, 0, 0
	if height < 1 || len(r.items) == 0 {
		return ""
	}
	// Only blocks have more than one line, so the others are not drawn to know
	// where they are. There can be thousands.
	starts := make([]int, len(r.items)+1)
	blocks := map[int][]string{}
	line := 0
	for i := range r.items {
		item := &r.items[i]
		if item.heading != "" {
			line++
			if i > 0 {
				line++
			}
		}
		starts[i] = line
		line++
		if item.block != nil {
			blocks[i] = item.block(width, th, active && i == r.cursor)
			line += len(blocks[i]) - 1
		}
	}
	total := line
	first := starts[r.cursor]
	last := first + 1
	if block, ok := blocks[r.cursor]; ok {
		last = first + len(block)
	}
	from := first
	if r.items[r.cursor].heading != "" && height > 1 {
		from-- // the heading comes into sight with its first row
	}
	r.offset = max(min(from, last-height), min(r.offset, max(from, last-height)))
	r.offset = max(0, min(r.offset, total-height))
	if last-first > height {
		r.above, r.below = max(0, r.offset-first), max(0, last-height-r.offset)
	}

	var lines []string
	put := func(at int, text func() string) {
		if at >= r.offset && at < r.offset+height {
			for len(lines) < at-r.offset {
				lines = append(lines, "")
			}
			lines = append(lines, text())
		}
	}
	for i := range r.items {
		item, at := &r.items[i], starts[i]
		if at >= r.offset+height {
			r.hidden++
			continue
		}
		if item.heading != "" {
			put(at-1, func() string { return heading(item.heading, fmt.Sprint(item.count), width, th) })
		}
		if block, ok := blocks[i]; ok {
			for n, text := range block {
				put(at+n, func() string { return text })
			}
			continue
		}
		put(at, func() string { return item.render(width, th, active && i == r.cursor) })
	}
	return strings.Join(lines, "\n")
}

func heading(name, count string, width int, th theme) string {
	return columns(width, th.label.Render(name)+" "+th.dim.Render(count), "")
}

// columns places text at the left margin and, when it has room, at the right
// one.
func columns(width int, left, right string) string {
	inner := max(0, width-2*margin)
	right = ansi.Truncate(right, inner, "…")
	if room := inner - ansi.StringWidth(right); right != "" {
		left = ansi.Truncate(left, max(0, room-2), "…")
		left += strings.Repeat(" ", max(0, room-ansi.StringWidth(left)))
	} else {
		left = ansi.Truncate(left, inner, "…")
	}
	return strings.Repeat(" ", margin) + left + right
}

// render draws the row in one line, as wide as the screen.
func (r *row) render(width int, th theme, selected bool) string {
	style := func(s lipgloss.Style) lipgloss.Style { return s }
	if selected {
		style = th.selected
	}
	pad := func(n int) string { return style(th.text).Render(strings.Repeat(" ", max(0, n))) }
	right, mark := r.right, "  "
	font, rightFont := th.text, th.dim
	switch {
	case r.gone():
		font, right, rightFont = th.dim.Strikethrough(true), "deleted", th.bad
	case r.isTag():
	case level(r.memory) == memory.Critical:
		mark = style(th.critical).Render("!!")
	case level(r.memory) == memory.High:
		mark = pad(1) + style(th.high).Render("!")
	}
	if r.memory.Disputed != "" && !r.gone() {
		rightFont = th.bad
	}
	if mark == "  " {
		mark = pad(2)
	}
	inner := max(0, width-2*margin)
	right = ansi.Truncate(right, inner, "…")
	room := inner - ansi.StringWidth(right)
	if right != "" {
		room = max(0, room-2)
	}
	text := ansi.Truncate(r.text, room, "…")
	gap := inner - ansi.StringWidth(text) - ansi.StringWidth(right)
	return pad(1) + mark + pad(1) + highlight(text, r.matched, style(font), style(th.match)) +
		pad(gap) + style(rightFont).Render(right) + pad(margin)
}

// highlight draws text, with the runes that were found in another style.
func highlight(text string, matched []int, font, found lipgloss.Style) string {
	if len(matched) == 0 {
		return font.Render(text)
	}
	runes := []rune(text)
	var b strings.Builder
	at := 0
	for _, i := range matched {
		// A mark that combines with the letter before it stays with it.
		end := i + 1
		for end < len(runes) && unicode.Is(unicode.M, runes[end]) {
			end++
		}
		if i < at || i >= len(runes) {
			continue
		}
		if i > at {
			b.WriteString(font.Render(string(runes[at:i])))
		}
		b.WriteString(found.Render(string(runes[i:end])))
		at = end
	}
	if at < len(runes) {
		b.WriteString(font.Render(string(runes[at:])))
	}
	return b.String()
}

// clean makes text safe and short enough for one line. A tab would move what
// comes after it.
func clean(text string) string {
	return strings.ReplaceAll(strings.Map(visible, strings.ReplaceAll(text, "\t", " ")), "\n", " ")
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
// change the direction of text reach past their line, and terminals disagree on
// where a zero-width space is, so they are left out.
func visible(r rune) rune {
	switch {
	case unicode.Is(unicode.Bidi_Control, r), r == '\u200b':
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

// paint draws one line of text with its tags quiet.
func paint(line string, text, dim lipgloss.Style) string {
	spans := memory.TagSpans(line)
	sort.Slice(spans, func(i, j int) bool { return spans[i][0] < spans[j][0] })
	var b strings.Builder
	at := 0
	for _, s := range spans {
		if s[0] > at {
			b.WriteString(text.Render(line[at:s[0]]))
		}
		b.WriteString(dim.Render(line[s[0]:s[1]]))
		at = s[1]
	}
	if at < len(line) {
		b.WriteString(text.Render(line[at:]))
	}
	return b.String()
}

// plainFact is a fact as a list shows it, without tags: the ones at the end
// are left out, and the others stay as words of the sentence.
func plainFact(fact string) string {
	text := fact
	for {
		spans := memory.TagSpans(text)
		if len(spans) == 0 || spans[len(spans)-1][1] < len(text) {
			break
		}
		text = strings.TrimRight(text[:spans[len(spans)-1][0]], " ")
	}
	if text == "" {
		return fact // it only has tags
	}
	spans := memory.TagSpans(text)
	for i := len(spans) - 1; i >= 0; i-- {
		text = text[:spans[i][0]] + text[spans[i][0]+1:]
	}
	return text
}

// level returns the importance a memory still has.
func level(m memory.Memory) memory.Importance {
	if m.Ended(memory.Today()) {
		return memory.Normal
	}
	return m.Importance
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

// memoryRow is a memory in a list: when it applies, or else when it was
// written, is at the right.
func memoryRow(m memory.Memory) row {
	right := m.Label(memory.Today())
	if right == "" {
		right = when(m.RevisedAt, time.Now())
	}
	if m.Disputed != "" {
		right = "disputed · " + right
	}
	return row{id: m.ID, memory: m, text: clean(plainFact(m.Fact)), right: right}
}

// writer says who wrote a memory.
func writer(m memory.Memory) string {
	if m.Author == memory.Me {
		return "you"
	}
	return m.Author
}
