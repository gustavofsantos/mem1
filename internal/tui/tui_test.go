package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/gustavofsantos/mem1/internal/post"
)

func TestHeaderDropsTheOldestViews(t *testing.T) {
	a := newApp(nil, "")
	for range 5 {
		v := newThread(nil, "")
		v.thread.Posts = []post.Post{{Body: "A title that is far too long for one crumb"}}
		a.stack = append(a.stack, v)
	}
	got := ansi.Strip(a.header(76))
	if ansi.StringWidth(got) > 76 || !strings.HasPrefix(got, "… ") || strings.Contains(got, "recent") {
		t.Errorf("header = %q", got)
	}
}

func TestRowsKeepTheSelectionVisible(t *testing.T) {
	var r rows
	var items []row
	for _, id := range strings.Split("abcdefghij", "") {
		items = append(items, row{id: id, left: "now", body: "body " + id})
	}
	r.set(items)
	for range 20 {
		r.move("down")
	}
	got := ansi.Strip(r.render(40, 7, newTheme(nil, nil)))
	if !strings.Contains(got, "body j") || strings.Count(got, "\n") > 6 {
		t.Errorf("rendered:\n%s", got)
	}
	// An agent writes something new: the same post stays selected.
	r.set(append([]row{{id: "new"}}, items...))
	if r.current().id != "j" {
		t.Errorf("selected %q", r.current().id)
	}
	r.set(nil)
	if r.current() != nil || r.render(40, 7, newTheme(nil, nil)) != "" {
		t.Error("an empty list has a selection")
	}
}

func TestRowsFillTheWidth(t *testing.T) {
	r := row{left: "now", right: "abc123", icon: iconQuote, body: "ação 日本語 #tag " + strings.Repeat("x", 90)}
	for _, line := range r.render(40, newTheme(nil, nil), true, []string{"ação"}) {
		if w := ansi.StringWidth(line); w != 40 {
			t.Errorf("width %d: %q", w, ansi.Strip(line))
		}
	}
}

func TestFitting(t *testing.T) {
	for _, tt := range []struct {
		body string
		want int
	}{
		{"short", 5},
		{strings.Repeat("é", 281), 560},
		{strings.Repeat("a", 280), 280},
	} {
		if got := fitting(tt.body); got != tt.want {
			t.Errorf("fitting(%d bytes) = %d, want %d", len(tt.body), got, tt.want)
		}
	}
}

func TestDraft(t *testing.T) {
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", "nvim -n")
	dir := filepath.Join(t.TempDir(), "drafts")
	open := func(d draft) draft {
		t.Helper()
		cmd, err := d.open(dir)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(cmd.Args, " "); got != "nvim -n "+d.path {
			t.Errorf("command = %q", got)
		}
		return d
	}
	write := func(d draft, text string) {
		t.Helper()
		if err := os.WriteFile(d.path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		later := d.opened.Add(time.Second)
		if err := os.Chtimes(d.path, later, later); err != nil {
			t.Fatal(err)
		}
	}

	d := open(draft{verb: "edit", id: "k3f9x2", rev: 1, original: "old\n"})
	if d.finished(true) {
		t.Error("saved an untouched draft")
	}
	if _, err := os.Stat(d.path); err == nil {
		t.Error("kept an untouched draft")
	}

	d = open(draft{verb: "edit", id: "k3f9x2", rev: 1, original: "old\n"})
	write(d, "new\n")
	if d.finished(false) {
		t.Error("saved a draft the editor gave up on")
	}
	// It comes back later, still bound to the revision it began from.
	d = open(draft{verb: "edit", id: "k3f9x2", rev: 2, original: "newer\n"})
	if d.rev != 1 || d.text() != "new\n" {
		t.Errorf("rev %d, text %q", d.rev, d.text())
	}
	if d.finished(true) {
		t.Error("saved a draft that was only looked at")
	}
	write(d, "done\n")
	if !d.finished(true) {
		t.Error("did not save a finished draft")
	}
}
