//go:build !windows

package screen

import (
	"testing"

	"charm.land/cvt"
)

func TestCharactersSplitBetweenReads(t *testing.T) {
	const text = "a 👨\u200d👩\u200d👧\u200d👦 é ☂\ufe0f שלום *"
	for i := range len(text) + 1 {
		term := &Terminal{emulator: cvt.NewSafeEmulator(40, 1)}
		out := &output{t: term}
		out.Write([]byte(text[:i]))
		out.Write([]byte(text[i:]))
		if got := term.Text(); got != text {
			t.Errorf("split at byte %d: got %q, want %q", i, got, text)
		}
	}
}
