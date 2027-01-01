package store

import (
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/gustavofsantos/mem1/internal/memory"
)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "odd name?.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// say makes a change from text and then importance=, from=, until=, rrule=.
func say(t *testing.T, text string, options ...string) memory.Change {
	t.Helper()
	fact, details := memory.Split(text)
	ch := memory.Change{Fact: &fact, Details: &details}
	for _, o := range options {
		name, value, _ := strings.Cut(o, "=")
		switch name {
		case "importance":
			level, err := memory.ParseImportance(value)
			if err != nil {
				t.Fatal(err)
			}
			ch.Importance = &level
		case "from":
			ch.From = &value
		case "until":
			ch.Until = &value
		case "rrule":
			ch.RRule = &value
		}
	}
	return ch
}

func add(t *testing.T, s *Store, text string, options ...string) string {
	t.Helper()
	m, err := s.Add(memory.Me, say(t, text, options...))
	if err != nil {
		t.Fatal(err)
	}
	return m.ID
}

func ids(memories []memory.Memory) []string {
	var ids []string
	for _, m := range memories {
		ids = append(ids, m.ID)
	}
	return ids
}

func find(t *testing.T, s *Store, query string) []string {
	t.Helper()
	found, err := s.Find(query, 10)
	if err != nil {
		t.Fatalf("find %q: %v", query, err)
	}
	return ids(found)
}

func equal(t *testing.T, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// in returns the date some days from today.
func in(days int) string { return memory.AddDays(memory.Today(), days) }

func TestUnknownID(t *testing.T) {
	s := open(t)
	_, get := s.Get("zzzzzz")
	_, edit := s.Edit("zzzzzz", memory.Me, say(t, "hi"), 0)
	for name, err := range map[string]error{"get": get, "edit": edit, "delete": s.Delete("zzzzzz"), "restore": s.Restore("zzzzzz")} {
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestEditAddsARevision(t *testing.T) {
	s := open(t)
	id := add(t, s, "the cap is 30 s #retry")
	m, err := s.Edit(id, "claude-code", say(t, "the limit is 60 s #gateway", "importance=high", "rrule=FREQ=WEEKLY;BYDAY=FR"), 1)
	if err != nil {
		t.Fatal(err)
	}
	equal(t, m.Revision, 2)
	full, err := s.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	equal(t, full.Memory, m)

	// The index follows the latest revision.
	for query, want := range map[string]int{"cap": 0, "#retry": 0, "limit": 1, "#gateway": 1} {
		equal(t, len(find(t, s, query)), want)
	}

	var conflict *ConflictError
	if _, err := s.Edit(id, memory.Me, say(t, "stale"), 1); !errors.As(err, &conflict) || conflict.Current.Revision != 2 {
		t.Errorf("stale edit: %v", err)
	}
	if m, err := s.Edit(id, memory.Me, say(t, m.Text()), 2); err != nil || m.Revision != 2 {
		t.Errorf("same text: revision %d, %v", m.Revision, err)
	}
	var first string
	if err := s.db.QueryRow("SELECT fact FROM revisions WHERE revision = 1").Scan(&first); err != nil {
		t.Fatal(err)
	}
	equal(t, first, "the cap is 30 s #retry")
	if _, err := s.db.Exec("UPDATE revisions SET fact = 'x'"); err == nil {
		t.Error("a revision was changed")
	}
}

func TestReferences(t *testing.T) {
	s := open(t)
	a := add(t, s, "a")
	b := add(t, s, "b, see [["+a+"]]")
	if _, err := s.Edit(a, memory.Me, say(t, "a, revised"), 0); err != nil {
		t.Fatal(err)
	}
	full, err := s.Get(b)
	if err != nil || len(full.Refs) != 1 || full.Refs[0].Fact != "a, revised" {
		t.Errorf("%+v, %v", full, err)
	}
	if _, err := s.Add(memory.Me, say(t, "c\n\n[[zzzzzz]]")); err == nil {
		t.Error("accepted a reference to nothing")
	}
	equal(t, find(t, s, ""), []string{a, b}) // and left nothing behind; a was revised last

	if err := s.Delete(a); err != nil {
		t.Fatal(err)
	}
	if full, err := s.Get(b); err != nil || !full.Refs[0].Deleted {
		t.Errorf("%+v, %v", full, err)
	}
	if _, err := s.Edit(b, memory.Me, say(t, "b still refers to [["+a+"]]"), 0); err != nil {
		t.Error(err)
	}
}

func TestDeleteAndRestore(t *testing.T) {
	s := open(t)
	id := add(t, s, "one #a", "importance=critical", "from="+in(0))
	if err := s.Delete(id); err != nil {
		t.Fatal(err)
	}
	tags, _ := s.Tags()
	notices, _ := s.Notices()
	equal(t, len(find(t, s, "one"))+len(tags)+len(notices.Critical), 0)
	if err := s.Restore(id); err != nil {
		t.Fatal(err)
	}
	equal(t, find(t, s, "#a"), []string{id})
}

func TestNotices(t *testing.T) {
	s := open(t)
	monthDay := func(days int) string { return "rrule=FREQ=MONTHLY;BYMONTHDAY=" + in(days)[8:] }
	freeze := add(t, s, "code freeze", "importance=critical", "from="+in(-3), "until="+in(3))
	always := add(t, s, "always", "importance=critical")
	soonCritical := add(t, s, "soon", "importance=critical", "from="+in(7))
	today := add(t, s, "birthday", "rrule=FREQ=YEARLY;BYMONTH="+in(0)[5:7]+";BYMONTHDAY="+in(0)[8:])
	high := add(t, s, "no deploys", "importance=high", monthDay(3))
	lastDay := add(t, s, "ends", "until="+in(2))
	add(t, s, "far", "from="+in(8))
	add(t, s, "over", "importance=critical", "until="+in(-1))
	add(t, s, "began, no end", "from="+in(-1))
	add(t, s, "plain")
	got, err := s.Notices()
	if err != nil {
		t.Fatal(err)
	}
	equal(t, ids(got.Critical), []string{always, freeze})
	equal(t, ids(got.Dates), []string{soonCritical, high, lastDay, today})

	// A year later the recurring ones still come up.
	if got, err = s.notices(memory.AddDays(in(0), 365*3)); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(ids(got.Dates), high) && !slices.Contains(ids(got.Dates), today) {
		t.Errorf("nothing recurs: %v", ids(got.Dates))
	}
	equal(t, ids(got.Critical), []string{soonCritical, always})
}

func TestFarDatesComeUp(t *testing.T) {
	s := open(t)
	day := in(memory.Horizon + 100)
	once := add(t, s, "once", "from="+day, "until="+day)
	critical := add(t, s, "critical", "importance=critical", "from="+day)
	deleted := add(t, s, "deleted", "from="+day, "until="+day)
	if err := s.Delete(deleted); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Notices(); err != nil || len(got.Critical)+len(got.Dates) != 0 {
		t.Fatalf("too early: %+v, %v", got, err)
	}
	if err := s.Restore(deleted); err != nil {
		t.Fatal(err)
	}
	got, err := s.notices(day)
	if err != nil {
		t.Fatal(err)
	}
	equal(t, ids(got.Critical), []string{critical})
	equal(t, ids(got.Dates), []string{once, deleted})
}

func TestClockThatWasWrong(t *testing.T) {
	for _, wrong := range []int{1, 1000, -20000} {
		s := open(t)
		id := add(t, s, "every day", "rrule=FREQ=DAILY")
		soon := add(t, s, "soon", "importance=critical", "until="+in(3))
		for _, day := range []string{in(0), in(wrong), in(0)} {
			got, err := s.notices(day)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(ids(got.Dates), []string{id}) {
				t.Errorf("clock wrong by %d days: on %s there is %v", wrong, day, ids(got.Dates))
			}
			if day == in(0) && !slices.Equal(ids(got.Critical), []string{soon}) {
				t.Errorf("clock wrong by %d days: then the critical ones are %v", wrong, ids(got.Critical))
			}
		}
	}
}

func TestAuthorIsAName(t *testing.T) {
	s := open(t)
	id := add(t, s, "first")
	for _, author := range []string{"", " ", "\u200b", "red \x1b[31m", "two\nlines", "tab\t", "caf\xff", strings.Repeat("x", memory.MaxAuthor+1)} {
		var rule *memory.Error
		if _, err := s.Add(author, say(t, "x")); !errors.As(err, &rule) {
			t.Errorf("add by %q: %v", author, err)
		}
		if _, err := s.Edit(id, author, say(t, "x"), 0); !errors.As(err, &rule) {
			t.Errorf("edit by %q: %v", author, err)
		}
	}
	equal(t, find(t, s, ""), []string{id})
	if _, err := s.Edit(id, "claude-code", say(t, "x"), 0); err != nil {
		t.Error(err)
	}
}

// The triggers stand for a defect that writes something else.
func TestWritesAreReadBack(t *testing.T) {
	for name, trigger := range map[string]string{
		"revision": "AFTER UPDATE OF revision ON memories BEGIN UPDATE memories SET revision = 0 WHERE seq = new.seq; END",
		"tags":     "AFTER INSERT ON tags BEGIN DELETE FROM tags WHERE tag = new.tag; END",
		"search":   "AFTER INSERT ON tags BEGIN DELETE FROM search WHERE rowid = new.seq; END",
		"periods":  "AFTER INSERT ON periods BEGIN UPDATE periods SET last_day = '2000-01-01' WHERE seq = new.seq; END",
	} {
		t.Run(name, func(t *testing.T) {
			s := open(t)
			id := add(t, s, "before #a", "from=2027-01-01")
			if _, err := s.db.Exec("CREATE TRIGGER defect " + trigger); err != nil {
				t.Fatal(err)
			}
			private := say(t, "private #words", "from=2027-01-02")
			_, added := s.Add(memory.Me, private)
			_, edited := s.Edit(id, memory.Me, private, 0)
			for _, err := range []error{added, edited} {
				var rule *memory.Error
				if err == nil || errors.As(err, &rule) || errors.Is(err, ErrNotFound) {
					t.Errorf("a defect is not a mistake of the author: %v", err)
				} else if strings.Contains(err.Error(), "private") || strings.Contains(err.Error(), "words") {
					t.Errorf("the log would have content: %v", err)
				}
			}
			if _, err := s.db.Exec("DROP TRIGGER defect"); err != nil {
				t.Fatal(err)
			}
			equal(t, find(t, s, ""), []string{id})
			equal(t, find(t, s, "before #a"), []string{id})
			if m, err := s.Get(id); err != nil || m.Revision != 1 {
				t.Errorf("revision %d, %v", m.Revision, err)
			}
		})
	}
}

func TestTooManyCritical(t *testing.T) {
	s := open(t)
	var first string
	for i := range memory.MaxCritical {
		id := add(t, s, fmt.Sprintf("rule %d", i), "importance=critical", "from="+in(5), "until="+in(10))
		if i == 0 {
			first = id
		}
	}
	for _, change := range []memory.Change{
		say(t, "always", "importance=critical"),
		say(t, "every day", "importance=critical", "rrule=FREQ=DAILY"),
		say(t, "overlaps", "importance=critical", "from="+in(10), "until="+in(20)),
	} {
		if _, err := s.Add(memory.Me, change); err == nil || !strings.Contains(err.Error(), first+" · rule 0") {
			t.Errorf("%s: err = %v", *change.Fact, err)
		}
	}
	add(t, s, "after the others", "importance=critical", "from="+in(11))
	add(t, s, "before the others", "importance=critical", "until="+in(4))
	if _, err := s.Edit(first, memory.Me, say(t, "rule 0, revised"), 0); err != nil {
		t.Errorf("editing one of them: %v", err)
	}
}

// An earlier version could save a rule that this one cannot read.
func TestUnreadableRuleHidesNoOtherMemory(t *testing.T) {
	for _, rule := range []string{"NOT A RULE", "FREQ=YEARLY;BYEASTER=300"} {
		t.Run(rule, func(t *testing.T) {
			s := open(t)
			bad := add(t, s, "bad", "importance=critical", "rrule=FREQ=DAILY")
			good := add(t, s, "good", "importance=critical", "rrule=FREQ=DAILY")
			if _, err := s.db.Exec("DROP TRIGGER revisions_immutable"); err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.Exec("UPDATE revisions SET rrule = ? WHERE fact = 'bad'", rule); err != nil {
				t.Fatal(err)
			}
			got, err := s.notices(in(100)) // computes the periods again
			if err != nil {
				t.Fatal(err)
			}
			equal(t, ids(got.Critical), []string{good})
			equal(t, find(t, s, "bad"), []string{bad})

			another := say(t, "another", "importance=critical")
			if _, err := s.Add(memory.Me, another); err == nil || !strings.Contains(err.Error(), "m1 edit "+bad+" --rrule") {
				t.Errorf("who counts the critical ones must learn which one to correct: %v", err)
			}
			if _, err := s.Edit(bad, memory.Me, say(t, "corrected", "rrule=FREQ=DAILY"), 0); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Add(memory.Me, another); err != nil {
				t.Errorf("after correcting it: %v", err)
			}
		})
	}
}

func TestTags(t *testing.T) {
	s := open(t)
	add(t, s, "a #checkout/charge\n\nb #checkout/refund")
	add(t, s, "c #checkout-old #infra")
	got, err := s.Tags()
	if err != nil {
		t.Fatal(err)
	}
	equal(t, got, []memory.Tag{{Name: "checkout", Memories: 1}, {Name: "checkout/charge", Memories: 1},
		{Name: "checkout/refund", Memories: 1}, {Name: "checkout-old", Memories: 1}, {Name: "infra", Memories: 1}})
}

func TestFind(t *testing.T) {
	s := open(t)
	daemon := add(t, s, "The daemon owns the database #mem1\n\nWhy: migrações in one place #decisão")
	deploy := add(t, s, "Deploys stop on Friday #infra/deploy\n\nThe daemon restarts too.")
	rule := add(t, s, "Ask before a restart #rules\n\nEven of a daemon.", "importance=high")
	add(t, s, "The daemon was down", "importance=critical", "until="+in(-1))
	over := find(t, s, "down")[0]

	tests := []struct {
		name, query string
		want        []string
	}{
		{"latest first", "", []string{over, rule, deploy, daemon}},
		{"important, then the fact, then details", "#rules #mem1 daemon", nil},
		{"accents are optional", "migracoes", []string{daemon}},
		{"prefix", "deploy", []string{deploy}},
		{"any word", "what happens on friday", []string{deploy}},
		{"parent tag", "#INFRA", []string{deploy}},
		{"subtag", "#infra/deploy", []string{deploy}},
		{"part of a tag", "#infra/dep", nil},
		{"tag and word", "#decisao daemon", []string{daemon}},
		{"all tags must match", "#mem1 #infra", nil},
		{"FTS syntax is plain text", `NEAR( "x AND body:* -`, nil},
		{"punctuation only", "--- ****", nil},
		{"nothing", "missing", nil},
	}
	got := find(t, s, "daemon")
	equal(t, []string{got[0], got[len(got)-1]}, []string{rule, deploy}) // high first, details last, ended is normal
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { equal(t, find(t, s, tt.query), tt.want) })
	}
}

func TestReopenKeepsDataAndRefusesOtherSchemas(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mem1.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	id := add(t, s, "kept")
	s.Close()
	if s, err = Open(path); err != nil {
		t.Fatal(err)
	}
	equal(t, find(t, s, ""), []string{id})
	s.Close()

	for _, version := range []int{1, schemaVersion + 1} {
		path := filepath.Join(t.TempDir(), "mem1.db")
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec(fmt.Sprintf("PRAGMA user_version = %d", version)); err != nil {
			t.Fatal(err)
		}
		s.Close()
		if s, err := Open(path); err == nil {
			s.Close()
			t.Errorf("opened version %d", version)
		}
	}
}

func TestPunctuationIsNotAWord(t *testing.T) {
	s := open(t)
	add(t, s, "the cap is 30 s #retry")
	for query, want := range map[string]int{"#retry, ": 1, "#retry/": 1, "!!!": 0, "cap ?": 1} {
		if found, err := s.Find(query, 10); err != nil || len(found) != want {
			t.Errorf("%q: %v, %v; want %d", query, found, err, want)
		}
	}
}
