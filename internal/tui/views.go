package tui

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/gustavofsantos/mem1/internal/api"
	"github.com/gustavofsantos/mem1/internal/client"
	"github.com/gustavofsantos/mem1/internal/memory"
)

// maxListed is far more memories than anyone reads; it only bounds the work.
const maxListed = 10000

// listView shows all the memories in one list: what matters today comes first,
// and then the latest. The filter finds some of them, and tags.
//
// Nothing that others write moves a row under the cursor: what changes does so
// in its place, and what is new waits for g.
type listView struct {
	client *client.Client
	log    string  // the path, for when there is nothing to show
	all    []entry // in the order on screen
	fresh  []entry // as the daemon has them
	tags   []memory.Tag
	rows   rows
	input  textinput.Model
	typing bool
	tag    string // opened from the filter, which then has its name
	loads  loads
	loaded bool
	err    error
}

func newList(c *client.Client, log string) *listView {
	v := &listView{client: c, log: log, input: textinput.New()}
	v.input.Prompt = ""
	styles := v.input.Styles()
	styles.Cursor.Blink = false
	v.input.SetStyles(styles)
	return v
}

func (v *listView) load() tea.Cmd {
	return v.loads.run(func() func() {
		found, err := v.client.Find("", maxListed)
		var n memory.Notices
		if err == nil {
			n, err = v.client.Notices()
		}
		var tags []memory.Tag
		if err == nil {
			tags, err = v.client.Tags()
		}
		first := slices.Concat(n.Critical, n.Dates)
		seen := map[string]bool{}
		var fresh []entry
		for _, m := range slices.Concat(first, found) {
			if !seen[m.ID] {
				seen[m.ID] = true
				fresh = append(fresh, newEntry(m))
			}
		}
		return func() {
			if v.err = err; err != nil {
				return
			}
			v.fresh, v.tags, v.loaded = fresh, tags, true
			v.merge()
		}
	})
}

// merge brings what the daemon has to the rows on screen, each in its place.
func (v *listView) merge() {
	shown := map[string]int{}
	for i := range v.all {
		shown[v.all[i].memory.ID] = i
		v.all[i].memory.Deleted, v.all[i].row.memory.Deleted = true, true
	}
	written := false // what this person just added, which they expect to see
	for _, e := range v.fresh {
		if i, ok := shown[e.memory.ID]; ok {
			v.all[i] = e
		} else if e.memory.ID == v.rows.want {
			written = true
		}
	}
	if written || len(v.all) == 0 {
		v.all = slices.Clone(v.fresh)
	}
	v.show()
}

// news returns how many memories are not on screen yet.
func (v *listView) news() int {
	shown := map[string]bool{}
	for _, e := range v.all {
		shown[e.memory.ID] = true
	}
	n := 0
	for _, e := range v.fresh {
		if !shown[e.memory.ID] {
			n++
		}
	}
	return n
}

// refresh shows the list as the daemon has it. Only keys that move the list
// anyway do this.
func (v *listView) refresh() {
	v.all = slices.Clone(v.fresh)
	v.show()
}

func (v *listView) filtered() bool { return v.tag != "" || strings.TrimSpace(v.input.Value()) != "" }

// show makes the rows from the memories and the filter.
func (v *listView) show() {
	var items []row
	if v.tag != "" || !v.filtered() {
		for i := range v.all {
			if v.tag == "" || v.all[i].under(v.tag) {
				items = append(items, v.all[i].row)
			}
		}
		v.rows.set(items)
		return
	}
	type scored struct {
		row
		score int
	}
	q := parseQuery(v.input.Value())
	var found []scored
	for i := range v.all {
		if score, matched, ok := q.score(&v.all[i]); ok {
			r := v.all[i].row
			r.matched = matched
			found = append(found, scored{r, score})
		}
	}
	slices.SortStableFunc(found, func(a, b scored) int { return a.score - b.score })
	items = q.tags(v.tags)
	if len(items) > 0 {
		items[0].heading, items[0].count = "Tags", len(items)
	}
	for i, f := range found {
		if i == 0 {
			f.heading, f.count = "Memories", len(found)
		}
		items = append(items, f.row)
	}
	v.rows.set(items)
}

func tagRow(t memory.Tag, matched []int) row {
	return row{id: "#" + t.Name, text: clean("#" + t.Name), matched: matched, right: fmt.Sprint(t.Memories)}
}

// restart shows the filter's results from the first one.
func (v *listView) restart() {
	v.rows.items, v.rows.cursor, v.rows.offset = nil, 0, 0
	v.refresh()
}

func (v *listView) header() [2]field {
	total, found := 0, 0
	for i := range v.all {
		if !v.all[i].memory.Deleted {
			total++
		}
	}
	for i := range v.rows.items {
		if r := &v.rows.items[i]; !r.isTag() && !r.gone() {
			found++
		}
	}
	count := field{label: "Memories:", value: fmt.Sprint(total)}
	if v.filtered() {
		count.value = fmt.Sprintf("%d of %d", found, total)
	}
	if !v.loaded {
		count.value, count.quiet = "", true
		if v.err != nil {
			count.value, count.quiet = "unknown", false
		}
	}
	filter := field{label: "Filter:", value: clean(v.input.Value()), key: key{"f", "filter"}}
	switch {
	case v.typing:
		filter.key = key{}
		filter.input = func(width int) string {
			v.input.SetWidth(max(1, width-1)) // and the cursor
			return v.input.View()
		}
	case !v.filtered():
		filter.value, filter.quiet = "none", true
	}
	return [2]field{count, filter}
}

func (v *listView) find() {
	v.typing = true
	v.input.Focus()
	v.input.CursorEnd()
}

func (v *listView) update(msg tea.KeyPressMsg) (tea.Msg, tea.Cmd) {
	k, cur := msg.String(), v.rows.current()
	if v.typing {
		switch k {
		case "enter", "down":
			if cur == nil {
				return nil, nil
			}
			v.typing = false
			v.input.Blur()
			v.rows.cursor = max(0, slices.IndexFunc(v.rows.items, func(r row) bool { return !r.isTag() }))
			return nil, nil
		case "up":
			return nil, nil
		}
		return nil, v.typed(msg)
	}
	switch {
	case k == "g" && v.news() > 0:
		v.refresh()
	case k == "enter" && cur == nil && v.err != nil:
		return nil, v.load()
	case k == "enter" && cur != nil && cur.isTag():
		v.tag = cur.id[1:]
		v.input.SetValue(cur.id)
		v.restart()
	default:
		if !v.rows.move(k) {
			return act(v.client, k, cur), nil
		}
	}
	return nil, nil
}

// typed gives a key or a pasted text to the filter.
func (v *listView) typed(msg tea.Msg) tea.Cmd {
	before := v.input.Value()
	var cmd tea.Cmd
	v.input, cmd = v.input.Update(msg)
	if v.input.Value() != before {
		v.tag = ""
		v.restart()
	}
	return cmd
}

func (v *listView) back() bool {
	if !v.typing && !v.filtered() {
		return false
	}
	v.typing, v.tag = false, ""
	v.input.Blur()
	v.input.Reset()
	v.refresh()
	return true
}

func (v *listView) keys() []key {
	cur := v.rows.current()
	esc := key{"esc", ""}
	if v.typing || v.filtered() {
		esc.label = "clear"
	}
	switch {
	case v.typing && cur == nil:
		return []key{esc}
	case v.typing:
		return []key{{"enter", "results"}, esc}
	case cur == nil && v.err != nil:
		return []key{{"enter", "try again"}, esc}
	case cur == nil && !v.loaded:
		return []key{esc}
	case cur == nil:
		return []key{{"a", "add"}, {"?", "keys"}, esc}
	case cur.isTag():
		return []key{{"enter", "open"}, {"?", "keys"}, esc}
	}
	return append(actions(cur, true), key{"?", "keys"}, esc)
}

func (v *listView) more(th theme) string {
	if n := v.news(); n > 0 && v.loaded {
		text := "1 new memory"
		if n > 1 {
			text = fmt.Sprintf("%d new memories", n)
		}
		return th.fresh.Render(text) + "   " + hint(key{"g", "show"}, th)
	}
	return v.rows.more(th)
}

func (v *listView) deleted(id string) {
	for i := range v.all {
		if v.all[i].memory.ID == id {
			v.all[i].memory.Deleted, v.all[i].row.memory.Deleted = true, true
		}
	}
	v.fresh = slices.DeleteFunc(v.fresh, func(e entry) bool { return e.memory.ID == id })
	v.show()
	v.rows.skip()
}

func (v *listView) render(width, height int, th theme) string {
	if len(v.rows.items) > 0 {
		return v.rows.render(width, height, th, !v.typing)
	}
	var out []string
	write := func(text string, font lipgloss.Style) {
		for _, line := range wrap(text, width-2*margin) {
			out = append(out, columns(width, font.Render(line), ""))
		}
	}
	switch {
	case v.err != nil:
		write(v.err.Error(), th.bad)
		out = append(out, "")
		write("What happened is in "+v.log, th.dim)
	case !v.loaded:
	case v.filtered():
		write("Nothing found.", th.dim)
	default:
		write("Nothing here yet.", th.text.Bold(true))
		out = append(out, "")
		write("Agents save what they learn here. To teach them, add this line to the AGENTS.md of each project:", th.text)
		out = append(out, "")
		write("Run `m1 guide` before you start a task, and follow it.", th.label)
		out = append(out, "")
		write("Or write the first memory yourself.", th.text)
	}
	return strings.Join(out, "\n")
}

// more says how much is below what is on screen.
func (r *rows) more(th theme) string {
	switch {
	case r.hidden > 0:
		return th.dim.Render(fmt.Sprintf("%d more below", r.hidden))
	case r.below > 0:
		return th.dim.Render("more below")
	}
	return ""
}

// actions are the keys that work on a memory, the same everywhere.
func actions(r *row, opens bool) []key {
	if r.gone() {
		return nil
	}
	keys := []key{{"e", "edit"}, {"c", "copy id"}, {"d", "delete"}}
	if opens {
		keys = append([]key{{"enter", "open"}}, keys...)
	}
	return keys
}

// act returns what a key does to the selected memory.
func act(c *client.Client, k string, r *row) tea.Msg {
	if r == nil || r.isTag() || r.gone() {
		return nil
	}
	switch k {
	case "enter":
		return push{newMemory(c, r.memory)}
	case "e":
		return edit{draft{verb: "edit", id: r.id, revision: r.memory.Revision, original: template(r.memory.Content)}}
	case "c":
		return copied{r.id}
	case "d":
		return remove{r.id}
	}
	return nil
}

// memoryView shows one memory and, below it, the ones it refers to and the ones
// that refer to it.
type memoryView struct {
	client *client.Client
	id     string
	memory memory.Full
	rows   rows
	loads  loads
	err    error
}

// newMemory shows at once what the row before it had, so that no key is lost.
func newMemory(c *client.Client, m memory.Memory) *memoryView {
	v := &memoryView{client: c, id: m.ID}
	v.show(memory.Full{Memory: m})
	return v
}

func (v *memoryView) header() [2]field {
	return [2]field{{label: "Memory:", value: v.id}, tagsOf(v.memory.Text())}
}

// tagsOf lists the tags of a text, which the fact does not show.
func tagsOf(text string) field {
	f := field{label: "Tags:", value: "none", quiet: true}
	if tags := memory.Tags(text); len(tags) > 0 {
		f.value = clean("#" + strings.Join(tags, " #"))
	}
	return f
}

func (v *memoryView) load() tea.Cmd {
	return v.loads.run(func() func() {
		m, err := v.client.Get(v.id)
		return func() {
			if v.err = err; err != nil {
				v.rows.set(nil)
				return
			}
			v.show(m)
		}
	})
}

func (v *memoryView) show(m memory.Full) {
	v.memory = m
	items := []row{{id: m.ID, memory: m.Memory, block: v.block}}
	for _, section := range []struct {
		name string
		rows []memory.Memory
	}{{"Refers to", m.References}, {"Referred to by", m.ReferredBy}} {
		for i, other := range section.rows {
			r := memoryRow(other)
			if i == 0 {
				r.heading, r.count = section.name, len(section.rows)
			}
			items = append(items, r)
		}
	}
	v.rows.set(items)
}

// block draws the memory itself.
func (v *memoryView) block(width int, th theme, selected bool) []string {
	m, inner := v.memory, width-2*margin
	var out []string
	for _, line := range wrap(plainFact(m.Fact), inner) {
		line = columns(width, line, "")
		font := th.text.Bold(true)
		if selected {
			font = th.selected(font)
			line += strings.Repeat(" ", max(0, width-lipgloss.Width(line)))
		}
		out = append(out, font.Render(line))
	}
	out = append(out, "")
	if m.Details != "" {
		for _, line := range wrap(m.Details, inner) {
			out = append(out, columns(width, paint(line, th.text, th.dim), ""))
		}
		out = append(out, "")
	}
	meta := func(name, value string, font lipgloss.Style) {
		out = append(out, field{label: name, value: value}.render(width, th, font))
	}
	for _, d := range m.Disputes {
		said := fmt.Sprintf("%s, says %s, %s: %s", d.Verdict, d.Author, when(d.At, time.Now()), clean(d.Reason))
		if d.Author == memory.Me {
			said = fmt.Sprintf("%s, you said, %s: %s", d.Verdict, when(d.At, time.Now()), clean(d.Reason))
		}
		name := "Disputed:"
		for _, line := range wrap(said, width-margin-valueColumn) {
			meta(name, line, th.bad)
			name = ""
		}
	}
	switch m.Importance {
	case memory.Critical:
		meta("Importance:", "critical", th.critical)
	case memory.High:
		meta("Importance:", "high", th.high)
	}
	if label := m.Label(memory.Today()); label != "" {
		meta("Applies:", label, th.text)
	}
	if m.RRule != "" {
		meta("Repeats:", m.RRule, th.text)
	}
	meta("Written:", when(m.RevisedAt, time.Now())+", by "+writer(m.Memory), th.text)
	return out
}

func (v *memoryView) update(msg tea.KeyPressMsg) (tea.Msg, tea.Cmd) {
	k := msg.String()
	if v.rows.move(k) || k == "enter" && v.rows.cursor == 0 {
		return nil, nil
	}
	return act(v.client, k, v.rows.current()), nil
}

func (v *memoryView) back() bool { return false }

func (v *memoryView) keys() []key {
	esc := key{"esc", ""}
	if v.rows.current() == nil {
		return []key{esc}
	}
	return append(actions(v.rows.current(), v.rows.cursor > 0), key{"?", "keys"}, esc)
}

func (v *memoryView) more(th theme) string { return v.rows.more(th) }

func (v *memoryView) deleted(id string) {
	for i := range v.rows.items {
		if v.rows.items[i].id == id {
			v.rows.items[i].memory.Deleted = true
		}
	}
	v.rows.skip()
}

func (v *memoryView) render(width, height int, th theme) string {
	if v.err != nil {
		var out []string
		for _, line := range wrap(v.err.Error(), width-2*margin) {
			out = append(out, columns(width, th.bad.Render(line), ""))
		}
		return strings.Join(out, "\n")
	}
	return v.rows.render(width, height, th, true)
}

// problemView shows a draft that was not saved, and why.
type problemView struct {
	draft   draft
	err     error
	current *memory.Memory // the revision that an edit conflicts with
	offset  int            // first visible line
	below   int            // lines out of sight after the visible ones
}

func newProblem(d draft, err error) *problemView {
	v := &problemView{draft: d, err: err}
	var failure *api.Error
	if errors.As(err, &failure) && failure.Current != nil {
		v.current = failure.Current
		v.draft.revision = failure.Current.Revision // saving again is now a choice
	}
	return v
}

func (v *problemView) header() [2]field {
	what := field{label: "Not saved:", value: "new memory"}
	if v.draft.id != "" {
		what.value = v.draft.id
	}
	if v.current != nil {
		by := fmt.Sprintf("%s, %s, while you were editing", writer(*v.current), when(v.current.RevisedAt, time.Now()))
		return [2]field{what, {label: "Changed by:", value: by}}
	}
	return [2]field{what, tagsOf(v.draft.text())}
}

func (v *problemView) load() tea.Cmd  { return nil }
func (v *problemView) back() bool     { return false }
func (v *problemView) deleted(string) {}

// canSave reports whether saving the same text again can work.
func (v *problemView) canSave() bool {
	var failure *api.Error
	return v.current != nil || !errors.As(v.err, &failure)
}

func (v *problemView) update(msg tea.KeyPressMsg) (tea.Msg, tea.Cmd) {
	switch msg.String() {
	case "up":
		v.offset = max(0, v.offset-1)
	case "down":
		if v.below > 0 {
			v.offset, v.below = v.offset+1, v.below-1
		}
	case "e":
		return edit{v.draft}, nil
	case "s":
		if v.canSave() {
			return retry{v.draft}, nil
		}
	}
	return nil, nil
}

func (v *problemView) keys() []key {
	keys := []key{{"e", "edit"}}
	if v.canSave() {
		keys = append(keys, key{"s", "save yours"})
	}
	return append(keys, key{"esc", ""})
}

func (v *problemView) more(th theme) string {
	if v.below > 0 {
		return th.dim.Render("more below")
	}
	return ""
}

func (v *problemView) render(width, height int, th theme) string {
	inner := width - 2*margin
	var out []string
	write := func(s string) { out = append(out, columns(width, s, "")) }
	if v.current != nil {
		m := *v.current
		out = append(out, heading("Saved now", "", width, th))
		for _, line := range wrap(m.Fact, inner) {
			write(paint(line, th.text.Bold(true), th.dim))
		}
		if m.Details != "" {
			for _, line := range wrap(m.Details, inner) {
				write(paint(line, th.text, th.dim))
			}
		}
		for _, line := range wrap(strings.Join(fieldsOf(m.Content), "  "), inner) {
			write(th.dim.Render(line))
		}
		out = append(out, "", heading("Yours", "", width, th))
	}

	fact, details := memory.Split(v.draft.text())
	over := false
	for _, part := range []struct {
		text  string
		limit int
		font  lipgloss.Style
	}{{fact, memory.MaxFact, th.text.Bold(true)}, {details, memory.MaxDetails, th.text}} {
		if part.text == "" {
			continue
		}
		fits := fitting(part.text, part.limit)
		for _, line := range wrap(part.text[:fits], inner) {
			write(paint(line, part.font, th.dim))
		}
		if fits < len(part.text) {
			over = true
			for _, line := range wrap(part.text[fits:], inner) {
				write(th.bad.Underline(true).Render(line))
			}
			write(th.bad.Render(fmt.Sprintf("%d over", memory.Len(part.text)-part.limit)))
		}
		out = append(out, "")
	}
	if set := v.draft.set(); len(set) > 0 {
		for _, line := range wrap(strings.Join(set, "  "), inner) {
			write(th.dim.Render(line))
		}
		out = append(out, "")
	}
	if !over && v.current == nil {
		for _, line := range wrap(v.err.Error(), inner) {
			write(th.bad.Render(line))
		}
	}
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	v.offset = max(0, min(v.offset, len(out)-height))
	end := min(len(out), v.offset+height)
	v.below = len(out) - end
	return strings.Join(out[v.offset:end], "\n")
}

// fitting returns how many bytes of text are within limit.
func fitting(text string, limit int) int {
	if memory.Len(text) <= limit {
		return len(text)
	}
	runes := []rune(text)
	n := sort.Search(len(runes), func(n int) bool { return memory.Len(string(runes[:n])) > limit })
	return len(string(runes[:max(0, n-1)]))
}
