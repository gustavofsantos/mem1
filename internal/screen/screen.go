//go:build !windows

// Package screen runs a program in a real terminal that has no window, to
// press its keys and read what it shows. It is for tests and for trying the
// interface from a script; m1 itself does not use it.
package screen

import (
	"fmt"
	"image/color"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf8"

	"charm.land/cvt"
	"github.com/creack/pty"
)

// Quiet is how long a program must print nothing for its screen to be settled.
const Quiet = 60 * time.Millisecond

// Terminal is a running program and its screen.
type Terminal struct {
	emulator *cvt.SafeEmulator
	pty      *os.File
	cmd      *exec.Cmd
	printed  atomic.Int64 // when the last output came, in nanoseconds
	exited   chan struct{}
	err      error // how the program ended; read it after exited
}

// Start runs cmd in a terminal of the given size. The environment is the one
// of cmd, plus TERM.
func Start(cmd *exec.Cmd, width, height int) (*Terminal, error) {
	if cmd.Env == nil {
		cmd.Env = os.Environ()
	}
	cmd.Env = append(cmd.Env, "TERM=xterm-256color")
	file, err := pty.StartWithSize(cmd, size(width, height))
	if err != nil {
		return nil, err
	}
	t := &Terminal{emulator: cvt.NewSafeEmulator(width, height), pty: file, cmd: cmd, exited: make(chan struct{})}
	t.emulator.SetDefaultForegroundColor(color.White)
	t.emulator.SetDefaultBackgroundColor(color.Black)
	t.printed.Store(time.Now().UnixNano())
	go io.Copy(file, t.emulator) // keys, and answers to what the program asks
	go func() {
		// The read fails once the program and its children have left.
		out := &output{t: t}
		io.Copy(out, file)
		t.emulator.Write(out.held)
		t.err = cmd.Wait()
		close(t.exited)
	}()
	return t, nil
}

func size(width, height int) *pty.Winsize {
	return &pty.Winsize{Cols: uint16(width), Rows: uint16(height)}
}

// output draws what the program prints. A read can end in the middle of a
// character such as 👨‍👩‍👧‍👦, and the emulator would draw its parts as separate
// characters. So what comes after the last ASCII byte waits for the next read.
type output struct {
	t    *Terminal
	held []byte
}

func (o *output) Write(b []byte) (int, error) {
	o.held = append(o.held, b...)
	end := len(o.held)
	for end > 0 && o.held[end-1] >= utf8.RuneSelf {
		end--
	}
	_, err := o.t.emulator.Write(o.held[:end])
	o.held = append(o.held[:0], o.held[end:]...)
	o.t.printed.Store(time.Now().UnixNano())
	return len(b), err
}

var names = map[string]cvt.KeyPressEvent{
	"enter": {Code: cvt.KeyEnter}, "esc": {Code: cvt.KeyEscape}, "tab": {Code: cvt.KeyTab},
	"backspace": {Code: cvt.KeyBackspace}, "delete": {Code: cvt.KeyDelete},
	"up": {Code: cvt.KeyUp}, "down": {Code: cvt.KeyDown}, "left": {Code: cvt.KeyLeft}, "right": {Code: cvt.KeyRight},
	"home": {Code: cvt.KeyHome}, "end": {Code: cvt.KeyEnd}, "pgup": {Code: cvt.KeyPgUp}, "pgdown": {Code: cvt.KeyPgDown},
	"space": {Code: cvt.KeySpace, Text: " "},
}

// Press sends keys by name: a character, "enter", "up", "ctrl+z".
func (t *Terminal) Press(keys ...string) error {
	for _, name := range keys {
		key, ok := names[name]
		rest, ctrl := strings.CutPrefix(name, "ctrl+")
		switch {
		case ok:
		case ctrl && len(rest) == 1:
			key = cvt.KeyPressEvent{Code: rune(rest[0]), Mod: cvt.ModCtrl}
		case len([]rune(name)) == 1:
			key = cvt.KeyPressEvent{Code: []rune(name)[0], Text: name}
		default:
			return fmt.Errorf("unknown key %q", name)
		}
		t.emulator.SendKey(key)
	}
	return nil
}

// Type sends text as if it was typed.
func (t *Terminal) Type(text string) { t.emulator.SendText(text) }

// Paste sends text as the terminal does when the person pastes it.
func (t *Terminal) Paste(text string) { t.emulator.Paste(text) }

// Resize changes the size of the terminal.
func (t *Terminal) Resize(width, height int) error {
	t.emulator.Resize(width, height)
	return pty.Setsize(t.pty, size(width, height))
}

// Text returns what the screen shows, without colors.
func (t *Terminal) Text() string { return t.emulator.String() }

// Styled returns what the screen shows, with colors as escape sequences.
func (t *Terminal) Styled() string { return t.emulator.Render() }

// AltScreen reports whether the program is using the whole screen.
func (t *Terminal) AltScreen() bool { return t.emulator.IsAltScreen() }

// Settle waits until the program stops printing and returns the screen. It
// fails when the program is still printing after limit.
func (t *Terminal) Settle(limit time.Duration) (string, error) {
	start := time.Now()
	for time.Since(start) < limit {
		if last := max(t.printed.Load(), start.UnixNano()); time.Since(time.Unix(0, last)) >= Quiet {
			return t.Text(), nil
		}
		time.Sleep(Quiet / 10)
	}
	return t.Text(), fmt.Errorf("still printing after %s", limit)
}

// Wait waits until the screen shows text.
func (t *Terminal) Wait(text string, limit time.Duration) error {
	return t.Until("show "+fmt.Sprintf("%q", text), limit, func(s string) bool { return strings.Contains(s, text) })
}

// Until waits until ok accepts the screen. The error has what was expected
// and the last screen.
func (t *Terminal) Until(what string, limit time.Duration, ok func(screen string) bool) error {
	for deadline := time.Now().Add(limit); ; time.Sleep(5 * time.Millisecond) {
		ended := t.Exited()
		screen := t.Text()
		switch {
		case ok(screen):
			return nil
		case ended:
			return fmt.Errorf("the program ended (%v) and did not %s:\n%s", t.err, what, screen)
		case time.Now().After(deadline):
			return fmt.Errorf("did not %s in %s:\n%s", what, limit, screen)
		}
	}
}

// Exited reports whether the program ended.
func (t *Terminal) Exited() bool {
	select {
	case <-t.exited:
		return true
	default:
		return false
	}
}

// WaitExit waits for the program to end and returns its error.
func (t *Terminal) WaitExit(limit time.Duration) error {
	select {
	case <-t.exited:
		return t.err
	case <-time.After(limit):
		return fmt.Errorf("still running after %s:\n%s", limit, t.Text())
	}
}

// Signal sends a signal to the program.
func (t *Terminal) Signal(s syscall.Signal) error { return t.cmd.Process.Signal(s) }

// Close kills the program if it is still running and frees the terminal.
func (t *Terminal) Close() {
	if !t.Exited() {
		t.cmd.Process.Kill()
	}
	t.pty.Close()
	t.emulator.Close()
	<-t.exited
}
