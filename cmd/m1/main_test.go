package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gustavofsantos/mem1/internal/cli"
	"github.com/gustavofsantos/mem1/internal/client"
)

// The test binary stands in for m1, so these tests cover the real
// processes: the command, the daemon it starts and the socket between them.
func TestMain(m *testing.M) {
	if os.Getenv("MEM1_TEST_MAIN") != "" {
		os.Exit(cli.Run(os.Args[1:]))
	}
	// A client in a test can start the daemon too. Without this it would run
	// all the tests again, each of them doing the same.
	os.Setenv("MEM1_TEST_MAIN", "1")
	os.Exit(m.Run())
}

type mem1 struct {
	t   *testing.T
	dir string
	env []string
}

func setup(t *testing.T, env ...string) mem1 {
	// Not t.TempDir: its path can pass the limit for a socket.
	dir, err := os.MkdirTemp("", "mem1")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		shutdown(dir)
		os.RemoveAll(dir)
	})
	return mem1{t, dir, env}
}

func shutdown(dir string) {
	client.New(dir).Shutdown()
	for range 200 {
		if _, err := os.Stat(filepath.Join(dir, "mem1.sock")); err != nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (m mem1) exec(stdin string, args ...string) (string, error) {
	cmd := exec.Command(os.Args[0], args...)
	cmd.Env = append([]string{"MEM1_TEST_MAIN=1", "MEM1_DIR=" + m.dir, "PATH=" + os.Getenv("PATH")}, m.env...)
	cmd.Stdin = strings.NewReader(stdin)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	return strings.TrimSpace(out.String()), err
}

func (m mem1) ok(stdin string, args ...string) string {
	m.t.Helper()
	out, err := m.exec(stdin, args...)
	if err != nil {
		m.t.Fatalf("m1 %v: %v\n%s", args, err, out)
	}
	return out
}

func (m mem1) fails(want, stdin string, args ...string) {
	m.t.Helper()
	out, err := m.exec(stdin, args...)
	if err == nil || !strings.Contains(out, want) {
		m.t.Errorf("m1 %v: error %v, want output with %q, got:\n%s", args, err, want, out)
	}
}

func contains(t *testing.T, out string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(out, w) {
			t.Errorf("missing %q in:\n%s", w, out)
		}
	}
}

func TestCommands(t *testing.T) {
	m := setup(t, "AI_AGENT=claude-code_2-1_agent")
	id := m.ok("Keep `this` $HOME #docs/retry\n\nsecond", "add")
	doc := m.ok("See [[zzzzzz]]", "add", "--importance", "high", "--ref", id)

	contains(t, m.ok("", "show", id), "id: "+id, "revision: 1", "author: claude-code", "importance: normal", "Keep `this` $HOME", "\n\nsecond")
	contains(t, m.ok("", "show", "("+doc+")"), "REFERENCES\n"+id+" · Keep")
	contains(t, m.ok("", "find", "#"), "#docs 1", "#docs/retry 1")
	contains(t, m.ok("", "find", "second"), "RESULTS\n"+id+" · Keep", "[more]")
	m.ok("Changed", "edit", "set", id, "--text", "--revision", "1")
	contains(t, m.ok("", "find"), "LATEST\n"+id+" · Changed", doc+" · high · See [[zzzzzz]]")

	m.ok("", "delete", id)
	contains(t, m.ok("", "show", doc), id+" · deleted · Changed")
	m.ok("", "delete", doc)
	contains(t, m.ok("", "find"), "Nothing here yet")
}

func TestStats(t *testing.T) {
	m := setup(t, "AI_AGENT=claude-code_2-1_agent")
	a, b := m.ok("Retry has a cap #retry", "add"), m.ok("Freeze today", "add", "--importance", "critical")
	m.ok("", "find", "retry")
	m.ok("", "find", "#retry")
	m.ok("", "find", "freeze") // critical, but it was searched for
	m.ok("", "find", "private")
	m.ok("", "find")
	m.ok("", "find", "#")
	m.ok("", "show", a)
	if out := m.ok("", "feedback", "("+a+")", "helped"); out != a {
		t.Errorf("feedback printed %q", out)
	}
	m.ok("", "feedback", b, "unhelpful")
	contains(t, m.ok("", "stats"), "searches by agents: 4\n  found nothing: 1 (25%)\nmemories: 2\n  found: 2 (100%)\n  read: 1 (50%)\n  helped: 1 (50%)\n  unhelpful: 1 (50%)",
		"HELPED MOST\n"+a+" · helped 1 · unhelpful 0 · read 1 · found 2 · Retry has a cap", "UNHELPFUL\n"+b, "no agent uses are listed here")

	m.ok("", "delete", b)
	m.fails("the memory "+b+" was deleted", "", "feedback", b, "helped")
	m.fails(`no memory has the id "zzzzzz"`, "", "feedback", "zzzzzz", "helped")
	m.fails("is not an id", "", "feedback", "it", "helped")
	m.fails("stats takes nothing else", "", "stats", a)
	contains(t, m.ok("", "stats"), "memories: 1\n", "helped 1 ·")

	shutdown(m.dir)
	db, err := os.ReadFile(filepath.Join(m.dir, "mem1.db"))
	if err != nil || bytes.Contains(db, []byte("private")) {
		t.Errorf("the database has the text of a search, or cannot be read: %v", err)
	}
}

func TestFeedback(t *testing.T) {
	m := setup(t, "AI_AGENT=claude-code_2-1_agent")
	id := m.ok("Deploys are on Monday", "add")
	m.ok("", "feedback", id, "wrong", "--reason", "private: the  calendar\nsays Tuesday")
	m.ok("", "feedback", "--reason=it moved", id, "outdated")
	contains(t, m.ok("", "find", "deploys"), id+" · disputed: outdated · Deploys")
	contains(t, m.ok("", "show", id), "by claude-code: it moved\ndisputed: wrong, ", "by claude-code: private: the calendar says Tuesday\n\nDeploys")
	contains(t, m.ok("", "stats"), "DISPUTED\n"+id+" · disputed: outdated")
	m.ok("Deploys are on Tuesday", "edit", "set", id, "--revision", "1", "--text")
	if out := m.ok("", "find", "deploys"); strings.Contains(out, "disputed") {
		t.Errorf("still disputed after it was corrected:\n%s", out)
	}

	m.fails("m1 feedback k3f9x2 helped", "", "feedback", id)
	m.fails("m1 feedback k3f9x2 helped", "", "feedback", id, "wrong", "because")
	m.fails("helped, unhelpful, outdated or wrong, not \"bad\"", "", "feedback", id, "bad")
	m.fails("wrong needs what you observed: --reason", "", "feedback", id, "wrong", "--reason", " ")
	m.fails("only for outdated and wrong", "", "feedback", id, "helped", "--reason", "x")
	m.fails("the limit is 280", "", "feedback", id, "wrong", "--reason", strings.Repeat("x", 281))
	m.fails("control character U+001B", "", "feedback", id, "wrong", "--reason", "\x1b[31m")
	m.fails("not valid UTF-8", "", "feedback", id, "wrong", "--reason", "\xff")
	m.fails("The only option of feedback is --reason", "", "feedback", id, "wrong", "--text")
	if log, err := os.ReadFile(filepath.Join(m.dir, "daemon.log")); err != nil || strings.Contains(string(log), "private") {
		t.Errorf("the log has the reason: %v\n%s", err, log)
	}
}

func TestOptions(t *testing.T) {
	m := setup(t)
	id := m.ok("Code freeze: no deploys", "add", "--importance=critical", "--from", "2020-01-01", "--until", "9000-01-15")
	other := m.ok("Retry has a cap", "add")

	// A critical memory is on top of any search, once.
	line := "CRITICAL\n" + id + " · until 9000-01-15 · Code freeze"
	out := m.ok("", "find", "retry")
	contains(t, out, line, "RESULTS\n"+other)
	contains(t, m.ok("", "find", "nothing like it"), line, "Nothing found")
	contains(t, m.ok("", "find", "#"), line)
	contains(t, m.ok("", "guide"), line)
	if out := m.ok("", "find", "freeze"); strings.Count(out, id) != 1 {
		t.Errorf("printed twice:\n%s", out)
	}

	// An edit keeps what it does not mention.
	m.ok("Freeze: no changes", "edit", "set", "--text", "--revision=1", id)
	contains(t, m.ok("", "show", id), "importance: critical", "until: 9000-01-15", "Freeze: no changes")
	m.ok("not read", "edit", "set", "--importance", "normal", id, "--until", "none", "--rrule", "FREQ=WEEKLY;BYDAY=FR")
	out = m.ok("", "show", id)
	contains(t, out, "revision: 3", "importance: normal", "from: 2020-01-01", "rrule: FREQ=WEEKLY;BYDAY=FR", "Freeze: no changes")
	if strings.Contains(out, "until:") {
		t.Errorf("until is still there:\n%s", out)
	}

	m.fails("normal, high or critical", "x", "add", "--importance", "urgent")
	m.fails("not \"soon\"", "x", "add", "--from", "soon")
	m.fails("FREQ=MONTHLY;BYMONTHDAY=12", "x", "add", "--rrule", "monthly")
	m.fails("m1 guide add", "x", "add", "--priority", "1")
	m.fails("stdin is empty", "", "edit", "set", id, "--text", "--revision", "3")
	m.fails("--revision N", "x", "edit", "set", id, "--text")
	m.fails("is now at revision 3", "x", "edit", "set", id, "--text", "--revision", "2")
	m.fails("the number that m1 show prints", "x", "edit", "set", id, "--text", "--revision", "N")
}

func TestReferences(t *testing.T) {
	m := setup(t)
	a, b := m.ok("fact a", "add"), m.ok("fact b", "add")
	id := m.ok("x", "add", "--ref", a, "--ref="+b)
	refs := func(want ...string) {
		t.Helper()
		out := m.ok("", "show", id)
		_, section, _ := strings.Cut(out, "REFERENCES")
		if strings.Count(section, "fact") != len(want) {
			t.Errorf("want %v:\n%s", want, out)
		}
		contains(t, section, want...)
	}
	refs(a+" · fact a", b+" · fact b")
	m.ok("", "edit", "remove", id, "--ref", a)
	refs(b)
	m.ok("", "edit", "add", "--ref", a, id)
	refs(a, b)
	m.ok("", "edit", "set", id, "--ref", a)
	refs(a)
	m.ok("", "edit", "set", id, "--ref", "none")
	refs()
	m.fails(`no memory has the id "zzzzzz"`, "", "edit", "add", id, "--ref", "zzzzzz")
	m.fails("cannot refer to itself", "", "edit", "set", id, "--ref", id)
	m.fails(`"none" is not an id`, "", "edit", "remove", id, "--ref", "none")
	m.fails(`"none" is not an id`, "", "edit", "set", id, "--ref", "none", "--ref", a)
	m.fails("m1 edit add "+id+" --ref", "", "edit", "add", id)
	m.fails("The only option of edit add is --ref", "", "edit", "add", id, "--text")
	m.fails("no memory has the id", "", "edit", "add", "zzzzzz", "--ref", a)
}

func TestErrorsTeach(t *testing.T) {
	m := setup(t)
	m.fails("m1 add <<'EOF'", "", "add", "some text")
	m.fails("m1 edit set k3f9x2 --revision N --text <<'EOF'", "", "edit", "k3f9x2", "some text")
	m.fails("m1 edit set k3f9x2 --revision N --text <<'EOF'", "text", "edit", "k3f9x2")
	m.fails("m1 edit set k3f9x2 --revision N --text <<'EOF'", "", "edit", "set", "k3f9x2", "--text", "some text")
	m.fails("come after set, add or remove", "", "edit", "k3f9x2", "--importance", "high")
	m.fails("stdin is empty", "", "add")
	m.fails("fact is missing", "\u200b", "add")
	m.fails("the byte 0xFF in the fact, after \"caf\", is not valid UTF-8", "caf\xff", "add")
	m.fails("remove the control character U+001B from the details, after \"red \"", "x\n\nred \x1b[31m", "add")
	m.fails("more than 256 KiB", strings.Repeat("x", 300<<10), "add")
	m.fails("flag needs an argument: -from", "x", "add", "--from")
	m.fails("for flag -from: that is an option, not a value", "x", "add", "--from", "--until", "2027-01-15")
	m.fails("not defined: -priority", "x", "edit", "set", "k3f9x2", "--priority=1")
	m.fails("x. Nothing was saved", "", "add", "-"+strings.Repeat("x", 500))
	m.fails("BYEASTER goes from -80 to 257", "x", "add", "--rrule", "FREQ=YEARLY;BYEASTER=300")
	m.fails("edit takes one id", "", "edit")
	m.fails("edit set takes one id", "x", "edit", "set", "--importance", "high")
	m.fails("nothing to change", "", "edit", "set", "k3f9x2")
	for _, id := range []string{"", ".", "..", "/", "--id", "a/b", "k3f9x2]]x"} {
		m.fails("is not an id", "", "show", id)
		m.fails("is not an id", "", "delete", id)
	}
	m.fails("find has no options", "", "find", "retry", "--from", "2027-01-15")
	m.fails("not valid UTF-8", "", "find", "\xff")
	m.fails("the search has 1001 characters; the limit is 1000", "", "find", strings.Repeat("x", 1001))
	m.ok("", "find", strings.Repeat("#a ", 333))

	id := m.ok("short lived", "add")
	contains(t, m.ok("", "show", " "+id+"."), "short lived")
	m.ok("", "delete", id)
	for _, verb := range []string{"show", "delete"} {
		m.fails("the memory "+id+" was deleted", "", verb, id)
	}
	m.fails("the memory "+id+" was deleted", "", "edit", "set", id, "--from", "none")
	m.fails("the memory "+id+" was deleted", "x", "add", "--ref", id)
	m.fails("the fact has 141 characters", strings.Repeat("x", 141), "add")
	m.fails("m1 find", "", "show", "zzzzzz")
	m.fails("m1 guide", "", "list")
	m.fails("no options", "", "find", "--tag", "x")
}

func TestGuideForAgents(t *testing.T) {
	m := setup(t)
	guide := m.ok("", "guide")
	contains(t, guide, "m1 find", "m1 show", "m1 add", "m1 edit", "m1 delete", "m1 guide add", "m1 guide dates")
	if m.ok("") != guide || m.ok("", "--help") != guide {
		t.Error("m1 and m1 --help do not print the guide")
	}

	// Each command has a page, reached in two ways, that needs no daemon.
	pages := setup(t)
	for _, name := range []string{"find", "show", "add", "edit", "delete", "feedback", "stats"} {
		page := pages.ok("", "guide", name)
		contains(t, page, "m1 "+name+" - ")
		if pages.ok("", name, "--help") != page {
			t.Errorf("m1 %s --help is not its page of the guide", name)
		}
	}
	contains(t, pages.ok("", "guide", "add"), "m1 add --importance high --ref h7k2mx <<'EOF'")
	contains(t, pages.ok("", "guide", "dates"), "--rrule")
	contains(t, pages.ok("", "--version"), "m1 ")
	if _, err := os.Stat(filepath.Join(pages.dir, "mem1.sock")); err == nil {
		t.Error("a page of the guide or the version started the daemon")
	}
	pages.fails("Its pages are find", "", "guide", "tags")
}

func TestManyAgentsStartOneDaemon(t *testing.T) {
	m := setup(t)
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() {
			if out, err := m.exec("at once #race", "add"); err != nil {
				t.Errorf("%v: %s", err, out)
			}
		})
	}
	wg.Wait()
	if got := m.ok("", "find", "#"); got != "TAGS\n#race 12" {
		t.Errorf("tags = %q", got)
	}
}

func TestDaemonSurvivesKillAndLogsNoContent(t *testing.T) {
	m := setup(t)
	id := m.ok("private words", "add")
	shutdown(m.dir)
	// A killed daemon leaves its socket behind.
	if err := os.WriteFile(filepath.Join(m.dir, "mem1.sock"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	contains(t, m.ok("", "show", id), "private words")
	m.exec(strings.Repeat("private", 100), "add")
	log, err := os.ReadFile(filepath.Join(m.dir, "daemon.log"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(log), "private") {
		t.Errorf("the log has content:\n%s", log)
	}
}

func TestLongPath(t *testing.T) {
	m := setup(t)
	m.dir = filepath.Join(m.dir, strings.Repeat("d", 120))
	m.fails("set MEM1_DIR to a shorter one", "", "find")
}

func TestCannotStart(t *testing.T) {
	m := setup(t)
	db := filepath.Join(m.dir, "mem1.db")
	if err := os.WriteFile(db, bytes.Repeat([]byte("not a database"), 100), 0o600); err != nil {
		t.Fatal(err)
	}
	m.fails("the daemon did not start: "+db+" is damaged or is not a database", "", "find")

	// The reason of an earlier failure does not show up in a later one.
	if err := errors.Join(os.Remove(db), os.Mkdir(db, 0o700)); err != nil {
		t.Fatal(err)
	}
	out, _ := m.exec("", "find")
	if !strings.Contains(out, "is a directory") || strings.Contains(out, "damaged") {
		t.Errorf("got:\n%s", out)
	}

	m.dir = filepath.Join(db, "file")
	if err := os.WriteFile(m.dir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	m.fails("m1 keeps the memories in "+m.dir+" and must be able to write there", "", "find")
}

// A daemon that is killed while many write loses nothing that it confirmed,
// and who got no answer is told that the memory may be there.
func TestKilledWhileWriting(t *testing.T) {
	m := setup(t)
	m.ok("first #kill", "add")
	var wg sync.WaitGroup
	var saved, unknown atomic.Int64
	saved.Add(1)
	for range 4 {
		wg.Go(func() {
			for range 15 {
				switch out, err := m.exec("again #kill", "add"); {
				case err == nil:
					saved.Add(1)
				case strings.Contains(out, "may have been saved or not"):
					unknown.Add(1)
				default:
					t.Errorf("%v: %s", err, out)
				}
			}
		})
	}
	started := regexp.MustCompile(`started pid=(\d+)`)
	for range 5 {
		time.Sleep(30 * time.Millisecond)
		log, _ := os.ReadFile(filepath.Join(m.dir, "daemon.log"))
		if all := started.FindAllSubmatch(log, -1); len(all) > 0 {
			pid, _ := strconv.Atoi(string(all[len(all)-1][1]))
			if p, err := os.FindProcess(pid); err == nil {
				p.Kill()
			}
		}
	}
	wg.Wait()
	var found int64
	if _, err := fmt.Sscanf(m.ok("", "find", "#"), "TAGS\n#kill %d", &found); err != nil {
		t.Fatal(err)
	}
	if found < saved.Load() || found > saved.Load()+unknown.Load() {
		t.Errorf("%d memories; %d were confirmed and %d unknown", found, saved.Load(), unknown.Load())
	}
}

// Without the id, an agent would save the same memory again.
func TestOutputFails(t *testing.T) {
	full, err := os.OpenFile("/dev/full", os.O_WRONLY, 0)
	if err != nil {
		t.Skip("this system has no /dev/full")
	}
	defer full.Close()
	m := setup(t)
	for want, args := range map[string][]string{"was saved, but printing the id failed": {"add"}, "could not print the output": {"find"}} {
		cmd := exec.Command(os.Args[0], args...)
		cmd.Env = []string{"MEM1_TEST_MAIN=1", "MEM1_DIR=" + m.dir}
		cmd.Stdin = strings.NewReader("hi")
		var stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = full, &stderr
		if err := cmd.Run(); err == nil || !strings.Contains(stderr.String(), want) {
			t.Errorf("m1 %v: %v\n%s", args, err, stderr.String())
		}
	}
}
