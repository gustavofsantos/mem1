package memory

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestSplit(t *testing.T) {
	for in, want := range map[string][2]string{
		"  hi\n":                              {"hi", ""},
		"\none\r\ntwo\n\n\nwhy\n\n- a\n  b\n": {"one two", "why\n\n- a\n  b"},
		"fact\n\n  indented":                  {"fact", "  indented"},
		" \n":                                 {"", ""},
	} {
		if fact, details := Split(in); fact != want[0] || details != want[1] {
			t.Errorf("%q: got %q, %q", in, fact, details)
		}
	}
}

func TestApply(t *testing.T) {
	p := func(s string) *string { return &s }
	old := Content{Fact: "old", Details: "why", Importance: High, Validity: Validity{From: "2027-01-04"}}
	full := strings.Repeat("é", MaxFact)
	critical := Critical
	tests := []struct {
		name string
		ch   Change
		want Content
		err  string
	}{
		{"keeps what is not given", Change{Fact: p("new")}, Content{"new", "why", High, old.Validity, ""}, ""},
		{"options only", Change{Importance: &critical, From: p(""), RRule: p("rrule:freq=weekly;byday=fr")},
			Content{"old", "why", Critical, Validity{RRule: "FREQ=WEEKLY;BYDAY=FR"}, ""}, ""},
		{"limit counts characters, not bytes", Change{Fact: &full}, Content{full, "why", High, old.Validity, ""}, ""},
		{"decomposed accents count once", Change{Fact: p(strings.Repeat("e\u0301", MaxFact))}, Content{full, "why", High, old.Validity, ""}, ""},
		{"long fact", Change{Fact: p(full + "x")}, Content{}, "the fact has 141 characters"},
		{"long details", Change{Details: p(strings.Repeat("x", 601))}, Content{}, "the details have 601 characters"},
		{"empty", Change{Fact: p(" ")}, Content{}, "fact is missing"},
		{"escape sequence", Change{Details: p("\x1b[2J")}, Content{}, "U+001B"},
		{"invalid utf-8", Change{Fact: p("\xff")}, Content{}, "UTF-8"},
		{"until before from", Change{Until: p("2027-01-03")}, Content{}, "is before from"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.ch.Apply(old)
			if tt.err != "" {
				if err == nil || !strings.Contains(err.Error(), tt.err) {
					t.Fatalf("err = %v, want %q", err, tt.err)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Fatalf("got %+v, %v; want %+v", got, err, tt.want)
			}
			b, _ := json.Marshal(Memory{Content: got})
			var back Memory
			if err := json.Unmarshal(b, &back); err != nil || back.Content != got {
				t.Errorf("JSON %s became %+v, %v", b, back, err)
			}
		})
	}
}

func TestLabel(t *testing.T) {
	period := func(from, until string) Validity { return Validity{From: from, Until: until} }
	rule := func(r string) Validity { return Validity{RRule: r} }
	range20 := rule("FREQ=MONTHLY;BYMONTHDAY=20,21,22,23,24,25,26,27,28,29,30,31")
	tests := []struct {
		v            Validity
		today, label string
	}{
		{Validity{}, "2027-01-01", ""},
		{period("2027-01-04", "2027-01-15"), "2027-01-01", "from Jan 4"},
		{period("2027-01-04", "2027-01-15"), "2027-01-03", "tomorrow"},
		{period("2027-01-04", "2027-01-15"), "2027-01-04", "until Jan 15"},
		{period("2027-01-04", "2027-01-15"), "2027-01-15", "today"},
		{period("2027-01-04", "2027-01-15"), "2027-01-16", "ended Jan 15"},
		{period("2027-01-04", ""), "2030-01-01", "in effect"},
		{period("", "2028-01-15"), "2027-01-01", "until 2028-01-15"},
		{rule("FREQ=YEARLY;BYMONTH=4;BYMONTHDAY=7"), "2027-04-07", "today"},
		{rule("FREQ=YEARLY;BYMONTH=4;BYMONTHDAY=7"), "2027-04-08", "on 2028-04-07"},
		{rule("FREQ=YEARLY;BYMONTH=2;BYMONTHDAY=29"), "2028-03-01", "on 2032-02-29"},
		{rule("FREQ=MONTHLY;BYMONTHDAY=12"), "2027-01-11", "tomorrow"},
		{rule("FREQ=MONTHLY;BYMONTHDAY=-1"), "2028-02-01", "on Feb 29"},
		{range20, "2027-02-20", "until Feb 28"},
		{range20, "2027-02-28", "today"},
		{range20, "2027-03-01", "from Mar 20"},
		{rule("FREQ=WEEKLY;BYDAY=SA,SU,MO"), "2027-01-03", "until Jan 4"},
		{rule("FREQ=DAILY"), "2027-01-03", "in effect"},
		{period("2040-01-04", ""), "2027-01-01", "from 2040-01-04"},
		{Validity{"2027-01-01", "", "FREQ=YEARLY;INTERVAL=50"}, "2027-01-02", "not in the next 8 years"},
		{Validity{"2027-01-08", "", "FREQ=WEEKLY;INTERVAL=2"}, "2027-01-09", "on Jan 22"},
		{Validity{"2027-01-08", "2027-01-20", "FREQ=WEEKLY;BYDAY=FR"}, "2027-01-16", "ended"},
		{rule("NOT A RULE"), "2027-01-01", "rrule cannot be read"},
		{rule("FREQ=MONTHLY;BYMONTHDAY=40"), "2027-01-01", "rrule cannot be read"},
		{rule("FREQ=YEARLY;BYEASTER=300"), "2027-01-01", "rrule cannot be read"},
	}
	for _, tt := range tests {
		if got := tt.v.Label(tt.today); got != tt.label {
			t.Errorf("%+v on %s: %q, want %q", tt.v, tt.today, got, tt.label)
		}
	}
}

func TestBadValidity(t *testing.T) {
	for _, v := range []Validity{
		{From: "soon"}, {From: "2027-02-30"}, {Until: "2027-1-4"},
		{RRule: "monthly 12"}, {RRule: "FREQ=SOMETIMES"}, {RRule: "FREQ=MONTHLY;BYMONTHDAY=40"}, {RRule: "BYMONTHDAY=4"},
		{RRule: "FREQ=HOURLY"}, {RRule: "FREQ=DAILY;BYHOUR=3"}, {RRule: "FREQ=DAILY;COUNT=3"}, {RRule: "FREQ=DAILY;UNTIL=20270101"},
		{From: "0001-01-01"}, {RRule: "FREQ=DAILY;DTSTART=20270101T000000Z"}, {RRule: "FREQ=DAILY;INTERVAL=0"}, {RRule: "FREQ=DAILY;COUNT=0"},
		{RRule: "FREQ=MONTHLY"}, {RRule: "FREQ=WEEKLY;INTERVAL=2;BYDAY=FR"},
		{RRule: "FREQ=YEARLY;BYMONTH=2;BYMONTHDAY=30"}, {RRule: "DTSTART:20270101T000000Z\nRRULE:FREQ=DAILY"},
		// The parser takes these, and then fails in the years that do not have them.
		{RRule: "FREQ=YEARLY;BYEASTER=258"}, {RRule: "FREQ=YEARLY;BYEASTER=-81"},
		{Until: "2040-01-01", RRule: "FREQ=YEARLY;BYEASTER=258"},
		{RRule: "FREQ=MONTHLY;BYDAY=8MO"}, {RRule: "FREQ=MONTHLY;BYDAY=1MO,-6FR"},
		{RRule: "FREQ=YEARLY;BYMONTH=12;BYDAY=8MO"}, {Until: "2040-01-01", RRule: "FREQ=MONTHLY;BYDAY=6MO"},
	} {
		if got, err := v.check(); err == nil {
			t.Errorf("%+v was accepted as %+v", v, got)
		}
	}
}

func TestLimitsOfRulesWorkInEveryYear(t *testing.T) {
	// These years have the earliest and the latest Easter there can be.
	for _, rule := range []string{
		"FREQ=YEARLY;BYEASTER=-80", "FREQ=YEARLY;BYEASTER=257",
		"FREQ=MONTHLY;BYDAY=5MO,-5SU", "FREQ=YEARLY;BYMONTH=1,2,12;BYDAY=5MO,-5SU", "FREQ=YEARLY;BYDAY=53MO,-53SU",
	} {
		v, err := Validity{RRule: rule}.check()
		if err != nil {
			t.Errorf("%s: %v", rule, err)
			continue
		}
		for year := 1700; year < 2300; year++ {
			if got := v.Label(fmt.Sprintf("%d-01-01", year)); got == "rrule cannot be read" {
				t.Errorf("%s in %d: %s", rule, year, got)
			}
		}
	}
}

func TestLenCountsURLsAs23(t *testing.T) {
	if n := Len("see https://example.com/" + strings.Repeat("a", 500)); n != 4+23 {
		t.Fatalf("got %d", n)
	}
	if n := Len("https://" + strings.Repeat("a", maxURL)); n != 8+maxURL {
		t.Fatalf("a URL over the limit counts as %d", n)
	}
}

func TestRuleProblemsAreNotAboutGo(t *testing.T) {
	for rule, want := range map[string]string{
		"FREQ=MONTHLY;BYMONTHDAY=x":   `"X" is not a valid number`,
		"FREQ=DAILY;":                 "each part is NAME=VALUE",
		"FREQ=WEEKLY;BYDAY=FRIDAY":    "the days are MO, TU, WE, TH, FR, SA and SU",
		"FREQ=DAILY;BYHOUR=3":         "remove BYHOUR",
		"FREQ=MONTHLY;BYMONTHDAY=1,,": `"" is not a valid number`,
		"FREQ=YEARLY;BYEASTER=300":    "BYEASTER goes from -80 to 257",
		"FREQ=MONTHLY;BYDAY=8MO":      "the number before a day goes from -5 to 5",
	} {
		if _, err := (Validity{RRule: rule}).check(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", rule, err, want)
		}
	}
}

func TestTags(t *testing.T) {
	got := Tags("#Decisão on (#mem1-v2) #decisao issue #42 `#include` https://x.dev/#frag a#b #checkout/Charge/ #c")
	if want := []string{"decisao", "mem1-v2", "checkout/charge", "c"}; !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestRefs(t *testing.T) {
	p := func(text string) *string { return &text }
	for _, tt := range []struct {
		change Change
		want   string
	}{
		{Change{}, "k3f9x2"},
		{Change{Refs: p("p7m1qa, K3F9X2 p7m1qa")}, "k3f9x2 p7m1qa"},
		{Change{AddRefs: "0aaaaa k3f9x2", RemoveRefs: "zzzzzz"}, "0aaaaa k3f9x2"},
		{Change{RemoveRefs: "k3f9x2"}, ""},
	} {
		got, err := tt.change.Apply(Content{Fact: "x", Refs: "k3f9x2"})
		if err != nil || got.Refs != tt.want {
			t.Errorf("%+v: %q, %v; want %q", tt.change, got.Refs, err, tt.want)
		}
	}
	for _, text := range []string{"nope", "k3f9x2p7m1qa", "--", "k3f\x1b9x2"} {
		if _, err := (Change{AddRefs: text}).Apply(Content{Fact: "x"}); err == nil || !strings.Contains(err.Error(), "Nothing was saved") {
			t.Errorf("%q: %v", text, err)
		}
	}
}
