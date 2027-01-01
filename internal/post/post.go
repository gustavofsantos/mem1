// Package post holds the rules of what a post is: its size, its tags, its
// references and how text is split into a thread. It does no I/O.
package post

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
	// MaxChars is the size limit of one post.
	MaxChars = 280
	// MaxPerWrite is how many posts a single write may create.
	MaxPerWrite = 10
	// urlChars is what any URL costs, however long it is.
	urlChars = 23
)

// Me is the author of what a person writes.
const Me = "me"

// Post is one stored post. Pos starts at 1; the first post names the thread.
type Post struct {
	ID        string    `json:"id"`
	Pos       int       `json:"pos"`
	Body      string    `json:"body"`
	Author    string    `json:"author"`
	CreatedAt time.Time `json:"created_at"`
	Rev       int       `json:"rev"` // grows by one on each edit
}

// Thread is a whole thread. Quoted maps the id in each ![[id]] to the post it
// names, or to its whole thread when that post is the first one.
type Thread struct {
	Posts  []Post            `json:"posts"`
	Quoted map[string][]Post `json:"quoted,omitempty"`
}

// Result is one thread returned by a search.
type Result struct {
	Root  Post  `json:"root"`
	Posts int   `json:"posts"`
	Match *Post `json:"match,omitempty"` // best post, when it is not Root
}

// Tag is a tag in use. Threads counts its subtags too.
type Tag struct {
	Name    string `json:"name"`
	Threads int    `json:"threads"`
}

// Ref is a [[id]] link or a ![[id]] quote.
type Ref struct {
	ID    string
	Quote bool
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
	refRE = regexp.MustCompile(`(!?)\[\[([0-9a-z]{6})\]\]`)
	// A quote of anything but an id is always a mistake. Plain [[ is not:
	// it is also shell syntax.
	badQuoteRE = regexp.MustCompile(`!\[\[([^\]\n]*)\]\]`)
)

// Split turns text into the posts of a thread, separated by lines containing
// only "---", and checks every rule. It returns either all posts or an error.
func Split(text string) ([]string, error) {
	if !utf8.ValidString(text) {
		return nil, Errorf("the text is not valid UTF-8")
	}
	text = norm.NFC.String(strings.ReplaceAll(text, "\r\n", "\n"))
	for _, r := range text {
		// Escape sequences would run in the terminal of whoever reads the post.
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return nil, Errorf("the text has the control character %U; remove it", r)
		}
	}

	bodies := Parts(text)
	if len(bodies) == 0 {
		return nil, Errorf("the post is empty")
	}
	if len(bodies) > MaxPerWrite {
		return nil, Errorf("%d posts; the limit is %d per write. Nothing was saved.\nCut what is not essential.", len(bodies), MaxPerWrite)
	}
	var long []string
	for i, body := range bodies {
		if n := Len(body); n > MaxChars {
			long = append(long, fmt.Sprintf("post %d has %d characters; the limit is %d.", i+1, n, MaxChars))
		}
		for _, m := range badQuoteRE.FindAllStringSubmatch(body, -1) {
			if !refRE.MatchString(m[0]) {
				return nil, Errorf("![[%s]] does not name a post; ids look like k3f9x2", m[1])
			}
		}
	}
	if long != nil {
		return nil, Errorf("%s\nNothing was saved. Cut what is not essential. If there is more than one idea,\nwrite a thread, with a line of --- between posts.", strings.Join(long, "\n"))
	}
	return bodies, nil
}

// Parts separates text at the lines that contain only "---", without
// checking any rule. Empty parts are dropped.
func Parts(text string) []string {
	var parts []string
	var current []string
	flush := func() {
		if part := strings.TrimSpace(strings.Join(current, "\n")); part != "" {
			parts = append(parts, part)
		}
		current = nil
	}
	for line := range strings.SplitSeq(text, "\n") {
		if strings.TrimSpace(line) == "---" {
			flush()
			continue
		}
		current = append(current, line)
	}
	flush()
	return parts
}

// Len counts characters the way the limit does.
func Len(body string) int {
	urls := urlRE.FindAllString(body, -1)
	return utf8.RuneCountInString(urlRE.ReplaceAllString(body, "")) + urlChars*len(urls)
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

// Refs returns the references in text, in order of appearance.
func Refs(text string) []Ref {
	var refs []Ref
	for _, m := range refRE.FindAllStringSubmatch(text, -1) {
		refs = append(refs, Ref{ID: m[2], Quote: m[1] != ""})
	}
	return refs
}

// WithoutQuotes returns text without its ![[id]] marks.
func WithoutQuotes(text string) string {
	return strings.TrimSpace(refRE.ReplaceAllStringFunc(text, func(ref string) string {
		if strings.HasPrefix(ref, "!") {
			return ""
		}
		return ref
	}))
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
