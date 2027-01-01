// Package post holds the rules of what a post is: its size, its tags and how
// text is split into a thread. It does no I/O.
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

// Post is one stored post. Pos starts at 1; the first post names the thread.
type Post struct {
	ID        string    `json:"id"`
	Pos       int       `json:"pos"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"created_at"`
}

// Error is a rule the author broke. Its text says how to fix it.
type Error struct{ msg string }

func (e *Error) Error() string { return e.msg }

func errorf(format string, args ...any) error {
	return &Error{fmt.Sprintf(format, args...)}
}

var (
	urlRE = regexp.MustCompile(`https?://\S+`)
	// The character before # rules out URL fragments and inline code.
	tagRE = regexp.MustCompile("(?:^|[^\\p{L}\\p{N}_/&#`])#(\\p{L}[\\p{L}\\p{M}\\p{N}_-]*)")
)

// Split turns text into the posts of a thread, separated by lines containing
// only "---", and checks every rule. It returns either all posts or an error.
func Split(text string) ([]string, error) {
	if !utf8.ValidString(text) {
		return nil, errorf("o texto não é UTF-8 válido")
	}
	text = norm.NFC.String(strings.ReplaceAll(text, "\r\n", "\n"))
	for _, r := range text {
		// Escape sequences would run in the terminal of whoever reads the post.
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return nil, errorf("o texto contém o caractere de controle %U; remova-o", r)
		}
	}

	var bodies []string
	var current []string
	flush := func() {
		if body := strings.TrimSpace(strings.Join(current, "\n")); body != "" {
			bodies = append(bodies, body)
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

	if len(bodies) == 0 {
		return nil, errorf("o post está vazio")
	}
	if len(bodies) > MaxPerWrite {
		return nil, errorf("são %d posts; o limite por escrita é %d. Nada foi salvo.\nCorte o que não for essencial.", len(bodies), MaxPerWrite)
	}
	var long []string
	for i, body := range bodies {
		if n := Len(body); n > MaxChars {
			long = append(long, fmt.Sprintf("o post %d tem %d caracteres; o limite é %d.", i+1, n, MaxChars))
		}
	}
	if long != nil {
		return nil, errorf("%s\nNada foi salvo. Corte o que não for essencial. Se houver mais de uma ideia,\nescreva uma thread, com uma linha --- entre os posts.", strings.Join(long, "\n"))
	}
	return bodies, nil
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
		if tag := fold(m[1]); !seen[tag] {
			seen[tag] = true
			tags = append(tags, tag)
		}
	}
	return tags
}

// WithoutTags returns text with its tags removed.
func WithoutTags(text string) string {
	return tagRE.ReplaceAllString(text, " ")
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
