package tui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/gustavofsantos/mem1/internal/memory"
)

func TestRowsKeepTheSelectionVisible(t *testing.T) {
	var r rows
	var items []row
	for _, id := range strings.Split("abcdefghij", "") {
		items = append(items, row{id: id, text: "body " + id})
	}
	items[0].heading, items[5].heading = "First", "Second"
	r.set(items)
	for range 20 {
		r.move("down")
	}
	got := ansi.Strip(r.render(40, 7, newTheme(nil, nil), true))
	if !strings.Contains(got, "body j") || strings.Count(got, "\n") > 6 {
		t.Errorf("rendered:\n%s", got)
	}
	// An agent writes something new: the same memory stays selected.
	r.set(append([]row{{id: "new"}}, items...))
	if r.current().id != "j" {
		t.Errorf("selected %q", r.current().id)
	}
	for range 20 {
		r.move("up")
	}
	r.items = items
	if got := ansi.Strip(r.render(40, 7, newTheme(nil, nil), true)); !strings.Contains(got, "First") || r.hidden != 5 {
		t.Errorf("%d hidden:\n%s", r.hidden, got)
	}
	r.set(nil)
	if r.current() != nil || r.render(40, 7, newTheme(nil, nil), true) != "" {
		t.Error("an empty list has a selection")
	}
}

func TestRowsFillTheWidth(t *testing.T) {
	m := memory.Memory{Content: memory.Content{Fact: "ação 日本語 #tag " + strings.Repeat("x", 90), Importance: memory.Critical}}
	deleted := m
	deleted.Deleted = true
	for _, r := range []row{memoryRow(m), memoryRow(deleted), tagRow(memory.Tag{Name: strings.Repeat("t", 90), Memories: 12}, nil), {text: "short", right: strings.Repeat("r", 30)}} {
		r.matched = []int{0, 1, 5, 60}
		for _, width := range []int{20, 40, 80} {
			if got := r.render(width, newTheme(nil, nil), true); ansi.StringWidth(got) != width {
				t.Errorf("width %d, not %d: %q", ansi.StringWidth(got), width, ansi.Strip(got))
			}
		}
	}
}

func TestPlainFact(t *testing.T) {
	for fact, want := range map[string]string{
		"Retry has a cap. #api #retry/cap": "Retry has a cap.",
		"Ask #infra before a deploy":       "Ask infra before a deploy",
		"#rules first. #a":                 "rules first.",
		"#only #tags":                      "#only #tags",
		"Issue #12 is open":                "Issue #12 is open",
	} {
		if got := plainFact(fact); got != want {
			t.Errorf("%q: got %q, want %q", fact, got, want)
		}
	}
}

func TestFilter(t *testing.T) {
	var entries []entry
	for i, text := range []string{
		"The daemon owns the database #mem1",
		"Checkout tests need Docker #tests",
		"Refunds need approval #checkout/refund",
		"Uma decisão sobre o domínio",
		"Nothing here\n\nAbout the checkout",
	} {
		fact, details := memory.Split(text)
		entries = append(entries, newEntry(memory.Memory{ID: "aaaaa" + string(rune('0'+i)), Content: memory.Content{Fact: fact, Details: details}}))
	}
	for typed, want := range map[string]string{
		"checkout":    "124", // in the fact or a tag, and then in the details
		"chkt":        "124",
		"heckou":      "124",
		"CHKT refnd":  "2",
		"decisao dom": "3",
		"dmn":         "03",
		"#check":      "2",
		"#refund":     "2",
		"#":           "",
		"kht":         "",
		"aaaaa1":      "1",
	} {
		got := ""
		q := parseQuery(typed)
		best := map[int]string{}
		for i := range entries {
			if score, _, ok := q.score(&entries[i]); ok {
				best[score] += string(rune('0' + i))
			}
		}
		for score := range 20 {
			got += best[score]
		}
		if got != want {
			t.Errorf("%q finds %q, want %q", typed, got, want)
		}
	}
	_, matched, _ := parseQuery("chkt dock").score(&entries[1])
	if want := []int{0, 1, 4, 7, 20, 21, 22, 23}; !slices.Equal(matched, want) {
		t.Errorf("matched %v, want %v", matched, want)
	}
}

// What agents write changes rows in their place, and never moves them.
func TestListDoesNotMove(t *testing.T) {
	m := func(id, fact string) entry {
		return newEntry(memory.Memory{ID: id, Content: memory.Content{Fact: fact}})
	}
	texts := func(v *listView) string {
		var all []string
		for _, r := range v.rows.items {
			text := r.text
			if r.gone() {
				text = "-" + text
			}
			all = append(all, text)
		}
		return strings.Join(all, " ")
	}
	v := newList(nil, "")
	v.fresh = []entry{m("a", "a"), m("b", "b"), m("c", "c")}
	v.merge()
	v.fresh = []entry{m("d", "d"), m("c", "c2"), m("a", "a")}
	v.merge()
	if got := texts(v); got != "a -b c2" || v.news() != 1 {
		t.Errorf("%q and %d new", got, v.news())
	}
	v.refresh()
	if got := texts(v); got != "d c2 a" || v.news() != 0 {
		t.Errorf("%q and %d new", got, v.news())
	}
	// What the person adds is there at once, and selected.
	v.fresh, v.rows.want = append([]entry{m("e", "e")}, v.fresh...), "e"
	v.merge()
	if got := texts(v); got != "e d c2 a" || v.rows.current().id != "e" {
		t.Errorf("%q, selected %s", got, v.rows.current().id)
	}
	v.deleted("e")
	if got := texts(v); got != "-e d c2 a" || v.rows.current().id != "d" {
		t.Errorf("%q, selected %s", got, v.rows.current().id)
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
