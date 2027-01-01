package store

import (
	"errors"
	"path/filepath"
	"testing"
)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "com espaço?.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func add(t *testing.T, s *Store, text string) string {
	t.Helper()
	posts, err := s.Add(text)
	if err != nil {
		t.Fatal(err)
	}
	return posts[0].ID
}

func TestReplyAppendsToTheThreadOfAnyPost(t *testing.T) {
	s := open(t)
	posts, err := s.Add("um\n---\ndois")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Reply(posts[0].ID, "três"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Reply(posts[1].ID, "quatro"); err != nil {
		t.Fatal(err)
	}
	thread, err := s.Thread(posts[1].ID)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"um", "dois", "três", "quatro"} {
		if thread[i].Body != want || thread[i].Pos != i+1 {
			t.Errorf("post %d = %+v, want %q", i+1, thread[i], want)
		}
	}
}

func TestUnknownID(t *testing.T) {
	s := open(t)
	if _, err := s.Thread("zzzzzz"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Thread: %v", err)
	}
	if _, err := s.Reply("zzzzzz", "oi"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Reply: %v", err)
	}
}

func TestFind(t *testing.T) {
	s := open(t)
	daemon := add(t, s, "O daemon é dono do banco #mem1\n---\nMotivo: migrações em um só lugar #decisão")
	deploy := add(t, s, "Deploys param na sexta #infra")

	tests := []struct {
		name, query string
		want        []string
	}{
		{"recent first", "", []string{deploy, daemon}},
		{"accents are optional", "migracoes", []string{daemon}},
		{"prefix", "deploy", []string{deploy}},
		{"any word", "o que acontece na sexta", []string{deploy, daemon}},
		{"tag", "#INFRA", []string{deploy}},
		{"tag in another post of the thread", "#decisao daemon", []string{daemon}},
		{"all tags must match", "#mem1 #infra", nil},
		{"tag filters words", "#infra daemon", nil},
		{"FTS syntax is plain text", `NEAR( "x AND body:* -`, nil},
		{"punctuation only", "--- ****", nil},
		{"nothing", "inexistente", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := s.Find(tt.query)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != len(tt.want) {
				t.Fatalf("got %+v, want %v", got, tt.want)
			}
			for i := range got {
				if got[i].Root.ID != tt.want[i] {
					t.Errorf("result %d = %s, want %s", i, got[i].Root.ID, tt.want[i])
				}
			}
		})
	}

	got, _ := s.Find("migrações")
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
	id := add(t, s, "persistente")
	s.Close()

	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Thread(id); err != nil {
		t.Error(err)
	}
	if _, err := s.db.Exec("PRAGMA user_version = 99"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if s, err := Open(path); err == nil {
		s.Close()
		t.Error("opened a database from a newer version")
	}
}
