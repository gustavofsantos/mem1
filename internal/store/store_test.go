package store

import (
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gustavofsantos/mem1/internal/post"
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

// add saves text and returns the ids of its posts.
func add(t *testing.T, s *Store, text string) []string {
	t.Helper()
	posts, err := s.Add(post.Me, text)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, p := range posts {
		ids = append(ids, p.ID)
	}
	return ids
}

func bodies(t *testing.T, s *Store, id string) []string {
	t.Helper()
	thread, err := s.Thread(id)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range thread.Posts {
		got = append(got, p.Body)
	}
	return got
}

func equal(t *testing.T, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestReplyAppendsToTheThreadOfAnyPost(t *testing.T) {
	s := open(t)
	ids := add(t, s, "one\n---\ntwo")
	for i, text := range []string{"three", "four"} {
		if _, err := s.Reply(ids[i], post.Me, text); err != nil {
			t.Fatal(err)
		}
	}
	equal(t, bodies(t, s, ids[1]), []string{"one", "two", "three", "four"})
}

func TestUnknownID(t *testing.T) {
	s := open(t)
	_, thread := s.Thread("zzzzzz")
	_, reply := s.Reply("zzzzzz", post.Me, "hi")
	_, edit := s.Edit("zzzzzz", post.Me, "hi", 0)
	for name, err := range map[string]error{
		"thread": thread, "reply": reply, "edit": edit, "delete": s.Delete("zzzzzz"), "restore": s.Restore("zzzzzz"),
	} {
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestEdit(t *testing.T) {
	s := open(t)
	id := add(t, s, "the cap is 30 s #retry")[0]
	p, err := s.Edit(id, "claude-code", "the limit is 60 s #gateway", 1)
	if err != nil {
		t.Fatal(err)
	}
	equal(t, p.Rev, 2)
	equal(t, p.Author, "claude-code")

	// The index follows the new text.
	for query, want := range map[string]int{"cap": 0, "#retry": 0, "limit": 1, "#gateway": 1} {
		got, err := s.Find(query, 10)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != want {
			t.Errorf("find %q: %d results, want %d", query, len(got), want)
		}
	}

	var conflict *ConflictError
	if _, err := s.Edit(id, post.Me, "stale", 1); !errors.As(err, &conflict) || conflict.Current.Rev != 2 {
		t.Errorf("stale edit: %v", err)
	}
	if _, err := s.Edit(id, post.Me, "a\n---\nb", 0); err == nil {
		t.Error("edit accepted two posts")
	}
	var old string
	if err := s.db.QueryRow("SELECT body FROM revisions").Scan(&old); err != nil {
		t.Fatal(err)
	}
	equal(t, old, "the cap is 30 s #retry")
}

func TestQuotes(t *testing.T) {
	s := open(t)
	src := add(t, s, "root\n---\nsecond")
	doc := add(t, s, "all ![["+src[0]+"]]\n---\none ![["+src[1]+"]]\n---\nlink [["+src[0]+"]]")
	thread, err := s.Thread(doc[0])
	if err != nil {
		t.Fatal(err)
	}
	equal(t, len(thread.Quoted[src[0]]), 2) // the first post stands for its thread
	equal(t, len(thread.Quoted[src[1]]), 1)

	if _, err := s.Add(post.Me, "ok\n---\n[[zzzzzz]]"); err == nil {
		t.Error("accepted a reference to nothing")
	}
	recent, _ := s.Find("", 10)
	equal(t, len(recent), 2) // the failed write left nothing behind

	if err := s.Delete(src[0]); err == nil || !strings.Contains(err.Error(), doc[1]) {
		t.Errorf("deleted a quoted thread: %v", err)
	}
	if err := s.Delete(doc[0]); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(src[0]); err != nil {
		t.Errorf("quotes from deleted posts still count: %v", err)
	}
}

func TestDeleteAndRestore(t *testing.T) {
	s := open(t)
	ids := add(t, s, "one #a\n---\ntwo\n---\nthree")
	if err := s.Delete(ids[1]); err != nil {
		t.Fatal(err)
	}
	equal(t, bodies(t, s, ids[0]), []string{"one #a", "three"})
	if _, err := s.Reply(ids[0], post.Me, "four"); err != nil {
		t.Fatal(err)
	}
	// Make sure the two deletions carry different times.
	if _, err := s.db.Exec("UPDATE posts SET deleted_at = 1 WHERE deleted_at IS NOT NULL"); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ids[0]); err != nil {
		t.Fatal(err)
	}
	found, _ := s.Find("three", 10)
	tags, _ := s.Tags()
	equal(t, len(found)+len(tags), 0)
	if err := s.Restore(ids[0]); err != nil {
		t.Fatal(err)
	}
	equal(t, bodies(t, s, ids[0]), []string{"one #a", "three", "four"})
	if err := s.Restore(ids[1]); err != nil {
		t.Fatal(err)
	}
	equal(t, bodies(t, s, ids[0]), []string{"one #a", "two", "three", "four"})
}

func TestTags(t *testing.T) {
	s := open(t)
	add(t, s, "a #checkout/charge\n---\nb #checkout/refund")
	add(t, s, "c #checkout-old #infra")
	got, err := s.Tags()
	if err != nil {
		t.Fatal(err)
	}
	equal(t, got, []post.Tag{{Name: "checkout", Threads: 1}, {Name: "checkout/charge", Threads: 1},
		{Name: "checkout/refund", Threads: 1}, {Name: "checkout-old", Threads: 1}, {Name: "infra", Threads: 1}})
}

func TestFind(t *testing.T) {
	s := open(t)
	daemon := add(t, s, "The daemon owns the database #mem1\n---\nWhy: migrações in one place #decisão")[0]
	deploy := add(t, s, "Deploys stop on Friday #infra/deploy")[0]

	tests := []struct {
		name, query string
		want        []string
	}{
		{"recent first", "", []string{deploy, daemon}},
		{"accents are optional", "migracoes", []string{daemon}},
		{"prefix", "deploy", []string{deploy}},
		{"any word", "what happens on friday", []string{deploy}},
		{"parent tag", "#INFRA", []string{deploy}},
		{"subtag", "#infra/deploy", []string{deploy}},
		{"part of a tag", "#infra/dep", nil},
		{"tag in another post of the thread", "#decisao daemon", []string{daemon}},
		{"all tags must match", "#mem1 #infra", nil},
		{"tag filters words", "#infra daemon", nil},
		{"FTS syntax is plain text", `NEAR( "x AND body:* -`, nil},
		{"punctuation only", "--- ****", nil},
		{"nothing", "missing", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			results, err := s.Find(tt.query, 10)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, r := range results {
				got = append(got, r.Root.ID)
			}
			equal(t, got, tt.want)
		})
	}

	got, _ := s.Find("migrações", 10)
	if got[0].Posts != 2 || got[0].Match == nil || got[0].Match.Pos != 2 {
		t.Errorf("match = %+v", got[0])
	}
}

func TestReopenKeepsDataAndRefusesNewerSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mem1.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	id := add(t, s, "kept")[0]
	s.Close()

	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	equal(t, bodies(t, s, id), []string{"kept"})
	if _, err := s.db.Exec("PRAGMA user_version = 99"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if s, err := Open(path); err == nil {
		s.Close()
		t.Error("opened a database from a newer version")
	}
}
