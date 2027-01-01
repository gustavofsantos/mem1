package memory

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/teambition/rrule-go"
)

const (
	// Forever is the last day of a period without an end.
	Forever = "9999-12-31"
	// Horizon is how many days ahead recurring days are computed.
	Horizon = 400
	// Soon is how many days ahead a date is announced.
	Soon = 7
)

// Validity says on which days a memory applies. The zero value is always.
// Dates are ISO 8601 and inclusive; RRule is a recurrence rule of RFC 5545.
type Validity struct {
	From  string `json:"from,omitempty"`
	Until string `json:"until,omitempty"`
	RRule string `json:"rrule,omitempty"`
}

// Period is a run of days, both included.
type Period struct{ First, Last string }

// Today returns the current date where the user is.
func Today() string { return time.Now().Format(time.DateOnly) }

// AddDays returns the date n days after date.
func AddDays(date string, n int) string { return parse(date).AddDate(0, 0, n).Format(time.DateOnly) }

// parse reads a date that was already checked. Dates are midnight UTC, so
// that adding days never meets a clock change.
func parse(date string) time.Time {
	t, _ := time.Parse(time.DateOnly, date)
	return t
}

func (v Validity) check() (Validity, error) {
	for _, d := range []struct{ name, date string }{{"from", v.From}, {"until", v.Until}} {
		// Years before 1000 are typing mistakes, and year 1 means "not set" to rrule.
		if _, err := time.Parse(time.DateOnly, d.date); d.date != "" && (err != nil || d.date < "1000") {
			return v, Errorf("%s is a date such as 2027-01-15, not %q. Nothing was saved.", d.name, d.date)
		}
	}
	if v.From != "" && v.Until != "" && v.Until < v.From {
		return v, Errorf("until (%s) is before from (%s). Nothing was saved.", v.Until, v.From)
	}
	if v.RRule == "" {
		return v, nil
	}
	v.RRule = strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(v.RRule)), "RRULE:")
	bad := func(reason string) error {
		return Errorf("rrule %q: %s. Nothing was saved.\nIt is a recurrence rule of RFC 5545, such as FREQ=MONTHLY;BYMONTHDAY=12", v.RRule, reason)
	}
	if strings.ContainsAny(v.RRule, "\n ") {
		return v, bad("it has spaces")
	}
	// The parser takes these, but they would be ignored.
	switch has := func(name string) bool { return strings.Contains(v.RRule, name+"=") }; {
	case has("DTSTART"):
		return v, bad("use from in place of DTSTART")
	case has("COUNT"), has("UNTIL"):
		return v, bad("use until in place of COUNT and UNTIL")
	case has("BYHOUR"), has("BYMINUTE"), has("BYSECOND"):
		return v, bad("memories apply on whole days; remove BYHOUR, BYMINUTE and BYSECOND")
	}
	o, err := rrule.StrToROption(v.RRule)
	if err != nil {
		return v, bad(ruleProblem(err))
	}
	if o.Interval == 0 && strings.Contains(v.RRule, "INTERVAL=") {
		return v, bad("INTERVAL starts at 1")
	}
	if _, err := rrule.NewRRule(*o); err != nil {
		return v, bad(err.Error())
	}
	switch {
	case o.Freq > rrule.DAILY:
		return v, bad("memories apply on whole days, so FREQ is YEARLY, MONTHLY, WEEKLY or DAILY")
	case v.From == "" && o.Interval > 1:
		return v, bad("INTERVAL counts from a date; set from")
	case v.From == "" && o.Freq != rrule.DAILY && len(o.Byweekday)+len(o.Bymonthday)+len(o.Byyearday)+len(o.Byeaster) == 0:
		return v, bad("it does not say which days; add BYMONTHDAY or BYDAY, or set from")
	}
	// The longest wait for a day that exists is for a February 29.
	start := max(v.From, Today())
	if v.Until == "" && len(v.Periods(start, 8*366)) == 0 {
		return v, bad("no day in the next 8 years matches it")
	}
	return v, nil
}

// ruleProblem says what is wrong with a rule in words that do not depend on
// knowing the parser.
func ruleProblem(err error) string {
	var number *strconv.NumError
	switch {
	case errors.As(err, &number):
		return fmt.Sprintf("%q is not a valid number", number.Num)
	case err.Error() == "wrong format":
		return "each part is NAME=VALUE, with one ; between parts"
	case strings.HasPrefix(err.Error(), "undefined weekday"):
		return err.Error() + "; the days are MO, TU, WE, TH, FR, SA and SU"
	}
	return err.Error()
}

// Periods returns the periods that touch the days after start, in order.
// Recurring ones are cut at both ends.
func (v Validity) Periods(start string, days int) []Period {
	end := AddDays(start, days)
	first, last := v.From, v.Until
	if last == "" {
		last = Forever
	}
	if v.RRule == "" {
		if last < start || first > end {
			return nil
		}
		return []Period{{first, last}}
	}
	o, err := rrule.StrToROption(v.RRule)
	if err != nil {
		return nil
	}
	first, last = max(first, start), min(last, end)
	// Without from, no part of the rule depends on where it starts.
	o.Dtstart = parse(first)
	if v.From != "" {
		o.Dtstart = parse(v.From)
	}
	rule, err := rrule.NewRRule(*o)
	if err != nil {
		return nil
	}
	var periods []Period
	for _, t := range rule.Between(parse(first), parse(last), true) {
		day := t.Format(time.DateOnly)
		if n := len(periods); n > 0 && AddDays(periods[n-1].Last, 1) == day {
			periods[n-1].Last = day
		} else {
			periods = append(periods, Period{day, day})
		}
	}
	return periods
}

// Ended reports whether the last day is already past.
func (v Validity) Ended(today string) bool { return v.Until != "" && v.Until < today }

// Label says in a few words how the validity relates to today. It is empty
// for a memory that always applies.
func (v Validity) Label(today string) string {
	if v == (Validity{}) {
		return ""
	}
	date := func(day string) string {
		if day[:4] == today[:4] {
			return parse(day).Format("Jan 2")
		}
		return day
	}
	if v.Ended(today) {
		return "ended " + date(v.Until)
	}
	days := Horizon
	periods := v.Periods(today, days)
	if len(periods) == 0 {
		days = 8 * 366
		periods = v.Periods(today, days)
	}
	if len(periods) == 0 {
		switch {
		case v.From > today:
			return "from " + date(v.From)
		case v.RRule != "" && v.Until == "":
			return "not in the next 8 years"
		}
		return "ended"
	}
	p := periods[0]
	switch {
	case p.First > AddDays(today, 1) && p.First == p.Last:
		return "on " + date(p.First)
	case p.First > AddDays(today, 1):
		return "from " + date(p.First)
	case p.First > today:
		return "tomorrow"
	case p.Last == Forever, v.RRule != "" && p.Last == AddDays(today, days):
		return "in effect"
	case p.Last == today:
		return "today"
	}
	return "until " + date(p.Last)
}
