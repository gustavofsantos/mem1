package store

import (
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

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

func add(t *testing.T, s *Store, text string) string {
	t.Helper()
	m, err := s.Add(memory.Me, text)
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
func in(days int) string { return time.Now().AddDate(0, 0, days).Format(time.DateOnly) }

func TestUnknownID(t *testing.T) {
	s := open(t)
	_, get := s.Get("zzzzzz")
	_, edit := s.Edit("zzzzzz", memory.Me, "hi", 0)
	for name, err := range map[string]error{"get": get, "edit": edit, "delete": s.Delete("zzzzzz"), "restore": s.Restore("zzzzzz")} {
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestEditAddsARevision(t *testing.T) {
	s := open(t)
	id := add(t, s, "the cap is 30 s #retry")
	m, err := s.Edit(id, "claude-code", "the limit is 60 s #gateway\n\nImportant: yes\nWhen: weekly fri", 1)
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
	if _, err := s.Edit(id, memory.Me, "stale", 1); !errors.As(err, &conflict) || conflict.Current.Revision != 2 {
		t.Errorf("stale edit: %v", err)
	}
	if m, err := s.Edit(id, memory.Me, m.Content.String(), 2); err != nil || m.Revision != 2 {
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
	if _, err := s.Edit(a, memory.Me, "a, revised", 0); err != nil {
		t.Fatal(err)
	}
	full, err := s.Get(b)
	if err != nil || len(full.Refs) != 1 || full.Refs[0].Fact != "a, revised" {
		t.Errorf("%+v, %v", full, err)
	}
	if _, err := s.Add(memory.Me, "c\n\n[[zzzzzz]]"); err == nil {
		t.Error("accepted a reference to nothing")
	}
	equal(t, find(t, s, ""), []string{a, b}) // and left nothing behind; a was revised last

	if err := s.Delete(a); err != nil {
		t.Fatal(err)
	}
	if full, err := s.Get(b); err != nil || !full.Refs[0].Deleted {
		t.Errorf("%+v, %v", full, err)
	}
	if _, err := s.Edit(b, memory.Me, "b still refers to [["+a+"]]", 0); err != nil {
		t.Error(err)
	}
}

func TestDeleteAndRestore(t *testing.T) {
	s := open(t)
	id := add(t, s, "one #a\n\nImportant: yes")
	if err := s.Delete(id); err != nil {
		t.Fatal(err)
	}
	tags, _ := s.Tags()
	notices, _ := s.Notices()
	equal(t, len(find(t, s, "one"))+len(tags)+len(notices.Important), 0)
	if err := s.Restore(id); err != nil {
		t.Fatal(err)
	}
	equal(t, find(t, s, "#a"), []string{id})
}

func TestNotices(t *testing.T) {
	s := open(t)
	freeze := add(t, s, "code freeze\n\nImportant: yes\nWhen: "+in(-3)+".."+in(3))
	always := add(t, s, "always\n\nImportant: yes")
	soonImportant := add(t, s, "soon\n\nImportant: yes\nWhen: "+in(7))
	birthday := add(t, s, "birthday\n\nWhen: yearly "+in(0)[5:])
	add(t, s, "far\n\nWhen: "+in(8))
	add(t, s, "over\n\nImportant: yes\nWhen: "+in(-1))
	add(t, s, "plain")
	got, err := s.Notices()
	if err != nil {
		t.Fatal(err)
	}
	equal(t, ids(got.Important), []string{always, freeze})
	equal(t, ids(got.Dates), []string{birthday, soonImportant})
}

func TestTooManyImportant(t *testing.T) {
	s := open(t)
	var first string
	for i := range memory.MaxImportant {
		id := add(t, s, fmt.Sprintf("rule %d\n\nImportant: yes\nWhen: %s..%s", i, in(0), in(10)))
		if i == 0 {
			first = id
		}
	}
	if _, err := s.Add(memory.Me, "one too many\n\nImportant: yes"); err == nil || !strings.Contains(err.Error(), first+" · rule 0") {
		t.Errorf("err = %v", err)
	}
	add(t, s, "after the others\n\nImportant: yes\nWhen: "+in(11)+"..")
	if _, err := s.Edit(first, memory.Me, "rule 0, revised\n\nImportant: yes", 0); err != nil {
		t.Errorf("editing one of them: %v", err)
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
	rule := add(t, s, "Ask before a restart #rules\n\nEven of a daemon.\n\nImportant: yes")

	tests := []struct {
		name, query string
		want        []string
	}{
		{"latest, important first", "", []string{rule, deploy, daemon}},
		{"important, then the fact, then details", "daemon", []string{rule, daemon, deploy}},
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
