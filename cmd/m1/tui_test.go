//go:build !windows

package main

import (
	"flag"
	"fmt"
	"math/rand/v2"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gustavofsantos/mem1/internal/client"
	"github.com/gustavofsantos/mem1/internal/memory"
	"github.com/gustavofsantos/mem1/internal/screen"
)

const patience = 10 * time.Second

// ui is the interface running in a terminal.
type ui struct {
	*screen.Terminal
	m mem1
}

// open starts the interface. Its editor replaces the draft with the file
// "next" of the directory, if there is one.
func (m mem1) open(width, height int, env ...string) ui {
	m.t.Helper()
	editor := filepath.Join(m.dir, "editor")
	script := "#!/bin/sh\n[ -f '" + m.dir + "/next' ] && cat '" + m.dir + "/next' > \"$1\"\necho >> '" + m.dir + "/opened'\n"
	if err := os.WriteFile(editor, []byte(script), 0o700); err != nil {
		m.t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0])
	cmd.Env = append([]string{"MEM1_TEST_MAIN=1", "MEM1_DIR=" + m.dir, "PATH=" + os.Getenv("PATH"), "EDITOR=" + editor, "TEA_DEBUG=1"}, env...)
	cmd.Dir = m.dir // where a panic leaves its report
	term, err := screen.Start(cmd, width, height)
	if err != nil {
		m.t.Fatal(err)
	}
	m.t.Cleanup(term.Close)
	u := ui{term, m}
	u.wait("esc")
	return u
}

// enter opens the selected memory, once the list has it: the first screen is
// there before the memories are.
func (u ui) enter() {
	u.m.t.Helper()
	u.wait("enter open")
	u.press("enter")
}

func (u ui) next(text string) {
	u.m.t.Helper()
	if err := os.WriteFile(filepath.Join(u.m.dir, "next"), []byte(text), 0o600); err != nil {
		u.m.t.Fatal(err)
	}
}

func (u ui) press(keys ...string) {
	u.m.t.Helper()
	if err := u.Press(keys...); err != nil {
		u.m.t.Fatal(err)
	}
}

func (u ui) wait(text string) {
	u.m.t.Helper()
	if err := u.Wait(text, patience); err != nil {
		u.m.t.Fatal(err)
	}
}

func (u ui) settle() string {
	u.m.t.Helper()
	text, err := u.Settle(patience)
	if err != nil {
		u.m.t.Fatal(err)
	}
	return text
}

// panics returns the reports that the interface left, if it crashed.
func (m mem1) panics() string {
	files, _ := filepath.Glob(filepath.Join(m.dir, "bubbletea-panic-*.log"))
	var all strings.Builder
	for _, name := range files {
		b, _ := os.ReadFile(name)
		all.Write(b)
	}
	return all.String()
}

// killDaemon ends the daemon with no chance to clean up.
func (m mem1) killDaemon() {
	log, _ := os.ReadFile(filepath.Join(m.dir, "daemon.log"))
	lines := strings.Split(string(log), "pid=")
	var pid int
	fmt.Sscan(lines[len(lines)-1], &pid)
	if p, err := os.FindProcess(pid); err == nil && pid > 0 {
		p.Kill()
	}
	// It is gone once nothing accepts a connection.
	for range 200 {
		conn, err := net.Dial("unix", filepath.Join(m.dir, "mem1.sock"))
		if err != nil {
			return
		}
		conn.Close()
		time.Sleep(5 * time.Millisecond)
	}
	m.t.Fatal("the daemon is still there")
}

func TestInterfaceReachesAllTheText(t *testing.T) {
	m := setup(t)
	var details strings.Builder
	for i := range 60 {
		fmt.Fprintf(&details, "line %d\n", i+1)
	}
	m.ok("A tall memory\n\n"+details.String(), "add")
	u := m.open(80, 24)
	u.enter()
	u.wait("more below")
	for range 60 {
		u.press("down")
	}
	u.wait("line 60")
	if strings.Contains(u.settle(), "more below") {
		t.Error("offers more at the end")
	}
	for range 60 {
		u.press("up")
	}
	u.wait("A tall memory\n\n")

	// Why a draft was refused is below the draft.
	u.next(strings.Repeat("f", 141) + "\n\n" + strings.Repeat("detail\n", 100))
	u.press("esc", "a")
	u.wait("1 over")
	for range 100 {
		u.press("down")
	}
	u.wait("99 over")
}

func TestInterfaceFiltersAndUndoes(t *testing.T) {
	m := setup(t)
	id := strings.TrimSpace(m.ok("Checkout needs Docker #tests", "add"))
	m.ok("Refunds need approval #money", "add", "--ref", id)
	u := m.open(80, 24)
	u.wait("Refunds need")

	u.press("f", "c", "h", "k", "t")
	u.wait("1 of 2")
	u.press("enter", "enter")
	u.wait("Referred to by 1")
	u.press("down", "enter")
	u.wait("Refers to 1")
	u.press("esc", "esc", "esc")
	u.wait("none")

	// A tag opens what has it.
	u.press("f", "#", "enter", "enter")
	u.wait("#money")
	u.press("esc")
	u.wait("none")

	// Deleted rows stay where they are, and come back from the last one.
	u.press("down", "d")
	u.wait("1 deleted, 1 memory refers to it")
	u.press("up", "d")
	u.wait("2 deleted")
	u.press("ctrl+z")
	u.wait("1 deleted")
	u.press("ctrl+z")
	u.wait("Memories:    2")

	// What others write waits.
	m.exec("Something else", "add")
	u.wait("1 new memory   g show")
	if strings.Contains(u.Text(), "Something else") {
		t.Error("the list moved")
	}
	u.press("g")
	u.wait("Something else")
	u.press("?")
	u.wait("Everywhere")
}

func TestInterfaceInATinyTerminal(t *testing.T) {
	m := setup(t)
	m.ok("one thing", "add")
	u := m.open(80, 24)
	u.press("f", "o", "n", "e") // all at once: no key is lost
	u.wait("one thing")
	for height := 7; height > 0; height-- {
		if err := u.Resize(80, height); err != nil {
			t.Fatal(err)
		}
		u.settle()
	}
	u.Resize(80, 24)
	u.wait("one thing")
}

func TestInterfaceOutlivesTheDaemon(t *testing.T) {
	m := setup(t)
	m.ok("one", "add")
	u := m.open(80, 24)
	u.wait("enter open")
	m.killDaemon()
	u.press("enter")
	u.wait("d delete")
	m.killDaemon()
	u.press("d")
	u.wait("ctrl+z undo")
}

func TestInterfaceEditsOneDraftAtATime(t *testing.T) {
	m := setup(t)
	u := m.open(80, 24)
	u.next("written once")
	u.press("a", "a", "a")
	u.wait("written once")
	u.settle()
	if out := m.ok("", "find"); strings.Count(out, "written once") != 1 {
		t.Errorf("saved more than once:\n%s", out)
	}
	u.enter()
	u.wait("d delete")
	u.press("d", "d")
	u.wait("ctrl+z undo")
}

func TestInterfaceWithoutAnEditor(t *testing.T) {
	m := setup(t)
	id := m.ok("one", "add")
	u := m.open(80, 24, "EDITOR=/nowhere/vi")
	u.enter()
	u.wait("e edit")
	u.press("e")
	u.wait("set $EDITOR")
	if left, _ := filepath.Glob(filepath.Join(m.dir, "drafts", "*")); len(left) > 0 {
		t.Errorf("left a draft of %s that nobody saw: %v", id, left)
	}
}

// edit runs m1 edit in a terminal until it ends.
func (m mem1) edit(id string, env ...string) (string, error) {
	m.t.Helper()
	cmd := exec.Command(os.Args[0], "edit", id)
	cmd.Env = append([]string{"MEM1_TEST_MAIN=1", "MEM1_DIR=" + m.dir, "PATH=" + os.Getenv("PATH"), "EDITOR=" + filepath.Join(m.dir, "editor")}, env...)
	term, err := screen.Start(cmd, 100, 30)
	if err != nil {
		m.t.Fatal(err)
	}
	defer term.Close()
	err = term.WaitExit(patience)
	return term.Text(), err
}

func TestEditInTheEditor(t *testing.T) {
	m := setup(t)
	ref := m.ok("other", "add")
	id := m.ok("one", "add", "--ref", ref)
	editor := func(script string) {
		if err := os.WriteFile(filepath.Join(m.dir, "editor"), []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	drafts := func() int {
		left, _ := filepath.Glob(filepath.Join(m.dir, "drafts", "*"))
		return len(left)
	}
	edit := func(ok bool, want string) {
		t.Helper()
		out, err := m.edit(id)
		if (err == nil) != ok {
			t.Errorf("%v\n%s", err, out)
		}
		contains(t, out, want)
	}

	editor("true")
	edit(true, id)
	contains(t, m.ok("", "show", id), "revision: 1")

	editor(`sed 's/^one/two/; s/^Importance:.*/Importance: high/; s/^Refs: ` + ref + `$/Refs:/' "$1" > "$1.new"; cat "$1.new" > "$1"; rm "$1.new"`)
	edit(true, id)
	out := m.ok("", "show", id)
	contains(t, out, "revision: 2", "importance: high", "two")
	if strings.Contains(out, "REFERENCES") || drafts() != 0 {
		t.Errorf("%d drafts left:\n%s", drafts(), out)
	}

	// What breaks a rule stays, and opens again.
	editor(`sed 's/^Refs:.*/Refs: zzzzzz/' "$1" > "$1.new"; cat "$1.new" > "$1"; rm "$1.new"`)
	edit(false, "opens again with: m1 edit "+id)
	editor("false")
	edit(false, "opens again")
	editor(`sed 's/^Refs: zzzzzz/Refs: ` + ref + `/' "$1" > "$1.new"; cat "$1.new" > "$1"; rm "$1.new"`)
	edit(true, id)
	contains(t, m.ok("", "show", id), "revision: 3", ref+" · other")

	// An agent cannot write while the editor is open.
	editor(`AI_AGENT=x '` + os.Args[0] + `' edit set ` + id + ` --importance normal 2> '` + m.dir + `/refused'; AI_AGENT=x '` + os.Args[0] + `' delete ` + id + ` 2>> '` + m.dir + `/refused'`)
	edit(true, id)
	refused, _ := os.ReadFile(filepath.Join(m.dir, "refused"))
	if n := strings.Count(string(refused), "a person is editing the memory "+id); n != 2 {
		t.Errorf("refused %d of 2 changes:\n%s", n, refused)
	}
	contains(t, m.ok("", "show", id), "revision: 3")

	// The person can, from another terminal.
	editor(`sed 's/^two/mine/' "$1" > "$1.new"; cat "$1.new" > "$1"; rm "$1.new"; '` + os.Args[0] + `' edit set ` + id + ` --importance normal`)
	edit(false, "changed while you were editing")
	contains(t, m.ok("", "show", id), "revision: 4", "two")
	editor(`touch "$1"`)
	edit(true, id)
	contains(t, m.ok("", "show", id), "revision: 5", "mine")

	out, err := m.edit(id, "EDITOR=/nowhere/vi")
	if err == nil || drafts() != 0 {
		t.Errorf("%v, %d drafts", err, drafts())
	}
	contains(t, out, "Set $EDITOR")
	if out, err := m.edit(id, "AI_AGENT=x"); err == nil || !strings.Contains(out, "m1 edit set "+id+" --revision N --text") {
		t.Errorf("an agent got an editor: %v\n%s", err, out)
	}
}

func TestInterfaceKeepsAgentsOut(t *testing.T) {
	m := setup(t, "AI_AGENT=x")
	id := m.ok("one", "add")
	u := m.open(80, 24)
	// This editor stays open until there is a file.
	script := "#!/bin/sh\ntouch '" + m.dir + "/editing'\nwhile [ ! -f '" + m.dir + "/close' ]; do sleep 0.02; done\n"
	if err := os.WriteFile(filepath.Join(m.dir, "editor"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	u.enter()
	u.wait("e edit")
	u.press("e")
	until := func(what string, done func() bool) {
		t.Helper()
		for range 500 {
			if done() {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal(what)
	}
	until("the editor did not open", func() bool { _, err := os.Stat(filepath.Join(m.dir, "editing")); return err == nil })
	m.fails("a person is editing", "", "edit", "set", id, "--importance", "high")
	m.ok("another", "add")

	// The lock comes back with the daemon.
	m.killDaemon()
	until("no lock after the daemon ended", func() bool {
		out, err := m.exec("", "edit", "set", id, "--importance", "normal") // changes nothing
		return err != nil && strings.Contains(out, "a person is editing")
	})

	if err := os.WriteFile(filepath.Join(m.dir, "close"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	until("the lock outlived the editor", func() bool { _, err := m.exec("", "edit", "set", id, "--importance", "high"); return err == nil })
}

func TestInterfaceKeepsARefusedUndo(t *testing.T) {
	m := setup(t)
	for i := range memory.MaxCritical {
		m.ok(fmt.Sprintf("critical %d", i), "add", "--importance", "critical")
	}
	u := m.open(80, 24)
	u.enter()
	u.wait("d delete")
	u.press("d")
	u.wait("ctrl+z undo")
	id := m.ok("one more", "add", "--importance", "critical")
	u.press("ctrl+z")
	u.wait("Use high for this one") // the end of a message of many lines
	m.ok("", "delete", id)
	u.press("ctrl+z")
	u.wait("critical 4")
}

var seeds = flag.Int("seeds", 4, "how many random sessions TestInterfaceUnderStress tries")

// TestInterfaceUnderStress uses the interface at random while agents write,
// and checks that the screen stays whole. The same seed presses the same keys.
func TestInterfaceUnderStress(t *testing.T) {
	for seed := range *seeds {
		t.Run(fmt.Sprintf("seed=%d", seed), func(t *testing.T) {
			t.Parallel()
			stress(t, uint64(seed))
		})
	}
}

func stress(t *testing.T, seed uint64) {
	rnd := rand.New(rand.NewPCG(seed, 0))
	m := setup(t)
	c := client.New(m.dir)
	for range 8 {
		m.exec(nastyText(rnd), "add", "--importance", "high") // it may break a rule
	}
	width, height := 80, 24
	u := m.open(width, height)

	var steps []string
	fail := func(format string, args ...any) {
		t.Helper()
		t.Fatalf("%s\nlast steps: %s\nscreen:\n%s\n%s", fmt.Sprintf(format, args...),
			strings.Join(steps[max(0, len(steps)-12):], ", "), u.Text(), m.panics())
	}
	keys := []string{"up", "down", "down", "enter", "enter", "f", "a", "e", "d", "s", "ctrl+z", "#", "x", " ", "backspace", "left", "home", "delete", "tab", "pgdown", "c", "g", "?", "?"}
	for range 120 {
		step := ""
		switch n := rnd.IntN(20); {
		case n < 10:
			burst := make([]string, 1+rnd.IntN(4))
			for i := range burst {
				burst[i] = keys[rnd.IntN(len(keys))]
			}
			u.next(nastyText(rnd) + "\n\nImportance: " + []string{"normal", "high", "critical", "wrong"}[rnd.IntN(4)])
			step = strings.Join(burst, " ")
			u.press(burst...)
		case n < 12:
			step = "esc"
			u.press("esc")
		case n < 14:
			text := nastyText(rnd)
			step = fmt.Sprintf("paste %q", text)
			u.Paste(text)
		case n < 17:
			width, height = 1+rnd.IntN(110), 1+rnd.IntN(35)
			if rnd.IntN(2) == 0 {
				width, height = 80, 24
			}
			step = fmt.Sprintf("resize %d %d", width, height)
			if err := u.Resize(width, height); err != nil {
				t.Fatal(err)
			}
		case n < 19:
			step = "agents write"
			for range 1 + rnd.IntN(5) {
				fact := nastyText(rnd)
				c.Add("agent", memory.Change{Fact: &fact}) // it may break a rule
			}
			if found, err := c.Find("", 50); err == nil && len(found) > 3 {
				c.Delete(found[rnd.IntN(len(found))].ID, "agent")
			}
		default:
			step = "kill the daemon"
			m.killDaemon()
		}
		steps = append(steps, step)
		if _, err := u.Settle(patience); err != nil {
			fail("%v", err)
		}
		if u.Exited() {
			if err := u.WaitExit(patience); err != nil || !strings.Contains(step, "esc") {
				fail("ended: %v", err)
			}
			if u.AltScreen() {
				fail("left the terminal in the alternate screen")
			}
			width, height = 80, 24
			u = m.open(width, height)
			continue
		}
		// The editor takes the screen for a moment.
		problem := ""
		u.Until("be whole", patience, func(text string) bool {
			problem = checkFrame(text, width, height)
			return problem == ""
		})
		if problem != "" {
			fail("%s", problem)
		}
		// What is on screen must match a screen drawn anew. From 80 columns
		// on, more width moves the text and changes nothing else.
		if len(steps)%6 == 0 && width >= 80 {
			// What has no width may or may not be there.
			seen := func(text string) string {
				lines := strings.Split(strings.ReplaceAll(text, "\u200b", ""), "\n")
				for i := range lines {
					lines[i] = strings.TrimRight(lines[i], " ")
				}
				return strings.Join(lines, "\n")
			}
			before := seen(u.settle())
			for last := ""; before != last; { // actions can still be under way
				time.Sleep(5 * screen.Quiet)
				before, last = seen(u.settle()), before
			}
			u.Resize(width+2, height)
			u.Until("move", patience, func(text string) bool { return seen(text) != before })
			u.Resize(width, height)
			if err := u.Until("look the same", patience, func(text string) bool { return seen(text) == before }); err != nil {
				fail("the screen was wrong until it was drawn again; it showed:\n%s\nnow", before)
			}
		}
	}
}

// checkFrame returns what is wrong with the parts that every screen has.
func checkFrame(text string, width, height int) string {
	lines := strings.Split(text, "\n")
	if width < 20 || height < 6 {
		return ""
	}
	switch {
	case len(lines) != height:
		return fmt.Sprintf("%d lines on a screen of %d", len(lines), height)
	case strings.TrimSpace(lines[0]) == "":
		return "no header"
	case !strings.HasPrefix(strings.TrimSpace(lines[1]), "Filter:") && !strings.HasPrefix(strings.TrimSpace(lines[1]), "Tags:") && !strings.HasPrefix(strings.TrimSpace(lines[1]), "Changed by:"):
		return "no second field"
	case strings.TrimSpace(lines[height-1]) == "":
		return "no footer"
	case strings.Contains(text, "http://"):
		return "shows the internals of a request"
	}
	return ""
}

func nastyText(rnd *rand.Rand) string {
	pieces := []string{"word", "#tag", "#docs/retry-política", "#" + strings.Repeat("t", 60), "日本語テキスト", "👨‍👩‍👧‍👦", "🇧🇷", "☂️", "e\u0301\u0301",
		"שלום", "\u200b", "\ttab", "\n\n", "\n", strings.Repeat("x", 90), "`code`", "\"", "*", "(", "https://a.example/" + strings.Repeat("p", 50), "भाषा", "\x1b[31m", "\x07", "한글", "%s", "\u202e"}
	var b strings.Builder
	b.WriteString("a")
	for range 1 + rnd.IntN(12) {
		piece := pieces[rnd.IntN(len(pieces))]
		if strings.ContainsAny(piece, "\x1b\x07") && rnd.IntN(4) > 0 {
			piece = "plain"
		}
		b.WriteString(" " + piece)
	}
	return b.String()
}
