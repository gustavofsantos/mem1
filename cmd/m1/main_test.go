package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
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
	doc := m.ok("See [["+id+"]]", "add", "--importance", "high")

	contains(t, m.ok("", "show", id), "id: "+id, "revision: 1", "author: claude-code", "importance: normal", "Keep `this` $HOME", "\n\nsecond")
	contains(t, m.ok("", "show", "[["+doc+"]]"), "REFERENCES\n"+id+" · Keep")
	contains(t, m.ok("", "find", "#"), "#docs 1", "#docs/retry 1")
	contains(t, m.ok("", "find", "second"), "RESULTS\n"+id+" · Keep", "[more]")
	m.ok("Changed", "edit", id)
	contains(t, m.ok("", "find"), "LATEST\n"+id+" · Changed", doc+" · high · See")

	m.ok("", "delete", id)
	contains(t, m.ok("", "show", doc), id+" · deleted · Changed")
	m.ok("", "delete", doc)
	contains(t, m.ok("", "find"), "Nothing here yet")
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
	m.ok("Freeze: no changes", "edit", id)
	contains(t, m.ok("", "show", id), "importance: critical", "until: 9000-01-15", "Freeze: no changes")
	m.ok("", "edit", "--importance", "normal", id, "--until", "none", "--rrule", "FREQ=WEEKLY;BYDAY=FR")
	out = m.ok("", "show", id)
	contains(t, out, "revision: 3", "importance: normal", "from: 2020-01-01", "rrule: FREQ=WEEKLY;BYDAY=FR", "Freeze: no changes")
	if strings.Contains(out, "until:") {
		t.Errorf("until is still there:\n%s", out)
	}

	m.fails("normal, high or critical", "x", "add", "--importance", "urgent")
	m.fails("not \"soon\"", "x", "add", "--from", "soon")
	m.fails("FREQ=MONTHLY;BYMONTHDAY=12", "x", "add", "--rrule", "monthly")
	m.fails("m1 guide add", "x", "add", "--priority", "1")
	m.fails("<<'EOF'", "", "edit", id)
}

func TestErrorsTeach(t *testing.T) {
	m := setup(t)
	m.fails("m1 add <<'EOF'", "", "add", "some text")
	m.fails("m1 edit k3f9x2 <<'EOF'", "", "edit", "k3f9x2", "some text")
	m.fails("fact is missing", "", "add")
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
	for _, name := range []string{"find", "show", "add", "edit", "delete"} {
		page := pages.ok("", "guide", name)
		contains(t, page, "m1 "+name+" - ")
		if pages.ok("", name, "--help") != page {
			t.Errorf("m1 %s --help is not its page of the guide", name)
		}
	}
	contains(t, pages.ok("", "guide", "add"), "m1 add --importance high <<'EOF'")
	contains(t, pages.ok("", "guide", "dates"), "--rrule")
	if _, err := os.Stat(filepath.Join(pages.dir, "mem1.sock")); err == nil {
		t.Error("a page of the guide started the daemon")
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
	if err := os.WriteFile(filepath.Join(m.dir, "mem1.db"), bytes.Repeat([]byte("not a database"), 100), 0o600); err != nil {
		t.Fatal(err)
	}
	m.fails("the daemon did not start", "", "find")
}
