package memory

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Schedule is the set of days on which a memory applies. The zero value is
// every day.
type Schedule struct {
	every    string // "", yearly, monthly or weekly
	from, to string // as written; to is empty for a single day, "*" if it never ends
}

// Horizon is how many days ahead a date is announced.
const Horizon = 7

// last stands for the last day of a month, whichever it is.
const last = "last"

const open = "*"

var weekdays = []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}

// ParseSchedule reads one of the forms that its error lists.
func ParseSchedule(text string) (Schedule, error) {
	text = strings.ToLower(strings.TrimSpace(text))
	if text == "" {
		return Schedule{}, nil
	}
	bad := Errorf("When does not understand %q. Nothing was saved. Use one of:\n"+
		"  2027-01-15                one day\n"+
		"  2027-01-04..2027-01-15    a period; 2027-01-04.. has no end\n"+
		"  yearly 04-07              every year, April 7\n"+
		"  monthly 20..last          every month, from day 20 to the last\n"+
		"  weekly fri                every week", text)

	var s Schedule
	days := text
	if every, rest, ok := strings.Cut(text, " "); ok {
		s.every, days = every, strings.TrimSpace(rest)
	}
	from, to, period := strings.Cut(days, "..")
	s.from, s.to = strings.TrimSpace(from), strings.TrimSpace(to)
	if s.every == "" && period && s.to == "" {
		s.to = open
	} else if period && s.to == "" {
		return Schedule{}, bad
	}
	for _, day := range []string{s.from, s.to} {
		if day != "" && day != open && !s.valid(day) {
			return Schedule{}, bad
		}
	}
	if s.from == "" {
		return Schedule{}, bad
	}
	if s.every == "" && s.to != "" && s.to != open && s.to < s.from {
		return Schedule{}, Errorf("When ends before it starts: %q. Nothing was saved.", text)
	}
	if s.to == s.from {
		s.to = ""
	}
	return s, nil
}

func (s Schedule) valid(day string) bool {
	switch s.every {
	case "":
		_, err := time.Parse(time.DateOnly, day)
		return err == nil
	case "yearly":
		_, err := time.Parse(time.DateOnly, "2024-"+day) // a leap year
		return err == nil
	case "monthly":
		n, err := strconv.Atoi(day)
		return day == last || err == nil && n >= 1 && n <= 31
	case "weekly":
		return weekday(day) >= 0
	}
	return false
}

func weekday(name string) int {
	for i, w := range weekdays {
		if w == name {
			return i
		}
	}
	return -1
}

func (s Schedule) String() string {
	text := strings.TrimSpace(s.every + " " + s.from)
	switch s.to {
	case "":
		return text
	case open:
		return text + ".."
	}
	return text + ".." + s.to
}

// MarshalText and UnmarshalText keep the JSON and the database readable.
func (s Schedule) MarshalText() ([]byte, error) { return []byte(s.String()), nil }

// UnmarshalText reads what MarshalText wrote.
func (s *Schedule) UnmarshalText(text []byte) (err error) {
	*s, err = ParseSchedule(string(text))
	return err
}

// Day returns the calendar day of t where the user is. Every day in this
// package is midnight UTC, so that adding days never meets a clock change.
func Day(t time.Time) time.Time {
	y, m, d := t.Local().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// Applies reports whether day is in the schedule.
func (s Schedule) Applies(day time.Time) bool {
	var now, from, to int
	value := func(text string) int {
		n, _ := strconv.Atoi(strings.ReplaceAll(text, "-", ""))
		return n
	}
	switch s.every {
	case "":
		if s.from == "" {
			return true
		}
		now, from, to = value(day.Format("20060102")), value(s.from), value(s.to)
		if s.to == open {
			return now >= from
		}
	case "yearly":
		now, from, to = value(day.Format("0102")), value(s.from), value(s.to)
	case "monthly":
		monthEnd := day.AddDate(0, 1, -day.Day()).Day()
		number := func(text string) int {
			if text == last {
				return monthEnd
			}
			return value(text)
		}
		now, from, to = day.Day(), number(s.from), number(s.to)
	case "weekly":
		now, from, to = int(day.Weekday()), weekday(s.from), weekday(s.to)
	}
	switch {
	case s.to == "":
		return now == from
	case from <= to:
		return from <= now && now <= to
	case s.to == last: // day 31 to the last, in a shorter month
		return false
	}
	return now >= from || now <= to // over the end of the week, month or year
}

// next returns the first day from day on when the schedule applies.
func (s Schedule) next(day time.Time) (time.Time, bool) {
	if s.every == "" && s.from != "" {
		if start, _ := time.Parse(time.DateOnly, s.from); start.After(day) {
			return start, true
		}
		return day, s.Applies(day)
	}
	for range 8 * 366 { // February 29 can be eight years away
		if s.Applies(day) {
			return day, true
		}
		day = day.AddDate(0, 0, 1)
	}
	return day, false
}

// Near reports whether the schedule applies within Horizon days of today.
func (s Schedule) Near(today time.Time) bool {
	day, ok := s.next(today)
	return ok && !day.After(today.AddDate(0, 0, Horizon))
}

// Label says in a few words how the schedule relates to today. It is empty
// for a memory that always applies.
func (s Schedule) Label(today time.Time) string {
	if s == (Schedule{}) {
		return ""
	}
	date := func(day time.Time) string {
		if day.Year() == today.Year() {
			return day.Format("Jan 2")
		}
		return day.Format(time.DateOnly)
	}
	day, ok := s.next(today)
	switch {
	case !ok:
		if s.to != "" {
			day, _ = time.Parse(time.DateOnly, s.to)
		} else {
			day, _ = time.Parse(time.DateOnly, s.from)
		}
		return "ended " + date(day)
	case day.Equal(today):
		if s.to == open {
			return "in effect"
		}
		if s.every == "" && s.to != "" {
			day, _ = time.Parse(time.DateOnly, s.to)
		}
		for range 366 {
			if next := day.AddDate(0, 0, 1); s.Applies(next) {
				day = next
				continue
			}
			break
		}
		if day.Equal(today) {
			return "today"
		}
		return "until " + date(day)
	case day.Equal(today.AddDate(0, 0, 1)):
		return "tomorrow"
	case s.to == "":
		return fmt.Sprintf("on %s", date(day))
	}
	return "from " + date(day)
}

// Notice reports whether the memory belongs in every search today.
func (c Content) Notice(today time.Time) bool { return c.Important && c.When.Applies(today) }
