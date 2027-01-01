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

// The test binary stands in for mem1, so these tests cover the real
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
		m.t.Fatalf("mem1 %v: %v\n%s", args, err, out)
	}
	return out
}

func (m mem1) fails(want, stdin string, args ...string) {
	m.t.Helper()
	out, err := m.exec(stdin, args...)
	if err == nil || !strings.Contains(out, want) {
		m.t.Errorf("mem1 %v: error %v, want output with %q, got:\n%s", args, err, want, out)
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
	id := m.ok("Keep `this` $HOME\n---\nsecond", "add")
	doc := m.ok("See ![["+id+"]] #docs/retry", "add")
	m.ok("third", "reply", id)

	contains(t, m.ok("", "show", id), "Keep `this` $HOME", "3/3", "claude-code")
	contains(t, m.ok("", "show", "![["+doc+"]]"), "> second")
	contains(t, m.ok("", "find", "#"), "#docs 1", "#docs/retry 1")
	contains(t, m.ok("", "find", "second"), id)
	m.ok("Changed", "edit", id)
	contains(t, m.ok("", "find"), "Changed", "3 posts")

	m.fails("quoted by "+doc, "", "delete", id)
	m.ok("", "delete", doc)
	m.ok("", "delete", id)
	contains(t, m.ok("", "find"), "Nothing here yet")
}

func TestErrorsTeach(t *testing.T) {
	m := setup(t)
	m.fails("mem1 add <<'EOF'", "", "add", "some text")
	m.fails("mem1 reply k3f9x2 <<'EOF'", "", "reply", "k3f9x2", "some text")
	m.fails("empty", "", "add")
	m.fails("has 281 characters", strings.Repeat("x", 281), "add")
	m.fails("mem1 find", "", "show", "zzzzzz")
	m.fails("mem1 guide", "", "list")
	m.fails("no options", "", "find", "--tag", "x")
}

func TestGuideForAgents(t *testing.T) {
	m := setup(t)
	guide := m.ok("", "guide")
	if !strings.HasPrefix(guide, "---\nname: mem1\ndescription: ") {
		t.Errorf("not a skill file:\n%s", guide)
	}
	if m.ok("") != guide || m.ok("", "--help") != guide {
		t.Error("mem1 and mem1 --help do not print the guide")
	}
	if _, err := os.Stat(filepath.Join(m.dir, "mem1.db")); err == nil {
		t.Error("reading the guide started the daemon")
	}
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
	if got := m.ok("", "find", "#"); got != "#race 12" {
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
