package tui

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"github.com/gustavofsantos/mem1/internal/api"
	"github.com/gustavofsantos/mem1/internal/client"
	"github.com/gustavofsantos/mem1/internal/post"
)

// maxThreads is how far back a list goes; find reaches the rest.
const maxThreads = 200

// listView shows recent threads, all of them or the ones under a tag.
type listView struct {
	client *client.Client
	tag    string
	rows   rows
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
	return func() tea.Msg {
		results, err := v.client.Find(query, maxThreads)
		return loaded{func() {
			v.rows.set(resultRows(results))
			v.empty = "Nothing here yet."
			if err != nil {
				v.empty = err.Error()
			}
		}}
	}
}

func (v *listView) update(msg tea.KeyPressMsg) tea.Cmd {
	switch k := msg.String(); k {
	case "enter":
		return openRow(v.client, v.rows.current())
	case "f":
		if v.tag == "" {
			return send(push{newFind(v.client)})
		}
	case "a":
		text := ""
		if v.tag != "" {
			text = "\n\n#" + v.tag + "\n"
		}
		return send(edit{draft{verb: "add", original: text}})
	default:
		v.rows.move(k)
	}
	return nil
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
		return margin + th.dim.Render(v.empty)
	}
	return v.rows.render(width, height, th)
}

// resultRows shows the post that matched, or the first one.
func resultRows(results []post.Result) []row {
	var items []row
	for _, r := range results {
		p := r.Root
		if r.Match != nil {
			p = *r.Match
		}
		item := row{id: p.ID, left: byline(p), body: p.Body}
		if r.Posts > 1 {
			item.right = fmt.Sprintf("%s %d", iconPosts, r.Posts)
		}
		items = append(items, item)
	}
	return items
}

func openRow(c *client.Client, r *row) tea.Cmd {
	if r == nil {
		return nil
	}
	return send(push{newThread(c, r.id)})
}

// findView searches as the person types. A query that is only a tag lists
// the tags that contain it.
type findView struct {
	client *client.Client
	input  textinput.Model
	rows   rows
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
	return func() tea.Msg {
		var items []row
		var words []string
		var err error
		if tags {
			var all []post.Tag
			all, err = v.client.Tags()
			items = tagRows(all, part)
		} else {
			var results []post.Result
			results, err = v.client.Find(query, maxThreads)
			items, words = resultRows(results), strings.Fields(post.WithoutTags(query))
		}
		return loaded{func() {
			if query != v.input.Value() {
				return // the person kept typing
			}
			v.rows.words, v.empty = words, "Nothing found."
			if err != nil {
				v.empty = err.Error()
			}
			v.rows.set(items)
		}}
	}
}

// tagRows indents subtags under their parent, which the daemon sends first.
func tagRows(tags []post.Tag, part string) []row {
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
		items = append(items, row{id: t.Name, body: name, right: fmt.Sprint(t.Threads), quiet: true})
	}
	return items
}

func (v *findView) update(msg tea.KeyPressMsg) tea.Cmd {
	if msg.String() == "enter" {
		cur := v.rows.current()
		if cur != nil && cur.quiet {
			return send(push{newList(v.client, cur.id)})
		}
		return openRow(v.client, cur)
	}
	if v.rows.move(msg.String()) {
		return nil
	}
	before := v.input.Value()
	var cmd tea.Cmd
	v.input, cmd = v.input.Update(msg)
	if v.input.Value() == before {
		return cmd
	}
	v.rows.cursor, v.rows.offset = 0, 0
	v.rows.items = nil // a new query starts from its best result
	return tea.Batch(cmd, v.load())
}

func (v *findView) paste(msg tea.PasteMsg) tea.Cmd {
	v.input, _ = v.input.Update(msg)
	v.rows.items = nil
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
		return field + margin + th.dim.Render(v.empty)
	}
	return field + v.rows.render(width, height-2, th)
}

// threadView shows a whole thread. What a post quotes or links to is a row of
// its own right below it, so that it can be opened.
type threadView struct {
	client *client.Client
	id     string // post to select when the thread opens
	thread post.Thread
	rows   rows
	err    error
}

func newThread(c *client.Client, id string) *threadView {
	return &threadView{client: c, id: id, rows: rows{want: id}}
}

func (v *threadView) title() string {
	if len(v.thread.Posts) == 0 {
		return "thread"
	}
	return strings.Join(strings.Fields(post.WithoutQuotes(v.thread.Posts[0].Body)), " ")
}

// first returns the id that names the thread.
func (v *threadView) first() string {
	if len(v.thread.Posts) == 0 {
		return ""
	}
	return v.thread.Posts[0].ID
}

func (v *threadView) load() tea.Cmd {
	// Any live post finds the thread, even if the one that opened it is gone.
	ids := []string{v.id}
	for _, p := range v.thread.Posts {
		ids = append(ids, p.ID)
	}
	return func() tea.Msg {
		var thread post.Thread
		var err error
		for _, id := range ids {
			if thread, err = v.client.Thread(id); err == nil {
				break
			}
		}
		return loaded{func() {
			v.thread, v.err = thread, err
			v.rows.set(threadRows(thread))
		}}
	}
}

func threadRows(t post.Thread) []row {
	var items []row
	for _, p := range t.Posts {
		body := post.WithoutQuotes(p.Body)
		items = append(items, row{id: p.ID, left: byline(p), note: p.ID, body: body})
		for _, ref := range post.Refs(p.Body) {
			item := row{id: ref.ID, icon: iconLink, body: ref.ID, attached: true}
			if quoted := t.Quoted[ref.ID]; ref.Quote && len(quoted) > 0 {
				item.icon, item.body = iconQuote, quoted[0].Body
			}
			items = append(items, item)
		}
	}
	return items
}

// post returns the selected post, or nil when a reference is selected.
func (v *threadView) post() *post.Post {
	cur := v.rows.current()
	if cur == nil || cur.attached {
		return nil
	}
	for i := range v.thread.Posts {
		if v.thread.Posts[i].ID == cur.id {
			return &v.thread.Posts[i]
		}
	}
	return nil
}

func (v *threadView) update(msg tea.KeyPressMsg) tea.Cmd {
	k := msg.String()
	if v.rows.move(k) {
		return nil
	}
	p := v.post()
	if p == nil {
		if k == "enter" {
			return openRow(v.client, v.rows.current())
		}
		return nil
	}
	switch k {
	case "r":
		return send(edit{draft{verb: "reply", id: v.first()}})
	case "q":
		return send(edit{draft{verb: "quote", id: p.ID, original: "\n\n![[" + p.ID + "]]\n"}})
	case "e":
		return send(edit{draft{verb: "edit", id: p.ID, rev: p.Rev, original: p.Body + "\n"}})
	case "d":
		return send(remove{p.ID})
	}
	return nil
}

func (v *threadView) keys() []key {
	if v.rows.current() == nil {
		return nil
	}
	if v.post() == nil {
		return []key{{"enter", "open"}}
	}
	return []key{{"r", "reply"}, {"q", "quote"}, {"e", "edit"}, {"d", "delete"}}
}

func (v *threadView) render(width, height int, th theme) string {
	if v.err != nil {
		return margin + th.dim.Render(v.err.Error())
	}
	return v.rows.render(width, height, th)
}

// problemView shows a draft that was not saved, and why.
type problemView struct {
	draft   draft
	err     error
	current *post.Post // the version that an edit conflicts with
}

func newProblem(d draft, err error) *problemView {
	v := &problemView{draft: d, err: err}
	var failure *api.Error
	if errors.As(err, &failure) && failure.Current != nil {
		v.current = failure.Current
		v.draft.rev = failure.Current.Rev // saving again is now a choice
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

func (v *problemView) update(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "e":
		return send(edit{v.draft})
	case "s":
		if v.canSave() {
			return send(retry{v.draft})
		}
	}
	return nil
}

func (v *problemView) keys() []key {
	keys := []key{{"e", "edit"}}
	if v.canSave() {
		keys = append(keys, key{"s", "save"})
	}
	return keys
}

func (v *problemView) render(width, height int, th theme) string {
	inner := width - 2*len(margin)
	var out []string
	write := func(s string) { out = append(out, margin+s) }
	if v.current != nil {
		saved := row{left: byline(*v.current), right: "changed while you were editing", body: v.current.Body}
		out = append(out, saved.render(width, th, false, nil)...)
		write("")
		write(th.dim.Render("yours"))
	}

	parts := post.Parts(v.draft.text())
	over := slices.ContainsFunc(parts, func(p string) bool { return post.Len(p) > post.MaxChars })
	for i, part := range parts {
		fits := fitting(part)
		if over && fits == len(part) {
			continue // only the posts to fix matter
		}
		if len(parts) > 1 {
			write(th.dim.Render(fmt.Sprintf("post %d", i+1)))
		}
		for _, line := range wrap(part[:fits], inner) {
			write(paint(line, th.text, th.dim, th.accent, nil))
		}
		if fits < len(part) {
			for _, line := range wrap(part[fits:], inner) {
				write(th.bad.Underline(true).Render(line))
			}
			write(th.bad.Render(fmt.Sprintf("%d over", post.Len(part)-post.MaxChars)))
		}
		write("")
	}
	if !over && v.current == nil {
		for _, line := range wrap(v.err.Error(), inner) {
			write(th.bad.Render(line))
		}
	}
	return strings.Join(out, "\n")
}

// fitting returns how many bytes of body are within the limit.
func fitting(body string) int {
	if post.Len(body) <= post.MaxChars {
		return len(body)
	}
	runes := []rune(body)
	n := sort.Search(len(runes), func(n int) bool { return post.Len(string(runes[:n])) > post.MaxChars })
	return len(string(runes[:max(0, n-1)]))
}
