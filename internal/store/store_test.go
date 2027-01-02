package store

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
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

// say makes a change from text and then importance=, from=, until=, rrule=, refs=.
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
		case "refs":
			ch.Refs = &value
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
	b := add(t, s, "b", "refs="+a)
	if _, err := s.Edit(a, memory.Me, say(t, "a, revised"), 0); err != nil {
		t.Fatal(err)
	}
	full, err := s.Get(b)
	if err != nil || len(full.References) != 1 || full.References[0].Fact != "a, revised" {
		t.Errorf("%+v, %v", full, err)
	}
	if full, err := s.Get(a); err != nil || len(full.ReferredBy) != 1 || full.ReferredBy[0].ID != b {
		t.Errorf("%+v, %v", full, err)
	}
	if _, err := s.Add(memory.Me, say(t, "c", "refs="+a+" zzzzzz")); err == nil {
		t.Error("accepted a reference to nothing")
	}
	equal(t, find(t, s, ""), []string{a, b}) // and left nothing behind; a was revised last

	if err := s.Delete(a); err != nil {
		t.Fatal(err)
	}
	if full, err := s.Get(b); err != nil || !full.References[0].Deleted {
		t.Errorf("%+v, %v", full, err)
	}
	if _, err := s.Edit(b, memory.Me, say(t, "b still refers to it", "refs="+a), 0); err != nil {
		t.Error(err)
	}
	if _, err := s.Add(memory.Me, say(t, "d", "refs="+a)); err == nil || !strings.Contains(err.Error(), "was deleted") {
		t.Errorf("a new reference to a deleted memory: %v", err)
	}
}

func TestReferencesAreASet(t *testing.T) {
	s := open(t)
	a, b, id := add(t, s, "a"), add(t, s, "b"), add(t, s, "c")
	both := []string{a, b}
	slices.Sort(both)
	p := func(text string) *string { return &text }
	for _, step := range []struct {
		change   memory.Change
		want     string
		revision int
	}{
		{memory.Change{AddRefs: b}, b, 2},
		{memory.Change{AddRefs: b}, b, 2},
		{memory.Change{AddRefs: a + " " + b + " " + a}, strings.Join(both, " "), 3},
		{memory.Change{Refs: p(b + ", " + a)}, strings.Join(both, " "), 3},
		{memory.Change{Fact: p("c, revised")}, strings.Join(both, " "), 4},
		{memory.Change{RemoveRefs: b}, a, 5},
		{memory.Change{RemoveRefs: b}, a, 5},
		{memory.Change{Refs: p(b)}, b, 6},
		{memory.Change{Refs: p("")}, "", 7},
	} {
		m, err := s.Edit(id, memory.Me, step.change, 0)
		if err != nil || m.Refs != step.want || m.Revision != step.revision {
			t.Errorf("%+v: refs %q, revision %d, %v; want %q, %d", step.change, m.Refs, m.Revision, err, step.want, step.revision)
		}
	}
	if _, err := s.Edit(id, memory.Me, memory.Change{AddRefs: id}, 0); err == nil || !strings.Contains(err.Error(), "itself") {
		t.Errorf("refers to itself: %v", err)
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
		"revision": "AFTER UPDATE OF revision ON memories BEGIN UPDATE memories SET revision = new.revision - 1 WHERE seq = new.seq; END",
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
			if _, err := s.Add(memory.Me, another); err == nil || !strings.Contains(err.Error(), "m1 edit set "+bad+" --rrule") {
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

func TestQueryWords(t *testing.T) {
	for query, want := range map[string]string{
		"ui/gtk: fix it":         "ui gtk fix it",
		"snake_case, CAPS_LOCK":  "snake case caps lock",
		"chargeOnce HTTPServer2": "chargeonce httpserver2 charge once http server",
		"Charge charge":          "charge",
		"migração iOSÁrea":       "migração iosárea",
		"#tag -- ***":            "tag",
		"\u0301 é":               "é",
		"":                       "",
	} {
		if got := strings.Join(queryWords(query), " "); got != want {
			t.Errorf("queryWords(%q) = %q, want %q", query, got, want)
		}
	}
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
		{"all tags must match, whatever the words", "#rules #mem1 daemon", nil},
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
		{"each part of a path", "pages/friday.go: stop_here", []string{deploy}},
		{"parts of a name in code", "onFriday", []string{deploy}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { equal(t, find(t, s, tt.query), tt.want) })
	}
}

func TestFindOrder(t *testing.T) {
	s := open(t)
	for i := range 30 { // words are worth more when few memories have them
		add(t, s, fmt.Sprintf("something else, number %d", i))
	}
	details := add(t, s, "a short fact\n\nIt is about the gateway.")
	ended := add(t, s, "the gateway was slow", "importance=critical", "until="+in(-1))
	normal := add(t, s, "the gateway is slow")
	high := add(t, s, "the gateway is fast", "importance=high")
	// A better match is worth more than importance.
	answer := add(t, s, "the gateway retries a charge with the same key")

	equal(t, find(t, s, "gateway"), []string{high, normal, ended, answer, details})
	equal(t, find(t, s, "gateway retries charge key")[:2], []string{answer, high})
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

func TestDatabaseRefusesToLoseRevisions(t *testing.T) {
	s := open(t)
	id := add(t, s, "first")
	if _, err := s.Edit(id, memory.Me, say(t, "second"), 0); err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		"DELETE FROM revisions WHERE revision = 1",
		"DELETE FROM revisions",
		"UPDATE revisions SET fact = 'x'",
		"INSERT OR REPLACE INTO revisions SELECT seq, revision, 'x', details, importance, valid_from, valid_until, rrule, author, created_at, refs FROM revisions",
		"INSERT INTO revisions SELECT seq, 4, 'x', details, importance, valid_from, valid_until, rrule, author, created_at, refs FROM revisions WHERE revision = 1",
		"UPDATE memories SET revision = 3",
		"UPDATE memories SET revision = 0",
		"INSERT INTO memories (id, revision) VALUES ('zzzzzz', 1)",
	} {
		if _, err := s.db.Exec(statement); err == nil {
			t.Errorf("accepted: %s", statement)
		}
	}
	if m, err := s.Get(id); err != nil || m.Fact != "second" || m.Revision != 2 {
		t.Errorf("%+v, %v", m, err)
	}
}

// version2 makes a database as version 2 left it, with two memories.
func version2(t *testing.T) (path string) {
	t.Helper()
	path = filepath.Join(t.TempDir(), "mem1.db")
	raw(t, path, schema+`; PRAGMA user_version = 2;
		INSERT INTO memories VALUES (1, 'aaaaaa', 2, NULL), (7, 'bbbbbb', 1, 1767225600000);
		INSERT INTO revisions VALUES
			(1, 1, 'before', '', 0, NULL, NULL, NULL, 'me', 1767225600000),
			(1, 2, 'kept #tag', 'why', 2, NULL, NULL, 'FREQ=DAILY', 'me', 1767225600001),
			(7, 1, 'deleted', '', 0, NULL, NULL, NULL, 'me', 1767225600002);
		INSERT INTO search (rowid, fact, details) VALUES (1, 'kept #tag', 'why'), (7, 'deleted', '');
		INSERT INTO tags VALUES ('tag', 1)`)
	return path
}

// raw runs statements without the store, which would migrate the database.
func raw(t *testing.T, path, statements string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(statements); err != nil {
		t.Fatal(err)
	}
}

func versionOf(t *testing.T, path string) (version, revisions int) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.QueryRow("SELECT user_version, (SELECT count(*) FROM revisions) FROM pragma_user_version").Scan(&version, &revisions); err != nil {
		t.Fatal(err)
	}
	return version, revisions
}

func TestMigrateFromVersion2(t *testing.T) {
	path := version2(t)
	backup := filepath.Join(filepath.Dir(path), "mem1-version2.db")
	// A migration that was interrupted leaves part of a copy.
	if err := os.WriteFile(backup+".tmp", []byte("part"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	equal(t, find(t, s, "why #tag"), []string{"aaaaaa"})
	if got, err := s.Notices(); err != nil || !slices.Equal(ids(got.Critical), []string{"aaaaaa"}) {
		t.Errorf("notices: %v, %v", ids(got.Critical), err)
	}
	if _, err := s.Edit("aaaaaa", memory.Me, say(t, "edited"), 0); err != nil {
		t.Error(err)
	}
	if err := s.Restore("bbbbbb"); err != nil {
		t.Error(err)
	}
	if _, err := s.db.Exec("DELETE FROM revisions"); err == nil {
		t.Error("the revisions are not protected")
	}
	s.Close()
	if version, revisions := versionOf(t, path); version != schemaVersion || revisions != 4 {
		t.Errorf("version %d with %d revisions", version, revisions)
	}

	if version, revisions := versionOf(t, backup); version != 2 || revisions != 3 {
		t.Errorf("the backup is version %d with %d revisions", version, revisions)
	}
	if info, err := os.Stat(backup); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("other users can read the backup: %v, %v", info.Mode(), err)
	}
	if _, err := os.Stat(backup + ".tmp"); !os.IsNotExist(err) {
		t.Errorf("part of a copy was left: %v", err)
	}

	// Who deletes the backup does not get another.
	if err := os.Remove(backup); err != nil {
		t.Fatal(err)
	}
	if s, err = Open(path); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if _, err := os.Stat(backup); !os.IsNotExist(err) {
		t.Errorf("a backup without a migration: %v", err)
	}
}

func TestMigrateFromVersion3(t *testing.T) {
	path := version2(t)
	raw(t, path, schema3+"; PRAGMA user_version = 3")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	other := add(t, s, "other")
	if m, err := s.Edit("aaaaaa", memory.Me, memory.Change{AddRefs: other}, 0); err != nil || m.Fact != "kept #tag" || m.Refs != other {
		t.Errorf("%+v, %v", m, err)
	}
	s.Close()
	if version, revisions := versionOf(t, path); version != schemaVersion || revisions != 5 {
		t.Errorf("version %d with %d revisions", version, revisions)
	}
	if version, revisions := versionOf(t, filepath.Join(filepath.Dir(path), "mem1-version3.db")); version != 3 || revisions != 3 {
		t.Errorf("the backup is version %d with %d revisions", version, revisions)
	}
}

func TestMigrateFromVersion4(t *testing.T) {
	path := version2(t)
	raw(t, path, schema3+";"+schema4+"; PRAGMA user_version = 4")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Use(memory.Read, []string{"aaaaaa"}); err != nil {
		t.Error(err)
	}
	if st, err := s.Stats(); err != nil || st.Read != 1 || st.Memories != 1 || st.From != memory.Today() {
		t.Errorf("%+v, %v", st, err)
	}
	s.Close()
	if version, revisions := versionOf(t, path); version != schemaVersion || revisions != 3 {
		t.Errorf("version %d with %d revisions", version, revisions)
	}
	if version, _ := versionOf(t, filepath.Join(filepath.Dir(path), "mem1-version4.db")); version != 4 {
		t.Errorf("the backup is version %d", version)
	}
}

func TestNoMigrationWithoutBackup(t *testing.T) {
	path := version2(t)
	backup := filepath.Join(filepath.Dir(path), "mem1-version2.db")
	if err := os.MkdirAll(filepath.Join(backup, "in the way"), 0o700); err != nil {
		t.Fatal(err)
	}
	if s, err := Open(path); err == nil {
		s.Close()
		t.Error("migrated without a backup")
	} else if !strings.Contains(err.Error(), backup) {
		t.Errorf("the error does not say where: %v", err)
	}
	if version, revisions := versionOf(t, path); version != 2 || revisions != 3 {
		t.Errorf("version %d with %d revisions", version, revisions)
	}
}
