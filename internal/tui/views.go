package tui

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/gustavofsantos/mem1/internal/api"
	"github.com/gustavofsantos/mem1/internal/client"
	"github.com/gustavofsantos/mem1/internal/memory"
)

// maxListed is how far back a list goes; find reaches the rest.
const maxListed = 200

// listView shows the latest memories, all of them or the ones under a tag.
// Without a tag, what matters today comes first.
type listView struct {
	client *client.Client
	tag    string
	rows   rows
	loads  loads
	empty  string // what to say when there are no rows
}

func newList(c *client.Client, tag string) *listView { return &listView{client: c, tag: tag} }

func (v *listView) title() string {
	if v.tag != "" {
		return "#" + v.tag
	}
	return "recent"
}

func (v *listView) load() tea.Cmd {
	query := ""
	if v.tag != "" {
		query = "#" + v.tag
	}
	return v.loads.run(func() func() {
		found, err := v.client.Find(query, maxListed)
		if v.tag == "" && err == nil {
			var n memory.Notices
			n, err = v.client.Notices()
			first := slices.Concat(n.Critical, n.Dates)
			found = append(first, slices.DeleteFunc(found, func(m memory.Memory) bool {
				return slices.ContainsFunc(first, func(f memory.Memory) bool { return f.ID == m.ID })
			})...)
		}
		return func() {
			v.rows.set(memoryRows(found))
			v.empty = "Nothing here yet."
			if err != nil {
				v.empty = err.Error()
			}
		}
	})
}

func (v *listView) update(msg tea.KeyPressMsg) (tea.Msg, tea.Cmd) {
	switch k := msg.String(); k {
	case "enter":
		return openRow(v.client, v.rows.current()), nil
	case "f":
		if v.tag == "" {
			return push{newFind(v.client)}, nil
		}
	case "a":
		var c memory.Content
		if v.tag != "" {
			c.Fact = "#" + v.tag
		}
		return edit{draft{verb: "add", original: template(c)}}, nil
	default:
		v.rows.move(k)
	}
	return nil, nil
}

func (v *listView) keys() []key {
	var keys []key
	if v.rows.current() != nil {
		keys = append(keys, key{"enter", "open"})
	}
	if v.tag == "" {
		keys = append(keys, key{"f", "find"})
	}
	return append(keys, key{"a", "add"})
}

func (v *listView) render(width, height int, th theme) string {
	if len(v.rows.items) == 0 {
		return message(v.empty, width, th)
	}
	return v.rows.render(width, height, th)
}

// message says why there is nothing to show.
func message(text string, width int, th theme) string {
	var lines []string
	for _, line := range wrap(text, width-2*len(margin)) {
		lines = append(lines, margin+th.dim.Render(line))
	}
	return strings.Join(lines, "\n")
}

func memoryRows(memories []memory.Memory) []row {
	var items []row
	for _, m := range memories {
		item := row{id: m.ID, level: level(m), left: byline(m), body: m.Fact}
		if m.Details != "" {
			item.right = iconMore
		}
		items = append(items, item)
	}
	return items
}

// level returns the importance a memory still has.
func level(m memory.Memory) memory.Importance {
	if m.Ended(memory.Today()) {
		return memory.Normal
	}
	return m.Importance
}

func openRow(c *client.Client, r *row) tea.Msg {
	if r == nil {
		return nil
	}
	return push{newMemory(c, r.id)}
}

// findView searches as the person types. A query that is only a tag lists
// the tags that contain it.
type findView struct {
	client *client.Client
	input  textinput.Model
	rows   rows
	loads  loads
	empty  string
}

func newFind(c *client.Client) *findView {
	v := &findView{client: c, input: textinput.New()}
	v.input.Prompt = ""
	styles := v.input.Styles()
	styles.Cursor.Blink = false
	v.input.SetStyles(styles)
	v.input.Focus()
	return v
}

func (v *findView) title() string { return "find" }

// onTags reports whether the query asks for tags, and for which.
func onTags(query string) (string, bool) {
	part, ok := strings.CutPrefix(query, "#")
	return strings.ToLower(part), ok && !strings.ContainsAny(part, " \t")
}

func (v *findView) load() tea.Cmd {
	query := v.input.Value()
	if strings.TrimSpace(query) == "" {
		v.rows, v.empty = rows{}, "# lists the tags"
		return nil
	}
	part, tags := onTags(query)
	return v.loads.run(func() func() {
		var items []row
		var words []string
		var err error
		if tags {
			var all []memory.Tag
			all, err = v.client.Tags()
			items = tagRows(all, part)
		} else {
			var found []memory.Memory
			found, err = v.client.Find(query, maxListed)
			items, words = memoryRows(found), strings.Fields(memory.WithoutTags(query))
		}
		return func() {
			if query != v.input.Value() {
				return // the person kept typing
			}
			v.rows.words, v.empty = words, "Nothing found."
			if err != nil {
				v.empty = err.Error()
			}
			v.rows.set(items)
		}
	})
}

// tagRows indents subtags under their parent, which the daemon sends first.
func tagRows(tags []memory.Tag, part string) []row {
	var items []row
	shown := map[string]bool{}
	for _, t := range tags {
		if !strings.Contains(t.Name, part) {
			continue
		}
		name := "#" + t.Name
		if i := strings.LastIndex(t.Name, "/"); i >= 0 && shown[t.Name[:i]] {
			name = strings.Repeat("  ", strings.Count(t.Name, "/")) + t.Name[i:]
		}
		shown[t.Name] = true
		items = append(items, row{id: t.Name, body: name, right: fmt.Sprint(t.Memories), quiet: true})
	}
	return items
}

func (v *findView) update(msg tea.KeyPressMsg) (tea.Msg, tea.Cmd) {
	if msg.String() == "enter" {
		cur := v.rows.current()
		if cur != nil && cur.quiet {
			return push{newList(v.client, cur.id)}, nil
		}
		return openRow(v.client, cur), nil
	}
	if v.rows.move(msg.String()) {
		return nil, nil
	}
	before := v.input.Value()
	var cmd tea.Cmd
	v.input, cmd = v.input.Update(msg)
	if v.input.Value() == before {
		return nil, cmd
	}
	v.rows.cursor, v.rows.offset = 0, 0
	v.rows.items, v.empty = nil, "" // a new query starts from its best result
	return nil, tea.Batch(cmd, v.load())
}

func (v *findView) paste(msg tea.PasteMsg) tea.Cmd {
	v.input, _ = v.input.Update(msg)
	v.rows.items, v.empty = nil, ""
	return v.load()
}

func (v *findView) keys() []key {
	if v.rows.current() == nil {
		return nil
	}
	return []key{{"enter", "open"}}
}

func (v *findView) render(width, height int, th theme) string {
	v.input.SetWidth(width - 2*len(margin) - 4)
	field := margin + th.dim.Render(iconSearch) + "  " + v.input.View() + "\n\n"
	if len(v.rows.items) == 0 {
		return field + message(v.empty, width, th)
	}
	return field + v.rows.render(width, height-2, th)
}

// memoryView shows one memory. What it refers to are rows below it, so that
// they can be opened.
type memoryView struct {
	client *client.Client
	id     string
	memory memory.Full
	rows   rows
	loads  loads
	err    error
}

func newMemory(c *client.Client, id string) *memoryView { return &memoryView{client: c, id: id} }

func (v *memoryView) title() string {
	if v.memory.Fact == "" {
		return v.id
	}
	return v.memory.Fact
}

func (v *memoryView) load() tea.Cmd {
	return v.loads.run(func() func() {
		m, err := v.client.Get(v.id)
		return func() {
			if v.err = err; err != nil {
				v.rows.set(nil)
				return
			}
			v.memory = m
			items := []row{{id: m.ID, level: level(m.Memory), left: byline(m.Memory), right: m.ID, title: m.Fact, body: m.Details}}
			for _, ref := range m.References {
				fact := ref.Fact
				if ref.Deleted {
					fact += " (deleted)"
				}
				items = append(items, row{id: ref.ID, icon: iconLink, body: fact})
			}
			v.rows.set(items)
		}
	})
}

// onRef reports whether a reference is selected, not the memory itself.
func (v *memoryView) onRef() bool { return v.rows.cursor > 0 }

func (v *memoryView) update(msg tea.KeyPressMsg) (tea.Msg, tea.Cmd) {
	k := msg.String()
	if v.rows.move(k) || v.rows.current() == nil {
		return nil, nil
	}
	switch {
	case v.onRef() && k == "enter":
		return openRow(v.client, v.rows.current()), nil
	case v.onRef():
	case k == "e":
		return edit{draft{verb: "edit", id: v.id, revision: v.memory.Revision, original: template(v.memory.Content)}}, nil
	case k == "d":
		return remove{v.id}, nil
	}
	return nil, nil
}

func (v *memoryView) keys() []key {
	switch {
	case v.rows.current() == nil:
		return nil
	case v.onRef():
		return []key{{"enter", "open"}}
	}
	keys := []key{{"e", "edit"}, {"d", "delete"}}
	if v.rows.below > 0 {
		keys = append([]key{{"down", "more"}}, keys...)
	}
	return keys
}

func (v *memoryView) render(width, height int, th theme) string {
	if v.err != nil {
		return message(v.err.Error(), width, th)
	}
	return v.rows.render(width, height, th)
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

func (v *problemView) title() string { return v.draft.verb }
func (v *problemView) load() tea.Cmd { return nil }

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
		keys = append(keys, key{"s", "save"})
	}
	if v.below > 0 {
		keys = append([]key{{"down", "more"}}, keys...)
	}
	return keys
}

func (v *problemView) render(width, height int, th theme) string {
	inner := width - 2*len(margin)
	var out []string
	write := func(s string) { out = append(out, margin+s) }
	if v.current != nil {
		m := *v.current
		saved := row{level: level(m), left: byline(m), right: "changed while you were editing", title: m.Fact, body: m.Details}
		out = append(out, saved.render(width, th, false, nil)...)
		if m.Refs != "" {
			write(th.dim.Render("Refs: " + m.Refs))
		}
		write("")
		write(th.dim.Render(strings.Join(append([]string{"yours"}, v.draft.set()...), "  ")))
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
			write(paint(line, part.font, th.dim, th.accent, nil))
		}
		if fits < len(part.text) {
			over = true
			for _, line := range wrap(part.text[fits:], inner) {
				write(th.bad.Underline(true).Render(line))
			}
			write(th.bad.Render(fmt.Sprintf("%d over", memory.Len(part.text)-part.limit)))
		}
		write("")
	}
	if !over && v.current == nil {
		for _, line := range wrap(v.err.Error(), inner) {
			write(th.bad.Render(line))
		}
	}
	for len(out) > 0 && out[len(out)-1] == margin {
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
