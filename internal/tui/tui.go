// Package tui is the terminal interface for people.
//
// The screen is a stack of views. Opening something pushes a view and esc
// pops it, so the one below is always as it was left. Every screen is two
// fields, the top view, a line that says what happened and a line of keys.
package tui

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/atotto/clipboard"
	"github.com/charmbracelet/x/ansi"

	"github.com/gustavofsantos/mem1/internal/api"
	"github.com/gustavofsantos/mem1/internal/client"
	"github.com/gustavofsantos/mem1/internal/memory"
)

// maxWidth keeps lines readable in wide terminals; the column is centered.
const maxWidth = 80

// Run shows the interface until the person leaves it.
func Run(c *client.Client, dir string) error {
	p := tea.NewProgram(newApp(c, dir))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go c.Watch(ctx, func() { p.Send(changed{}) })
	_, err := p.Run()
	return err
}

// view is one screen of the stack.
type view interface {
	header() [2]field
	// load returns a command that reads again what the view shows.
	load() tea.Cmd
	// update handles a key. What the app has to do is the message: it happens
	// before the next key, which may be there already. The command is for the
	// background.
	update(tea.KeyPressMsg) (tea.Msg, tea.Cmd)
	// back undoes one step inside the view, if there is one, before esc leaves it.
	back() bool
	// deleted keeps the memory in sight, so that nothing moves, as deleted.
	deleted(id string)
	render(width, height int, th theme) string
	// more says what is out of sight, after a render.
	more(theme) string
	// keys ends with esc, whose label is empty when it leaves the view.
	keys() []key
}

// field is a line at the top of the screen.
type field struct {
	label, value string
	quiet        bool
	key          key                    // at the right
	input        func(width int) string // what is being typed, in place of value
}

func (f field) render(width int, th theme, font lipgloss.Style) string {
	if f.quiet {
		font = th.dim
	}
	right := ""
	if f.key.name != "" && width >= 50 {
		right = hint(f.key, th)
	}
	label := f.label + strings.Repeat(" ", max(1, valueColumn-margin-len(f.label)))
	value := ""
	if f.input != nil {
		value = f.input(width - 2*margin - len(label))
	} else {
		value = font.Render(f.value)
	}
	return columns(width, th.label.Render(label)+value, right)
}

// key is one action offered at the bottom of the screen.
type key struct{ name, label string }

// Each key has its own place, whatever else the screen offers.
var places = map[string]int{"enter": 4, "a": 4, "e": 17, "c": 30, "s": 30, "d": 45, "?": 58, "esc": 67}

func hint(k key, th theme) string { return th.text.Render(k.name) + " " + th.dim.Render(k.label) }

// Messages that views send to the app.
type (
	push    struct{ view view }
	edit    struct{ draft draft }
	remove  struct{ id string }
	retry   struct{ draft draft }
	copied  struct{ id string }
	changed struct{} // something was written, here or by an agent
	// loaded carries the result of a load. Running it in the update loop is
	// what makes it safe to change the view.
	loaded struct{ apply func() }
	// removed, edited and saved report how an action ended.
	removed struct {
		id   string
		refs int // memories that refer to it
		err  error
	}
	edited struct {
		draft draft
		err   error
	}
	saved struct {
		draft draft
		id    string // the new or edited memory
		err   error
	}
	restored struct {
		id  string
		err error
	}
)

// loads keeps the loads of one view in order: they run at the same time, and
// an older one that ends later must not bring back what it read.
type loads struct{ started, applied int }

// run reads in the background and then applies what read returned.
func (l *loads) run(read func() (apply func())) tea.Cmd {
	l.started++
	n := l.started
	return func() tea.Msg {
		apply := read()
		return loaded{func() {
			if n > l.applied {
				l.applied = n
				apply()
			}
		}}
	}
}

type app struct {
	client        *client.Client
	dir           string
	stack         []view
	width, height int
	theme         theme
	undo          []string // ids of the deletions that can be undone
	refs          int      // memories that refer to the last one
	help          bool     // all the keys are on screen
	unlock        func()   // lets agents change the memory in the editor again
	busy          bool     // a draft or a deletion is not finished, one at a time
	// What the last action did, or why it failed, until the next key.
	info, notice string
}

func newApp(c *client.Client, dir string) *app {
	return &app{client: c, dir: dir, theme: newTheme(nil, nil), unlock: func() {}, stack: []view{newList(c, api.Log(dir))}}
}

func (a *app) top() view { return a.stack[len(a.stack)-1] }

// list is the first screen, below all the others.
func (a *app) list() *listView { return a.stack[0].(*listView) }

func (a *app) Init() tea.Cmd {
	return tea.Batch(tea.RequestForegroundColor, tea.RequestBackgroundColor, a.top().load())
}

func (a *app) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		a.width, a.height = msg.Width, msg.Height
	case tea.ForegroundColorMsg:
		a.theme = newTheme(msg.Color, a.theme.bg)
	case tea.BackgroundColorMsg:
		a.theme = newTheme(a.theme.fg, msg.Color)
	case tea.KeyPressMsg:
		return a, a.press(msg)

	case tea.PasteMsg:
		if a.list().typing && len(a.stack) == 1 {
			return a, a.list().typed(msg)
		}

	case loaded:
		msg.apply()
	case changed:
		return a, a.top().load()
	case push:
		a.stack, a.undo = append(a.stack, msg.view), nil
		return a, msg.view.load()

	case remove:
		if a.busy {
			return a, nil // the key was pressed twice
		}
		a.busy = true
		return a, func() tea.Msg {
			m, err := a.client.Get(msg.id)
			if err == nil {
				err = a.client.Delete(msg.id, memory.Me)
			}
			return removed{msg.id, len(m.ReferredBy), err}
		}
	case removed:
		a.busy = false
		if msg.err != nil {
			a.notice = msg.err.Error()
			return a, nil
		}
		a.undo, a.refs = append(a.undo, msg.id), msg.refs
		for _, v := range a.stack {
			v.deleted(msg.id)
		}
		if t, ok := a.top().(*memoryView); ok && t.id == msg.id {
			return a, a.pop()
		}
		return a, a.top().load()
	case restored:
		if msg.err != nil {
			a.notice, a.undo = msg.err.Error(), append(a.undo, msg.id) // it can be tried again
		}
		return a, a.top().load()

	case copied:
		a.info = "Copied " + msg.id
		// One of them reaches the clipboard: the terminal, which also works over
		// ssh, or a command of the system.
		return a, tea.Batch(tea.SetClipboard(msg.id), func() tea.Msg { clipboard.WriteAll(msg.id); return nil })

	case edit:
		if a.busy {
			return a, nil
		}
		a.undo = nil
		cmd, err := msg.draft.open(filepath.Join(a.dir, "drafts"))
		if err != nil {
			a.notice = err.Error()
			return a, nil
		}
		a.busy = true
		if msg.draft.id != "" {
			a.unlock = a.client.Lock(msg.draft.id)
		}
		return a, tea.ExecProcess(cmd, func(err error) tea.Msg { return edited{msg.draft, err} })
	case edited:
		a.busy = false
		if msg.err != nil && !isExit(msg.err) {
			a.unlock()
			msg.draft.finished(false) // a draft nobody saw must not come back
			a.notice = "the editor did not open; set $EDITOR to one that is installed (" + msg.err.Error() + ")"
			return a, nil
		}
		if !msg.draft.finished(msg.err == nil) {
			a.unlock()
			return a, a.top().load()
		}
		return a, a.save(msg.draft)
	case retry:
		if a.busy {
			return a, nil
		}
		return a, a.save(msg.draft)
	case saved:
		a.busy = false
		a.unlock()
		_, onProblem := a.top().(*problemView)
		if msg.err != nil {
			if onProblem {
				a.stack = a.stack[:len(a.stack)-1]
			}
			a.stack = append(a.stack, newProblem(msg.draft, msg.err))
			return a, nil
		}
		if onProblem {
			a.stack = a.stack[:len(a.stack)-1]
		}
		a.list().rows.want = msg.id // keep what was just written in sight
		return a, a.top().load()
	}
	return a, nil
}

func (a *app) press(msg tea.KeyPressMsg) tea.Cmd {
	a.info, a.notice = "", ""
	k, help := msg.String(), a.help
	a.help = false
	typing := a.list().typing && len(a.stack) == 1
	_, onProblem := a.top().(*problemView)
	switch {
	case k == "ctrl+c":
		return tea.Quit
	case help && (k == "esc" || k == "?"):
		return nil
	case k == "esc":
		if a.top().back() {
			return nil
		}
		a.undo = nil
		return a.pop()
	case typing:
	case k == "ctrl+z":
		if n := len(a.undo); n > 0 {
			id := a.undo[n-1]
			a.undo, a.refs = a.undo[:n-1], 0
			a.list().rows.want = id
			return func() tea.Msg { return restored{id, a.client.Restore(id)} }
		}
		return nil
	case onProblem:
	case k == "?":
		a.help = slices.ContainsFunc(a.top().keys(), func(k key) bool { return k.name == "?" })
		return nil
	case k == "f":
		a.undo, a.stack = nil, a.stack[:1]
		a.list().find()
		return a.list().load()
	case k == "a":
		var c memory.Content
		if tag := a.list().tag; tag != "" && len(a.stack) == 1 {
			c.Fact = "#" + tag
		}
		_, cmd := a.Update(edit{draft{verb: "add", original: template(c)}})
		return cmd
	}
	act, cmd := a.top().update(msg)
	if act == nil {
		return cmd
	}
	_, next := a.Update(act)
	return tea.Batch(cmd, next)
}

func (a *app) pop() tea.Cmd {
	if len(a.stack) == 1 {
		return tea.Quit
	}
	a.stack = a.stack[:len(a.stack)-1]
	return a.top().load()
}

func (a *app) save(d draft) tea.Cmd {
	a.busy = true
	return func() tea.Msg {
		id, err := d.save(a.client)
		return saved{d, id, err}
	}
}

func (a *app) View() tea.View {
	v := tea.NewView("")
	v.AltScreen = true
	const chrome = 5 // two fields, blank, what happened, keys
	if a.width < 20 || a.height <= chrome {
		v.SetContent(ansi.Truncate("too small", a.width, ""))
		return v
	}
	width := min(a.width, maxWidth)
	th := a.theme
	// What went wrong is shown whole, as far as there is room for it.
	var notice []string
	if a.notice != "" {
		notice = wrap(a.notice, width-2*margin)
		notice = notice[:min(len(notice), a.height-chrome)]
	}
	var help []string
	if a.help {
		help = a.keys(width)
	}
	height := a.height - chrome - max(0, len(notice)-1)
	help = help[:min(len(help), height)]
	var lines []string
	for _, f := range a.top().header() {
		lines = append(lines, f.render(width, th, th.text))
	}
	lines = append(lines, "")
	body := strings.Split(a.top().render(width, height-len(help), th), "\n")
	lines = append(lines, body[:min(len(body), height-len(help))]...)
	for len(lines) < 3+height-len(help) {
		lines = append(lines, "")
	}
	lines = append(lines, help...)
	for _, line := range notice {
		lines = append(lines, columns(width, th.bad.Render(line), ""))
	}
	if notice == nil {
		lines = append(lines, columns(width, a.status(), a.top().more(th)))
	}
	lines = append(lines, a.footer(width))

	left := strings.Repeat(" ", (a.width-width)/2)
	v.SetContent(left + strings.Join(lines, "\n"+left))
	return v
}

// status says what the last action did, and how to take it back.
func (a *app) status() string {
	th := a.theme
	switch {
	case a.info != "":
		return th.text.Bold(true).Render(a.info) + "   " + th.dim.Render("It goes in Refs, in another memory.")
	case len(a.undo) == 0:
		return ""
	}
	text := fmt.Sprintf("%d deleted", len(a.undo))
	switch {
	case a.refs == 1:
		text += ", 1 memory refers to it"
	case a.refs > 1:
		text += fmt.Sprintf(", %d memories refer to it", a.refs)
	}
	return th.text.Bold(true).Render(text) + "   " + hint(key{"ctrl+z", "undo"}, th)
}

// keys draws every key there is.
func (a *app) keys(width int) []string {
	th := a.theme
	const second = 40 // the column where the other half begins
	lines := []string{strings.Repeat(" ", margin) + th.line.Render(strings.Repeat("─", max(0, width-2*margin))), ""}
	pair := func(left, right string) {
		left += strings.Repeat(" ", max(2, second-margin-ansi.StringWidth(left)))
		lines = append(lines, columns(width, left+right, ""))
	}
	pair(th.label.Render("This memory"), th.label.Render("Everywhere"))
	line := func(k key) string {
		return th.text.Render(fmt.Sprintf("%-9s", k.name)) + th.dim.Render(k.label)
	}
	this := []key{{"enter", "open"}, {"e", "edit"}, {"c", "copy id"}, {"d", "delete"}}
	everywhere := []key{{"f", "filter"}, {"a", "add"}, {"g", "show new memories"}, {"ctrl+z", "undo"}}
	if len(a.stack) > 1 { // only the list waits to show them
		everywhere = slices.Delete(everywhere, 2, 3)
	}
	for i := range this {
		right := ""
		if i < len(everywhere) {
			right = line(everywhere[i])
		}
		pair(line(this[i]), right)
	}
	return lines
}

func (a *app) footer(width int) string {
	var out string
	for _, k := range a.top().keys() {
		if k.name == "esc" {
			switch {
			case a.help:
				k.label = "close"
			case k.label != "":
			case len(a.stack) == 1:
				k.label = "quit"
			default:
				k.label = "back"
			}
		}
		if at := places[k.name] - margin; width == maxWidth {
			out += strings.Repeat(" ", max(0, at-ansi.StringWidth(out)))
		} else if out != "" {
			out += "   "
		}
		out += hint(k, a.theme)
	}
	return columns(width, out, "")
}

// isExit tells an editor that left with an error, such as :cq in Vim, from
// one that could not run.
func isExit(err error) bool {
	var exit interface{ ExitCode() int }
	return errors.As(err, &exit)
}
