// Package memory holds the rules of what a memory is: a fact, its details,
// its tags and references, whether it is important and when it applies. It
// does no I/O.
package memory

import (
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

const (
	// MaxFact and MaxDetails are size limits, in characters.
	MaxFact    = 140
	MaxDetails = 600
	// MaxImportant is how many important memories may apply on the same day.
	// With more, none of them would stand out.
	MaxImportant = 5
	// urlChars is what any URL costs, however long it is.
	urlChars = 23
)

// Me is the author of what a person writes.
const Me = "me"

// Content is what a memory says. Each revision has one, and never changes.
type Content struct {
	// Fact makes sense on its own. Lists and searches show only this.
	Fact string `json:"fact"`
	// Details is optional: why, evidence, when it does not hold.
	Details string `json:"details,omitempty"`
	// Important memories appear in every search while they apply.
	Important bool `json:"important,omitempty"`
	// When says on which days the memory applies; empty means always.
	When Schedule `json:"when,omitzero"`
}

// Memory is a memory as its latest revision left it.
type Memory struct {
	ID string `json:"id"`
	Content
	Revision  int       `json:"revision"` // starts at 1
	Author    string    `json:"author"`   // of this revision
	RevisedAt time.Time `json:"revised_at"`
	Deleted   bool      `json:"deleted,omitempty"`
}

// Full is a memory and the memories it refers to, in order.
type Full struct {
	Memory
	Refs []Memory `json:"refs,omitempty"`
}

// Notices are the memories that should be seen without being searched for.
type Notices struct {
	Important []Memory `json:"important"` // apply today
	Dates     []Memory `json:"dates"`     // apply today or in the next days
}

// Tag is a tag in use. Memories counts its subtags too.
type Tag struct {
	Name     string `json:"name"`
	Memories int    `json:"memories"`
}

// Error is a rule the author broke. Its text says how to fix it.
type Error struct{ msg string }

func (e *Error) Error() string { return e.msg }

// Errorf returns an *Error.
func Errorf(format string, args ...any) error {
	return &Error{fmt.Sprintf(format, args...)}
}

var (
	urlRE = regexp.MustCompile(`https?://\S+`)
	// The character before # rules out URL fragments and inline code.
	tagRE   = regexp.MustCompile("(^|[^\\p{L}\\p{N}_/&#`])#(\\p{L}[\\p{L}\\p{M}\\p{N}_-]*(?:/[\\p{L}\\p{M}\\p{N}_-]+)*)")
	refRE   = regexp.MustCompile(`\[\[([0-9a-z]{6})\]\]`)
	fieldRE = regexp.MustCompile(`(?i)^(important|when):(?:\s+(.*))?$`)
)

// Parse reads a memory from text. The first paragraph is the fact, the rest
// is the details, and the last lines may be "Important: yes" and "When: ...".
func Parse(text string) (Content, error) {
	if !utf8.ValidString(text) {
		return Content{}, Errorf("the text is not valid UTF-8")
	}
	for _, r := range text {
		// Escape sequences would run in the terminal of whoever reads this.
		if unicode.IsControl(r) && r != '\n' && r != '\t' && r != '\r' {
			return Content{}, Errorf("the text has the control character %U; remove it", r)
		}
	}
	fact, details, fields := Sections(norm.NFC.String(text))
	c := Content{Fact: fact, Details: details}
	for name, value := range fields {
		switch name {
		case "important":
			switch strings.ToLower(value) {
			case "yes":
				c.Important = true
			case "no", "":
			default:
				return Content{}, Errorf("Important is yes or no, not %q. Nothing was saved.", value)
			}
		case "when":
			when, err := ParseSchedule(value)
			if err != nil {
				return Content{}, err
			}
			c.When = when
		}
	}
	if c.Fact == "" {
		return Content{}, Errorf("the fact is missing: the first paragraph says it in one sentence")
	}
	var long []string
	if n := Len(c.Fact); n > MaxFact {
		long = append(long, fmt.Sprintf("the fact has %d characters; the limit is %d. It is the first paragraph:\nleave an empty line before the details.", n, MaxFact))
	}
	if n := Len(c.Details); n > MaxDetails {
		long = append(long, fmt.Sprintf("the details have %d characters; the limit is %d. Cut what is not essential,\nor save another fact as its own memory.", n, MaxDetails))
	}
	if long != nil {
		return Content{}, Errorf("%s\nNothing was saved.", strings.Join(long, "\n"))
	}
	return c, nil
}

// Sections separates the parts of a text without checking any rule. Names in
// fields are in lower case.
func Sections(text string) (fact, details string, fields map[string]string) {
	lines := strings.Split(strings.ReplaceAll(text, "\r", ""), "\n")
	fields = map[string]string{}
	end := len(lines)
	for ; end > 0; end-- {
		line := strings.TrimSpace(lines[end-1])
		if line == "" {
			continue
		}
		m := fieldRE.FindStringSubmatch(line)
		if m == nil {
			break
		}
		if name := strings.ToLower(m[1]); fields[name] == "" {
			fields[name] = strings.TrimSpace(m[2])
		}
	}
	start := 0
	for start < end && strings.TrimSpace(lines[start]) == "" {
		start++
	}
	blank := start
	for blank < end && strings.TrimSpace(lines[blank]) != "" {
		blank++
	}
	// Agents wrap long lines; a wrapped fact is still one sentence.
	fact = strings.Join(strings.Fields(strings.Join(lines[start:blank], " ")), " ")
	details = strings.Trim(strings.Join(lines[blank:end], "\n"), "\n")
	return fact, strings.TrimRight(details, " \t\n"), fields
}

// String writes the memory the way Parse reads it.
func (c Content) String() string {
	s := c.Fact
	if c.Details != "" {
		s += "\n\n" + c.Details
	}
	if c.Important || c.When != (Schedule{}) {
		s += "\n"
	}
	if c.Important {
		s += "\nImportant: yes"
	}
	if c.When != (Schedule{}) {
		s += "\nWhen: " + c.When.String()
	}
	return s
}

// Len counts characters the way the limits do.
func Len(text string) int {
	urls := urlRE.FindAllString(text, -1)
	return utf8.RuneCountInString(urlRE.ReplaceAllString(text, "")) + urlChars*len(urls)
}

// Tags returns the distinct normalized tags in text, in order of appearance.
func Tags(text string) []string {
	var tags []string
	seen := map[string]bool{}
	for _, m := range tagRE.FindAllStringSubmatch(text, -1) {
		if tag := fold(m[2]); !seen[tag] {
			seen[tag] = true
			tags = append(tags, tag)
		}
	}
	return tags
}

// WithoutTags returns text with its tags removed.
func WithoutTags(text string) string {
	return tagRE.ReplaceAllString(text, "$1")
}

// TagSpans returns the byte ranges of the tags in text, # included.
func TagSpans(text string) [][2]int {
	var spans [][2]int
	for _, m := range tagRE.FindAllStringSubmatchIndex(text, -1) {
		spans = append(spans, [2]int{m[4] - 1, m[5]})
	}
	return spans
}

// Refs returns the distinct ids in the [[id]] of text, in order of appearance.
func Refs(text string) []string {
	var ids []string
	seen := map[string]bool{}
	for _, m := range refRE.FindAllStringSubmatch(text, -1) {
		if !seen[m[1]] {
			seen[m[1]] = true
			ids = append(ids, m[1])
		}
	}
	return ids
}

// RefSpans returns the byte ranges of each [[id]] in text.
func RefSpans(text string) [][]int { return refRE.FindAllStringIndex(text, -1) }

// fold makes #Decisão and #decisao the same tag.
func fold(tag string) string {
	return strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Mn, r) {
			return -1
		}
		return unicode.ToLower(r)
	}, norm.NFD.String(tag))
}
