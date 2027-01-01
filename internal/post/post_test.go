package post

import (
	"slices"
	"strings"
	"testing"
)

func TestSplit(t *testing.T) {
	full := strings.Repeat("é", MaxChars)
	tests := []struct {
		name, in string
		want     []string
		err      string
	}{
		{"single", "  hi\n", []string{"hi"}, ""},
		{"thread", "one\n---\r\ntwo\nlines\n --- \n", []string{"one", "two\nlines"}, ""},
		{"dashes inside a line stay", "a --- b", []string{"a --- b"}, ""},
		{"limit counts characters, not bytes", full, []string{full}, ""},
		{"decomposed accents count once", strings.Repeat("e\u0301", MaxChars), []string{full}, ""},
		{"too long", "ok\n---\n" + full + "x", nil, "post 2 has 281 characters"},
		{"too many", strings.Repeat("x\n---\n", 11), nil, "11 posts"},
		{"empty", " \n---\n", nil, "empty"},
		{"escape sequence", "\x1b[2J", nil, "U+001B"},
		{"invalid utf-8", "\xff", nil, "UTF-8"},
		{"quote of a title", "![[My note]]", nil, "![[My note]] does not name a post"},
		{"shell brackets", "[[ -f x ]] && y", []string{"[[ -f x ]] && y"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Split(tt.in)
			if tt.err != "" {
				if err == nil || !strings.Contains(err.Error(), tt.err) {
					t.Fatalf("err = %v, want %q", err, tt.err)
				}
				return
			}
			if err != nil || !slices.Equal(got, tt.want) {
				t.Fatalf("got %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}

func TestLenCountsURLsAs23(t *testing.T) {
	if n := Len("see https://example.com/" + strings.Repeat("a", 500)); n != 4+23 {
		t.Fatalf("got %d", n)
	}
}

func TestTags(t *testing.T) {
	got := Tags("#Decisão on (#mem1-v2) #decisao issue #42 `#include` https://x.dev/#frag a#b #checkout/Charge/ #c")
	if want := []string{"decisao", "mem1-v2", "checkout/charge", "c"}; !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestRefs(t *testing.T) {
	got := Refs("see [[k3f9x2]] and ![[p7m1qa]], not [[nope]]")
	if want := []Ref{{"k3f9x2", false}, {"p7m1qa", true}}; !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
