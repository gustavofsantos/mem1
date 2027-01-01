package store

import (
	"testing"
	"time"

	"github.com/gustavofsantos/mem1/internal/memory"
)

func TestStats(t *testing.T) {
	s := open(t)
	a, b, c := add(t, s, "a"), add(t, s, "b"), add(t, s, "c")
	critical := add(t, s, "always seen", "importance=critical")
	use := func(day int, use memory.Use, ids ...string) {
		t.Helper()
		if err := s.use(in(day), use, ids); err != nil {
			t.Fatal(err)
		}
	}
	use(0, memory.Found, a, a, b) // the same one twice in a search counts once
	use(0, memory.Found)
	say := func(day int, id string, verdict memory.Verdict) {
		t.Helper()
		if err := s.feedback(in(day), id, memory.Feedback{Verdict: verdict, Author: "x"}); err != nil {
			t.Fatal(err)
		}
	}
	say(1, b, memory.Helped)
	say(1, a, memory.Helped)
	say(2, a, memory.Helped)
	say(2, a, memory.Unhelpful)

	st, err := s.stats(in(2))
	if err != nil {
		t.Fatal(err)
	}
	equal(t, []any{st.From, st.Until, st.Searches, st.Empty, st.Memories, st.Found, st.Read, st.Helped},
		[]any{in(0), in(2), 2, 1, 4, 2, 0, 2})
	if len(st.Worst) != 1 || st.Worst[0].ID != a || st.Unhelpful != 1 {
		t.Errorf("worst: %+v", st.Worst)
	}
	if len(st.Best) != 2 || st.Best[0].ID != a || st.Best[0].Helped != 2 || st.Best[0].Found != 1 || st.Best[1].ID != b {
		t.Errorf("best: %+v", st.Best)
	}
	equal(t, []any{len(st.Unfound), st.UnfoundFrom}, []any{0, in(29)})

	// The first day that the counts cover 30 days, nothing is older than them.
	if st, err = s.stats(in(29)); err != nil || st.From != in(0) || st.UnfoundFrom != "" || len(st.Unfound) != 0 {
		t.Errorf("%+v, %v", st, err)
	}
	// Then b was last used on day 1 and a on day 2, which are out on day 31.
	st, err = s.stats(in(31))
	if err != nil {
		t.Fatal(err)
	}
	equal(t, ids(st.Unfound), []string{b, c})
	equal(t, []any{st.From, st.Searches, st.Helped}, []any{in(2), 0, 1})

	if err := s.Delete(c); err != nil {
		t.Fatal(err)
	}
	if st, err = s.stats(in(40)); err != nil || st.Memories != 3 {
		t.Errorf("%+v, %v", st, err)
	}
	equal(t, ids(st.Unfound), []string{a, b})
	for _, m := range st.Unfound {
		if m.ID == critical {
			t.Error("a critical memory counts as not used")
		}
	}

	// A use that fails counts nothing.
	for _, bad := range []string{c, "zzzzzz"} {
		if err := s.Use(memory.Read, []string{a, bad}); err == nil {
			t.Errorf("%s was counted", bad)
		}
	}
	if err := s.Feedback(c, memory.Feedback{Verdict: memory.Helped, Author: "x"}); err != ErrDeleted {
		t.Errorf("feedback on a deleted one: %v", err)
	}
	if err := s.Use("day", []string{a}); err == nil {
		t.Error("a use that does not exist was counted")
	}
	if st, err = s.Stats(); err != nil || st.Read != 0 {
		t.Errorf("%+v, %v", st, err)
	}
	if day := time.Now().Format(time.DateOnly); st.Until != day {
		t.Errorf("until %s, not %s", st.Until, day)
	}
}

func TestDisputes(t *testing.T) {
	s := open(t)
	id := add(t, s, "a fact")
	say := func(verdict memory.Verdict, reason string) {
		t.Helper()
		if err := s.Feedback(id, memory.Feedback{Verdict: verdict, Reason: reason, Author: "x"}); err != nil {
			t.Fatal(err)
		}
	}
	edit := func(change memory.Change) {
		t.Helper()
		m, err := s.Edit(id, memory.Me, change, 0)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := s.Get(id); err != nil || got.Memory != m {
			t.Errorf("edit returned %+v, and then it is %+v, %v", m, got.Memory, err)
		}
	}
	want := func(verdict memory.Verdict, reasons ...string) {
		t.Helper()
		m, err := s.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, d := range m.Disputes {
			got = append(got, d.Reason)
		}
		equal(t, []any{m.Disputed, got}, []any{verdict, reasons})
		st, err := s.Stats()
		if err != nil || (len(st.Disputed) == 1) != (verdict != "") {
			t.Errorf("stats: %+v, %v", st.Disputed, err)
		}
	}
	want("")
	say(memory.Wrong, "one")
	say(memory.Outdated, "two")
	say(memory.Unhelpful, "")
	want(memory.Outdated, "two", "one")

	high, until, text := memory.High, in(3), "another fact"
	edit(memory.Change{Importance: &high}) // says nothing about the dispute
	want(memory.Outdated, "two", "one")
	edit(memory.Change{Until: &until})
	want("")

	say(memory.Wrong, "three")
	want(memory.Wrong, "three")
	say(memory.Helped, "")
	want("")
	say(memory.Wrong, "four")
	edit(memory.Change{Fact: &text})
	want("")
}
