package tui

import (
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/gustavofsantos/mem1/internal/memory"
)

// word is a piece of text that the filter looks into: its letters, folded, and
// where the first one is in the text.
type word struct {
	runes []rune
	at    int
}

// entry is a memory of the list, with its words ready: the filter goes through
// all of them on each key.
type entry struct {
	memory  memory.Memory
	row     row
	fact    []word
	details []word
	tags    []string
	tagged  []word // the tags and the id
}

func newEntry(m memory.Memory) entry {
	e := entry{memory: m, row: memoryRow(m), details: words(m.Details), tags: memory.Tags(m.Fact + "\n" + m.Details)}
	e.fact = words(e.row.text)
	for _, tag := range e.tags {
		e.tagged = append(e.tagged, word{runes: fold(tag)})
	}
	e.tagged = append(e.tagged, word{runes: fold(m.ID)})
	return e
}

// under reports whether the memory has the tag or a subtag of it.
func (e *entry) under(tag string) bool {
	return slices.ContainsFunc(e.tags, func(t string) bool { return t == tag || strings.HasPrefix(t, tag+"/") })
}

// fold drops case and accents, and keeps one rune for each rune of text.
func fold(text string) []rune {
	runes := []rune(text)
	for i, r := range runes {
		if r > unicode.MaxASCII {
			r = []rune(norm.NFD.String(string(r)))[0]
		}
		runes[i] = unicode.ToLower(r)
	}
	return runes
}

func words(text string) []word {
	runes := fold(text)
	var all []word
	start := -1
	for i, r := range runes {
		letter := unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r)
		if letter && start < 0 {
			start = i
		}
		if !letter && start >= 0 {
			all = append(all, word{runes[start:i], start})
			start = -1
		}
	}
	if start >= 0 {
		all = append(all, word{runes[start:], start})
	}
	return all
}

// How well a word matches, best first.
const (
	prefix = iota
	inside
	scattered // begins the same and has the other letters in order, as chkt in checkout
	nowhere
)

// match returns how well w matches typed, and the runes of w that it found.
func (w word) match(typed []rune) (int, []int) {
	if len(typed) == 0 {
		return prefix, nil
	}
	if len(typed) > len(w.runes) {
		return nowhere, nil
	}
	run := func(from int) []int {
		at := make([]int, len(typed))
		for i := range at {
			at[i] = from + i
		}
		return at
	}
	for i := 0; i+len(typed) <= len(w.runes); i++ {
		if slices.Equal(w.runes[i:i+len(typed)], typed) {
			if i == 0 {
				return prefix, run(0)
			}
			return inside, run(i)
		}
	}
	if w.runes[0] != typed[0] {
		return nowhere, nil
	}
	var at []int
	for i, r := range w.runes {
		if len(at) < len(typed) && r == typed[len(at)] {
			at = append(at, i)
		}
	}
	if len(at) < len(typed) {
		return nowhere, nil
	}
	return scattered, at
}

// best returns the best match in all, as runes of their text.
func best(all []word, typed []rune) (int, []int) {
	score, found := nowhere, []int(nil)
	for _, w := range all {
		if s, at := w.match(typed); s < score {
			score, found = s, at
			for i := range found {
				found[i] += w.at
			}
			if s == prefix {
				break
			}
		}
	}
	return score, found
}

// query is what the person typed in the filter. A word after # looks only at
// tags.
type query []struct {
	runes []rune
	tag   bool
}

func parseQuery(text string) query {
	var q query
	for _, field := range strings.Fields(text) {
		name, tag := strings.CutPrefix(field, "#")
		if tag {
			q = append(q, struct {
				runes []rune
				tag   bool
			}{fold(name), true})
			continue
		}
		for _, w := range words(field) {
			q = append(q, struct {
				runes []rune
				tag   bool
			}{w.runes, false})
		}
	}
	return q
}

// score returns how well a memory matches every word, lower is better, and the
// runes of its fact that were found. What is only in the details comes last.
func (q query) score(e *entry) (score int, matched []int, ok bool) {
	for _, typed := range q {
		if typed.tag && len(typed.runes) == 0 {
			return 0, nil, false // # alone asks for the tags
		}
		s, at := best(e.tagged, typed.runes)
		if !typed.tag {
			at = nil
			if inFact, found := best(e.fact, typed.runes); inFact <= s && inFact < nowhere {
				s, at = inFact, found
			}
			if s == nowhere {
				if s, _ = best(e.details, typed.runes); s < nowhere {
					s += nowhere
				} else {
					return 0, nil, false
				}
			}
		} else if s == nowhere {
			return 0, nil, false
		} else {
			at = nil
		}
		score += s
		matched = append(matched, at...)
	}
	slices.Sort(matched)
	return score, slices.Compact(matched), true
}

// tags returns the rows of the tags that match. Only one word can be a tag.
func (q query) tags(all []memory.Tag) []row {
	if len(q) != 1 {
		return nil
	}
	type scored struct {
		row
		score int
	}
	var found []scored
	for _, t := range all {
		if s, at := (word{runes: fold(t.Name)}).match(q[0].runes); s < nowhere {
			for i := range at {
				at[i]++ // the # before the name
			}
			found = append(found, scored{tagRow(t, at), s})
		}
	}
	slices.SortStableFunc(found, func(a, b scored) int { return a.score - b.score })
	rows := make([]row, len(found))
	for i := range found {
		rows[i] = found[i].row
	}
	return rows
}
