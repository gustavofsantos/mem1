package store

import (
	"errors"
	"slices"
	"testing"

	"github.com/gustavofsantos/mem1/internal/memory"
)

// Whatever comes in, it is saved as the rules say or refused with an
// explanation. Any other error is a defect.
func FuzzStore(f *testing.F) {
	f.Add("A fact. #tag/sub", "why [[k3f9x2]]", "2027-01-01", "", "FREQ=MONTHLY;BYMONTHDAY=12", "tag")
	f.Add("caf\u00e9 \"quoted\" #Decis\u00e3o", "a\r\nb", "", "2040-01-01", "FREQ=YEARLY;BYEASTER=258", "#decisao caf\u00e9")
	f.Add("x", "", "", "", "", "a\x00b")
	f.Add("x", "", "9999-12-31", "9999-12-31", "", "* OR \"")
	f.Fuzz(func(t *testing.T, fact, details, from, until, rule, search string) {
		s := open(t)
		explained := func(err error) bool {
			var broken *memory.Error
			if err != nil && !errors.As(err, &broken) {
				t.Fatal(err)
			}
			return err != nil
		}
		_, err := s.Find(search, 10)
		explained(err)
		m, err := s.Add(memory.Me, memory.Change{Fact: &fact, Details: &details, From: &from, Until: &until, RRule: &rule})
		if explained(err) {
			return
		}
		if got, err := s.Get(m.ID); err != nil || got.Memory != m {
			t.Fatalf("saved %+v, got %+v, %v", m, got.Memory, err)
		}
		if same, err := s.Edit(m.ID, memory.Me, memory.Change{Fact: &m.Fact, Details: &m.Details}, 0); err != nil || same.Revision != 1 {
			t.Fatalf("saving it unchanged: %+v, %v", same, err)
		}
		for _, tag := range memory.Tags(m.Fact + "\n" + m.Details) {
			if !slices.Contains(find(t, s, "#"+tag), m.ID) {
				t.Fatalf("not found by #%s", tag)
			}
		}
		if _, err := s.Notices(); err != nil {
			t.Fatal(err)
		}
		_, err = s.Find(search, 10)
		explained(err)
	})
}
