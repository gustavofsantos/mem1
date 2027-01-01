package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/gustavofsantos/mem1/internal/memory"
)

func TestHeaderDropsTheOldestViews(t *testing.T) {
	a := newApp(nil, "")
	for range 5 {
		v := newMemory(nil, "k3f9x2")
		v.memory.Fact = "A title that is far too long for one crumb"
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
	// An agent writes something new: the same memory stays selected.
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
	r := row{level: memory.Critical, left: "now", right: "abc123", icon: iconLink, title: "ação", body: "ação 日本語 #tag " + strings.Repeat("x", 90)}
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
		if got := fitting(tt.body, 280); got != tt.want {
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

	d := open(draft{verb: "edit", id: "k3f9x2", revision: 1, original: "old\n"})
	if d.finished(true) {
		t.Error("saved an untouched draft")
	}
	if _, err := os.Stat(d.path); err == nil {
		t.Error("kept an untouched draft")
	}

	d = open(draft{verb: "edit", id: "k3f9x2", revision: 1, original: "old\n"})
	write(d, "new\n")
	if d.finished(false) {
		t.Error("saved a draft the editor gave up on")
	}
	// It comes back later, still bound to the revision it began from.
	d = open(draft{verb: "edit", id: "k3f9x2", revision: 2, original: "newer\n"})
	if d.revision != 1 || strings.TrimSpace(d.text()) != "new" {
		t.Errorf("rev %d, text %q", d.revision, d.text())
	}
	if d.finished(true) {
		t.Error("saved a draft that was only looked at")
	}
	write(d, "done\n")
	if !d.finished(true) {
		t.Error("did not save a finished draft")
	}
}

func TestDraftFields(t *testing.T) {
	c := memory.Content{Fact: "fact #tag", Details: "why\n\nNote: this stays", Importance: memory.High,
		Validity: memory.Validity{From: "2027-01-04", RRule: "FREQ=WEEKLY;BYDAY=FR"}, Refs: "k3f9x2 p7m1qa"}
	d := draft{path: filepath.Join(t.TempDir(), "draft")}
	for text, want := range map[string]memory.Content{
		template(c):   c,
		"only a fact": {Fact: "only a fact"},
		"\nfact\n\n\nimportance: critical\nFrom:\nUntil: 2027-02-01\nRRule:\nrefs: p7m1qa, k3f9x2\n\n": {Fact: "fact", Importance: memory.Critical, Refs: "k3f9x2 p7m1qa",
			Validity: memory.Validity{Until: "2027-02-01"}},
	} {
		if err := os.WriteFile(d.path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		change, err := d.change()
		if err != nil {
			t.Fatal(err)
		}
		if got, err := change.Apply(c); err != nil || got != want {
			t.Errorf("%q: got %+v, %v", text, got, err)
		}
	}
}

func TestRowsFitNarrowScreens(t *testing.T) {
	for _, r := range []row{
		{level: memory.Critical, left: "until 2029-01-01  yesterday", right: "changed while you were editing", body: "fact"},
		{quiet: true, body: "#" + strings.Repeat("t", 90), right: "12"},
	} {
		for _, line := range r.render(20, newTheme(nil, nil), false, nil) {
			if w := ansi.StringWidth(line); w != 20 {
				t.Errorf("width %d: %q", w, ansi.Strip(line))
			}
		}
	}
	tag := row{quiet: true, body: "#" + strings.Repeat("t", 90), right: "12"}
	if got := ansi.Strip(tag.render(40, newTheme(nil, nil), false, nil)[0]); !strings.HasSuffix(got, "…  12  ") {
		t.Errorf("the count is out of sight: %q", got)
	}
}

func TestControlCharactersAreShownNotSent(t *testing.T) {
	if got := wrap("a\x1b[2J\x07\x7f\u009b\xffb", 40); len(got) != 1 || got[0] != "a␛[2J␇␡\uFFFD\uFFFDb" {
		t.Errorf("wrap = %q", got)
	}
}

func TestOlderLoadsDoNotWin(t *testing.T) {
	var l loads
	shown := ""
	show := func(s string) func() func() { return func() func() { return func() { shown = s } } }
	older, newer := l.run(show("older")), l.run(show("newer"))
	newer().(loaded).apply()
	older().(loaded).apply()
	if shown != "newer" {
		t.Errorf("shows what the %s load read", shown)
	}
}
