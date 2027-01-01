package memory

import (
	"strings"
	"time"
)

// Use is something that an agent did with a memory.
type Use string

// The uses that are counted.
const (
	Found Use = "found" // a search matched it and printed it
	Read  Use = "read"  // it was shown whole
)

// MaxReason is the size limit of the reason of a feedback, in characters.
const MaxReason = 280

// Verdict is what an author says about a memory after using it.
type Verdict string

// Outdated and Wrong dispute the memory, and need a reason.
const (
	Helped    Verdict = "helped"    // it changed what the author did
	Unhelpful Verdict = "unhelpful" // true, but of no use
	Outdated  Verdict = "outdated"  // it was true once
	Wrong     Verdict = "wrong"     // it is not what the author observed
)

// Feedback is a verdict and who gave it.
type Feedback struct {
	Verdict Verdict   `json:"verdict"`
	Reason  string    `json:"reason,omitempty"`
	Author  string    `json:"author"`
	At      time.Time `json:"at"`
}

// Check returns the feedback as it is saved, or why it cannot be.
func (f Feedback) Check() (Feedback, error) {
	if err := CheckAuthor(f.Author); err != nil {
		return f, err
	}
	if err := checkText("the reason", f.Reason); err != nil {
		return f, Errorf("%v. Nothing was saved.", err)
	}
	f.Reason = strings.Join(strings.Fields(clean(f.Reason)), " ")
	switch f.Verdict {
	case Helped, Unhelpful:
		if f.Reason != "" {
			return f, Errorf("--reason is only for outdated and wrong. Nothing was saved.")
		}
	case Outdated, Wrong:
		if f.Reason == "" {
			return f, Errorf("%s needs what you observed: --reason '<one sentence>'. Nothing was saved.", f.Verdict)
		}
	default:
		return f, Errorf("feedback is helped, unhelpful, outdated or wrong, not %.40q. Nothing was saved.", string(f.Verdict))
	}
	if n := Len(f.Reason); n > MaxReason {
		return f, Errorf("the reason has %d characters; the limit is %d. Nothing was saved.", n, MaxReason)
	}
	return f, nil
}

// Used is a memory, how many times agents used it and what was said about it.
type Used struct {
	Memory
	Found     int `json:"found"`
	Read      int `json:"read"`
	Helped    int `json:"helped"`
	Unhelpful int `json:"unhelpful"`
}

// Stats tells how much agents used the memories between two days, both
// included.
type Stats struct {
	From     string `json:"from"`
	Until    string `json:"until"`
	Searches int    `json:"searches"`
	Empty    int    `json:"empty"` // searches that found nothing

	// How many memories are in use, and how many of them were used at least once
	// in each way.
	Memories  int `json:"memories"`
	Found     int `json:"found"`
	Read      int `json:"read"`
	Helped    int `json:"helped"`
	Unhelpful int `json:"unhelpful"`

	Best     []Used   `json:"best"`     // those that helped, the most first
	Worst    []Used   `json:"worst"`    // those that were unhelpful, the most first
	Disputed []Memory `json:"disputed"` // now, whenever it was said; the latest first
	// Unfound are memories that agents did not use, the oldest first. They are
	// only known from the day UnfoundFrom on, if it is not empty.
	Unfound     []Memory `json:"unfound"`
	UnfoundFrom string   `json:"unfound_from,omitempty"`
}
