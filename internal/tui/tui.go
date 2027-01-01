// Package tui is the terminal interface for people.
//
// The screen is a stack of views. Opening something pushes a view and esc
// pops it, so the one below is always as it was left. Every screen is one
// header line with the path of the stack, the top view and one line of keys.
package tui

import (
	"context"
	"errors"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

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
	title() string
	// load returns a command that reads again what the view shows.
	load() tea.Cmd
	// update handles a key. What the app has to do is the message: it happens
	// before the next key, which may be there already. The command is for the
	// background.
	update(tea.KeyPressMsg) (tea.Msg, tea.Cmd)
	render(width, height int, th theme) string
	keys() []key
}

// key is one action offered in the footer.
type key struct{ name, label string }

// Messages that views send to the app.
type (
	push    struct{ view view }
	edit    struct{ draft draft }
	remove  struct{ id string }
	retry   struct{ draft draft }
	changed struct{} // something was written, here or by an agent
	// loaded carries the result of a load. Running it in the update loop is
	// what makes it safe to change the view.
	loaded struct{ apply func() }
	// removed, edited and saved report how an action ended.
	removed struct {
		id  string
		err error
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
	undo          string // id of the last deletion, while it can be undone
	unlock        func() // lets agents change the memory in the editor again
	busy          bool   // a draft or a deletion is not finished, one at a time
	notice        string // why the last action failed, until the next key
}

func newApp(c *client.Client, dir string) *app {
	return &app{client: c, dir: dir, theme: newTheme(nil, nil), unlock: func() {}, stack: []view{newList(c, "")}}
}

func (a *app) top() view { return a.stack[len(a.stack)-1] }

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
		if f, ok := a.top().(*findView); ok {
			return a, f.paste(msg)
		}

	case loaded:
		msg.apply()
	case changed:
		return a, a.top().load()
	case push:
		a.stack, a.undo = append(a.stack, msg.view), ""
		return a, msg.view.load()

	case remove:
		if a.busy || msg.id == a.undo {
			return a, nil // the key was pressed twice
		}
		a.busy = true
		return a, func() tea.Msg { return removed{msg.id, a.client.Delete(msg.id, memory.Me)} }
	case removed:
		a.busy = false
		if msg.err != nil {
			a.notice = msg.err.Error()
			return a, nil
		}
		a.undo = msg.id
		if t, ok := a.top().(*memoryView); ok && t.id == msg.id {
			return a, a.pop()
		}
		return a, a.top().load()
	case restored:
		if msg.err != nil {
			a.notice, a.undo = msg.err.Error(), msg.id // it can be tried again
		}
		return a, a.top().load()

	case edit:
		if a.busy {
			return a, nil
		}
		a.undo = ""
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
		// Keep what was just written in sight.
		if v, ok := a.top().(*listView); ok {
			v.rows.want = msg.id
		}
		return a, a.top().load()
	}
	return a, nil
}

func (a *app) press(msg tea.KeyPressMsg) tea.Cmd {
	a.notice = ""
	switch msg.String() {
	case "ctrl+c":
		return tea.Quit
	case "esc":
		a.undo = ""
		return a.pop()
	case "ctrl+z":
		if id := a.undo; id != "" {
			a.undo = ""
			return func() tea.Msg { return restored{id, a.client.Restore(id)} }
		}
		return nil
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
	const chrome = 5 // header, rule, blank, blank, footer
	if a.width < 20 || a.height <= chrome {
		v.SetContent(ansi.Truncate("too small", a.width, ""))
		return v
	}
	width := min(a.width, maxWidth)
	th := a.theme
	// What went wrong is shown whole, as far as there is room for it.
	var notice []string
	if a.notice != "" {
		notice = wrap(a.notice, width-2*len(margin))
		notice = notice[:min(len(notice), a.height-chrome)]
	}
	lines := []string{
		margin + a.header(width-2*len(margin)),
		th.line.Render(strings.Repeat("─", width)),
		"",
	}
	height := a.height - chrome - max(0, len(notice)-1)
	body := strings.Split(a.top().render(width, height, th), "\n")
	body = body[:min(len(body), height)]
	lines = append(lines, body...)
	for range height - len(body) {
		lines = append(lines, "")
	}
	lines = append(lines, "")
	for _, line := range notice {
		lines = append(lines, margin+th.bad.Render(line))
	}
	if notice == nil {
		lines = append(lines, margin+a.footer(width-2*len(margin)))
	}

	left := strings.Repeat(" ", (a.width-width)/2)
	v.SetContent(left + strings.Join(lines, "\n"+left))
	return v
}

// header shows the path of the stack. When it does not fit, the oldest views
// give way to an ellipsis.
func (a *app) header(width int) string {
	const maxCrumb = 24
	separator := " " + iconNext + " "
	var crumbs []string
	for _, v := range a.stack {
		crumbs = append(crumbs, ansi.Truncate(strings.Map(visible, v.title()), maxCrumb, "…"))
	}
	hidden := 0
	plain := func() string {
		path := strings.Join(crumbs[hidden:], separator)
		if hidden > 0 {
			path = "…" + separator + path
		}
		return path
	}
	for hidden < len(crumbs)-1 && ansi.StringWidth(plain()) > width {
		hidden++
	}
	path, last := plain(), crumbs[len(crumbs)-1]
	return ansi.Truncate(a.theme.dim.Render(strings.TrimSuffix(path, last))+a.theme.text.Bold(true).Render(last), width, "…")
}

func (a *app) footer(width int) string {
	keys := a.top().keys()
	if a.undo != "" {
		keys = append(keys, key{"ctrl+z", "undo"})
	}
	leave := "back"
	if len(a.stack) == 1 {
		leave = "quit"
	}
	keys = append(keys, key{"esc", leave})
	var parts []string
	for _, k := range keys {
		parts = append(parts, a.theme.text.Render(k.name)+" "+a.theme.dim.Render(k.label))
	}
	return ansi.Truncate(strings.Join(parts, "   "), width, "…")
}

// isExit tells an editor that left with an error, such as :cq in Vim, from
// one that could not run.
func isExit(err error) bool {
	var exit interface{ ExitCode() int }
	return errors.As(err, &exit)
}
