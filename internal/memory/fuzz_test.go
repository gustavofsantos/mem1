package memory

import "testing"

// A rule that is accepted today must still work in many years.
func FuzzValidity(f *testing.F) {
	for _, rule := range []string{
		"", "FREQ=MONTHLY;BYMONTHDAY=12", "FREQ=YEARLY;BYWEEKNO=53;BYDAY=MO", "FREQ=MONTHLY;BYDAY=+5MO;BYSETPOS=-1",
		"FREQ=YEARLY;BYYEARDAY=-366", "FREQ=WEEKLY;INTERVAL=2;WKST=SU", "FREQ=YEARLY;BYDAY=-53SU;BYMONTH=2",
		"FREQ=YEARLY;BYEASTER=258", "FREQ=DAILY;BYEASTER=-80",
	} {
		f.Add("2027-01-01", "", rule)
		f.Add("", "2100-01-01", rule)
	}
	f.Fuzz(func(t *testing.T, from, until, rule string) {
		v, err := Validity{from, until, rule}.check()
		if err != nil {
			return
		}
		if again, err := v.check(); err != nil || again != v {
			t.Fatalf("%+v became %+v, %v", v, again, err)
		}
		periods, err := v.Periods(Today(), 40*366)
		if err != nil {
			t.Fatalf("%+v was accepted: %v", v, err)
		}
		for i, p := range periods {
			if p.Last < p.First || i > 0 && p.First <= AddDays(periods[i-1].Last, 1) {
				t.Fatalf("%+v: %v is out of order", v, periods[max(i-1, 0):i+1])
			}
		}
	})
}
