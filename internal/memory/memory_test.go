package memory

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	when := func(s string) Schedule {
		w, err := ParseSchedule(s)
		if err != nil {
			t.Fatal(err)
		}
		return w
	}
	full := strings.Repeat("é", MaxFact)
	tests := []struct {
		name, in string
		want     Content
		err      string
	}{
		{"fact", "  hi\n", Content{Fact: "hi"}, ""},
		{"wrapped fact and details", "\none\r\ntwo\n\nwhy\n\n- a\n  b\n", Content{Fact: "one two", Details: "why\n\n- a\n  b"}, ""},
		{"fields", "fact\n\nwhy\n\nImportant: yes\nWhen: Monthly 20..last\n", Content{Fact: "fact", Details: "why", Important: true, When: when("monthly 20..last")}, ""},
		{"fields right below", "fact\nimportant: yes", Content{Fact: "fact", Important: true}, ""},
		{"empty fields", "fact\n\n\nImportant: no\nWhen:\n", Content{Fact: "fact"}, ""},
		{"field names inside the details", "fact\n\nWhen: it rains\nthen stop", Content{Fact: "fact", Details: "When: it rains\nthen stop"}, ""},
		{"limit counts characters, not bytes", full, Content{Fact: full}, ""},
		{"decomposed accents count once", strings.Repeat("e\u0301", MaxFact), Content{Fact: full}, ""},
		{"long fact", full + "x", Content{}, "the fact has 141 characters"},
		{"long details", "f\n\n" + strings.Repeat("x", 601), Content{}, "the details have 601 characters"},
		{"empty", " \n\n", Content{}, "fact is missing"},
		{"only fields", "Important: yes", Content{}, "fact is missing"},
		{"bad important", "f\n\nImportant: very", Content{}, "yes or no"},
		{"bad when", "f\n\nWhen: soon", Content{}, "monthly 20..last"},
		{"escape sequence", "\x1b[2J", Content{}, "U+001B"},
		{"invalid utf-8", "\xff", Content{}, "UTF-8"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Parse(tt.in)
			if tt.err != "" {
				if err == nil || !strings.Contains(err.Error(), tt.err) {
					t.Fatalf("err = %v, want %q", err, tt.err)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Fatalf("got %+v, %v; want %+v", got, err, tt.want)
			}
			if again, err := Parse(got.String()); err != nil || again != got {
				t.Errorf("written as %q, reads as %+v, %v", got.String(), again, err)
			}
		})
	}
}

func TestSchedule(t *testing.T) {
	tests := []struct{ when, today, label string }{
		{"2027-01-04..2027-01-15", "2027-01-01", "from Jan 4"},
		{"2027-01-04..2027-01-15", "2027-01-03", "tomorrow"},
		{"2027-01-04..2027-01-15", "2027-01-04", "until Jan 15"},
		{"2027-01-04..2027-01-15", "2027-01-15", "today"},
		{"2027-01-04..2027-01-15", "2027-01-16", "ended Jan 15"},
		{"2026-01-04", "2027-01-16", "ended 2026-01-04"},
		{"2027-01-04..", "2030-01-01", "in effect"},
		{"yearly 04-07", "2027-04-07", "today"},
		{"yearly 04-07", "2027-04-08", "on 2028-04-07"},
		{"yearly 12-20..01-05", "2026-12-31", "until 2027-01-05"},
		{"yearly 02-29", "2027-03-01", "on 2028-02-29"},
		{"monthly 12", "2027-01-11", "tomorrow"},
		{"monthly 20..last", "2027-02-20", "until Feb 28"},
		{"monthly 20..last", "2027-02-28", "today"},
		{"monthly last", "2028-02-01", "on Feb 29"},
		{"monthly 31..last", "2027-02-28", "from Mar 31"},
		{"monthly 28..3", "2027-01-30", "until Feb 3"},
		{"weekly fri", "2027-01-01", "today"},
		{"weekly sat..mon", "2027-01-03", "until Jan 4"},
	}
	for _, tt := range tests {
		s, err := ParseSchedule(tt.when)
		if err != nil {
			t.Errorf("%s: %v", tt.when, err)
			continue
		}
		today, _ := time.Parse(time.DateOnly, tt.today)
		if got := s.Label(today); got != tt.label {
			t.Errorf("%s on %s: %q, want %q", tt.when, tt.today, got, tt.label)
		}
		if s.String() != tt.when {
			t.Errorf("%s is written as %s", tt.when, s)
		}
	}
	for _, bad := range []string{"soon", "2027-02-30", "2027-1-4", "..2027-01-04", "..", "monthly", "monthly 0", "monthly 32", "monthly 3..",
		"yearly 13-01", "weekly friday", "daily 3", "2027-01-15..2027-01-04"} {
		if s, err := ParseSchedule(bad); err == nil {
			t.Errorf("%q was read as %q", bad, s)
		}
	}
}

func TestNear(t *testing.T) {
	s, _ := ParseSchedule("monthly 12")
	for day, want := range map[int]bool{4: false, 5: true, 12: true, 13: false} {
		if got := s.Near(time.Date(2027, 1, day, 0, 0, 0, 0, time.UTC)); got != want {
			t.Errorf("day %d: %v", day, got)
		}
	}
}

func TestJSONKeepsTheSchedule(t *testing.T) {
	in, _ := Parse("f\n\nWhen: weekly fri")
	b, err := json.Marshal(Memory{ID: "k3f9x2", Content: in})
	var out Memory
	if err != nil || json.Unmarshal(b, &out) != nil || out.Content != in {
		t.Errorf("%s: %+v, %v", b, out, err)
	}
}

func TestLenCountsURLsAs23(t *testing.T) {
	if n := Len("see https://example.com/" + strings.Repeat("a", 500)); n != 4+23 {
		t.Fatalf("got %d", n)
	}
}

func TestTags(t *testing.T) {
	got := Tags("#Decisão on (#mem1-v2) #decisao issue #42 `#include` https://x.dev/#frag a#b #checkout/Charge/ #c")
	if want := []string{"decisao", "mem1-v2", "checkout/charge", "c"}; !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestRefs(t *testing.T) {
	got := Refs("see [[k3f9x2]], [[p7m1qa]] and [[k3f9x2]], not [[nope]] or [[ -f x ]]")
	if want := []string{"k3f9x2", "p7m1qa"}; !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
