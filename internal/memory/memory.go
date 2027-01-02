// Package memory holds the rules of what a memory is: a fact, its details,
// its tags and references, how important it is and when it applies. It does
// no I/O.
package memory

import (
	"fmt"
	"regexp"
	"slices"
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
	// MaxCritical is how many critical memories may apply on the same day.
	// With more, none of them would stand out.
	MaxCritical = 5
	// MaxQuery is the size limit of a search, in characters.
	MaxQuery = 1000
	// MaxAuthor is the size limit of the name of an author, in characters.
	MaxAuthor = 32
	// urlChars is what a URL costs, up to maxURL characters. A longer one
	// costs all of them, since every search that finds it prints it.
	urlChars = 23
	maxURL   = 2000
)

// Me is the author of what a person writes.
const Me = "me"

// Importance is how much attention a memory asks for.
type Importance int

// Each level changes where a memory appears.
const (
	Normal   Importance = iota // found by relevance
	High                       // before normal ones that match a search about as well
	Critical                   // on top of every search, while it applies
)

var levels = []string{"normal", "high", "critical"}

// ParseImportance reads the name of a level.
func ParseImportance(name string) (Importance, error) {
	i := slices.Index(levels, strings.ToLower(strings.TrimSpace(name)))
	if i < 0 {
		return 0, Errorf("importance is normal, high or critical, not %q. Nothing was saved.", name)
	}
	return Importance(i), nil
}

func (i Importance) String() string { return levels[i] }

// MarshalText writes the name of the level.
func (i Importance) MarshalText() ([]byte, error) { return []byte(i.String()), nil }

// UnmarshalText reads the name of a level.
func (i *Importance) UnmarshalText(text []byte) (err error) {
	*i, err = ParseImportance(string(text))
	return err
}

// Content is what a memory says. Each revision has one, and never changes.
type Content struct {
	// Fact makes sense on its own. Lists and searches show only this.
	Fact string `json:"fact"`
	// Details is optional: why, evidence, when it does not hold.
	Details    string     `json:"details,omitempty"`
	Importance Importance `json:"importance"`
	Validity
	// Refs are the ids of other memories, a set: sorted, each one once, with a
	// space between them.
	Refs string `json:"refs,omitempty"`
}

// Change is what an author sets. Nil fields keep their value.
type Change struct {
	Fact       *string     `json:"fact,omitempty"`
	Details    *string     `json:"details,omitempty"`
	Importance *Importance `json:"importance,omitempty"`
	From       *string     `json:"from,omitempty"`
	Until      *string     `json:"until,omitempty"`
	RRule      *string     `json:"rrule,omitempty"`
	// Refs replaces the set of ids. AddRefs and RemoveRefs change it.
	Refs       *string `json:"refs,omitempty"`
	AddRefs    string  `json:"add_refs,omitempty"`
	RemoveRefs string  `json:"remove_refs,omitempty"`
}

// Memory is a memory as its latest revision left it.
type Memory struct {
	ID string `json:"id"`
	Content
	Revision  int       `json:"revision"` // starts at 1
	Author    string    `json:"author"`   // of this revision
	RevisedAt time.Time `json:"revised_at"`
	Deleted   bool      `json:"deleted,omitempty"`
	// Disputed is the latest verdict, Outdated or Wrong, that still counts.
	Disputed Verdict `json:"disputed,omitempty"`
}

// Full is a memory, the memories that its Refs name, the ones in use whose Refs
// name it, and why it is disputed.
type Full struct {
	Memory
	References []Memory   `json:"references,omitempty"`
	ReferredBy []Memory   `json:"referred_by,omitempty"`
	Disputes   []Feedback `json:"disputes,omitempty"` // the latest first
}

// Notices are the memories that should be seen without being searched for.
type Notices struct {
	Critical []Memory `json:"critical"` // apply today
	Dates    []Memory `json:"dates"`    // apply today or in the next days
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
	tagRE = regexp.MustCompile("(^|[^\\p{L}\\p{N}_/&#`])#(\\p{L}[\\p{L}\\p{M}\\p{N}_-]*(?:/[\\p{L}\\p{M}\\p{N}_-]+)*)")
	idRE  = regexp.MustCompile("^[0-9a-z]{6}$")
)

// Apply returns c with the change made, or the rule that it breaks.
func (ch Change) Apply(c Content) (Content, error) {
	if err := ch.CheckText(); err != nil {
		return c, err
	}
	for _, f := range []struct {
		from *string
		to   *string
	}{{ch.Fact, &c.Fact}, {ch.Details, &c.Details}, {ch.From, &c.From}, {ch.Until, &c.Until}, {ch.RRule, &c.RRule}} {
		if f.from != nil {
			*f.to = clean(*f.from)
		}
	}
	if ch.Importance != nil {
		c.Importance = *ch.Importance
	}
	c.Fact = strings.Join(strings.Fields(c.Fact), " ")
	// A fact of only zero-width characters would be an empty line in a search.
	if !strings.ContainsFunc(c.Fact, func(r rune) bool { return r != ' ' && unicode.IsPrint(r) }) {
		return c, Errorf("the fact is missing: the first paragraph says it in one sentence. Nothing was saved.")
	}
	var long []string
	if n := Len(c.Fact); n > MaxFact {
		long = append(long, fmt.Sprintf("the fact has %d characters; the limit is %d. It is the first paragraph:\nleave an empty line before the details.", n, MaxFact))
	}
	if n := Len(c.Details); n > MaxDetails {
		long = append(long, fmt.Sprintf("the details have %d characters; the limit is %d. Cut what is not essential,\nor save another fact as its own memory.", n, MaxDetails))
	}
	if long != nil {
		return c, Errorf("%s\nNothing was saved.", strings.Join(long, "\n"))
	}
	var err error
	if c.Refs, err = ch.refs(c.Refs); err != nil {
		return c, Errorf("%v\nNothing was saved.", err)
	}
	c.Validity, err = c.Validity.check()
	return c, err
}

// refs returns the set of ids in old with the change made.
func (ch Change) refs(old string) (string, error) {
	if ch.Refs != nil {
		old = *ch.Refs
	}
	set, err := parseIDs(old + " " + ch.AddRefs)
	if err != nil {
		return "", err
	}
	removed, err := parseIDs(ch.RemoveRefs)
	if err != nil {
		return "", err
	}
	set = slices.DeleteFunc(set, func(id string) bool { return slices.Contains(removed, id) })
	slices.Sort(set)
	return strings.Join(slices.Compact(set), " "), nil
}

func parseIDs(text string) ([]string, error) {
	var ids []string
	for _, word := range strings.FieldsFunc(text, func(r rune) bool { return r == ',' || unicode.IsSpace(r) }) {
		id, err := ParseID(word)
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, nil
}

// ParseID reads one id. Agents copy ids along with the marks around them.
func ParseID(text string) (string, error) {
	id := strings.ToLower(strings.TrimFunc(text, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) }))
	if !idRE.MatchString(id) {
		return "", Errorf("%.40q is not an id, which is 6 letters and digits, such as k3f9x2. Search with: m1 find", text)
	}
	return id, nil
}

// CheckText refuses text that cannot be stored or shown as it was written. The
// client calls it too, because JSON would replace invalid UTF-8 silently.
func (ch Change) CheckText() error {
	for _, f := range []struct {
		name string
		text *string
	}{{"the fact", ch.Fact}, {"the details", ch.Details}, {"from", ch.From}, {"until", ch.Until}, {"rrule", ch.RRule},
		{"the references", ch.Refs}, {"the references", &ch.AddRefs}, {"the references", &ch.RemoveRefs}} {
		if f.text == nil {
			continue
		}
		if err := checkText(f.name, *f.text); err != nil {
			return Errorf("%v. Nothing was saved.", err)
		}
	}
	return nil
}

// CheckAuthor refuses a name that cannot be shown in one short line.
func CheckAuthor(name string) error {
	if err := checkText("the author", name); err != nil {
		return Errorf("%v. Nothing was saved.", err)
	}
	if !strings.ContainsFunc(name, func(r rune) bool { return r != ' ' && unicode.IsPrint(r) }) {
		return Errorf("the author is missing: it says who writes, such as claude-code. Nothing was saved.")
	}
	if strings.ContainsAny(name, "\r\n\t") {
		return Errorf("the author has a line break or a tab. It is a name, such as claude-code. Nothing was saved.")
	}
	if n := utf8.RuneCountInString(name); n > MaxAuthor {
		return Errorf("the author has %d characters; the limit is %d. Nothing was saved.", n, MaxAuthor)
	}
	return nil
}

// CheckQuery refuses a search that cannot be run as it was written.
func CheckQuery(query string) error {
	if err := checkText("the search", query); err != nil {
		return Errorf("%v", err)
	}
	if n := utf8.RuneCountInString(query); n > MaxQuery {
		return Errorf("the search has %d characters; the limit is %d. Use a few words or a #tag.", n, MaxQuery)
	}
	return nil
}

func checkText(name, text string) error {
	for i, r := range text {
		if _, size := utf8.DecodeRuneInString(text[i:]); r == utf8.RuneError && size == 1 {
			return fmt.Errorf("the byte 0x%X in %s, %s, is not valid UTF-8", text[i], name, place(text[:i]))
		}
		// Escape sequences would run in the terminal of whoever reads this.
		if unicode.IsControl(r) && r != '\n' && r != '\t' && !strings.HasPrefix(text[i:], "\r\n") {
			return fmt.Errorf("remove the control character %U from %s, %s", r, name, place(text[:i]))
		}
	}
	return nil
}

// place says where something is by the characters before it, which are valid.
func place(before string) string {
	if before == "" {
		return "at the start"
	}
	runes := []rune(before)
	return fmt.Sprintf("after %q", string(runes[max(0, len(runes)-20):]))
}

func clean(text string) string {
	text = strings.ReplaceAll(norm.NFC.String(text), "\r\n", "\n")
	return strings.TrimRight(strings.Trim(text, "\n"), " \t\n")
}

// Split separates the first paragraph of text, the fact, from the details.
func Split(text string) (fact, details string) {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	blank := func(line string) bool { return strings.TrimSpace(line) == "" }
	start := 0
	for start < len(lines) && blank(lines[start]) {
		start++
	}
	end := start
	for end < len(lines) && !blank(lines[end]) {
		end++
	}
	// Agents wrap long lines; a wrapped fact is still one sentence.
	fact = strings.Join(strings.Fields(strings.Join(lines[start:end], " ")), " ")
	for end < len(lines) && blank(lines[end]) {
		end++
	}
	return fact, strings.TrimRight(strings.Join(lines[end:], "\n"), " \t\n")
}

// Text is the fact and the details, the way Split reads them.
func (c Content) Text() string { return strings.TrimSpace(c.Fact + "\n\n" + c.Details) }

// Len counts characters the way the limits do.
func Len(text string) int {
	n := utf8.RuneCountInString(text)
	for _, url := range urlRE.FindAllString(text, -1) {
		if size := utf8.RuneCountInString(url); size <= maxURL {
			n += urlChars - size
		}
	}
	return n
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

// fold makes #Decisão and #decisao the same tag.
func fold(tag string) string {
	return strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Mn, r) {
			return -1
		}
		return unicode.ToLower(r)
	}, norm.NFD.String(tag))
}
