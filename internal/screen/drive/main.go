//go:build !windows

// drive uses an interactive program from a script, one action per line:
//
//	press down enter ctrl+z   keys, by name
//	type some text            as if it was typed
//	paste some text           as the terminal pastes; \n is a line break
//	resize 40 10              columns and rows
//	wait some text            until the screen shows it
//	show                      print the screen
//	run m1 add < file         a shell command, outside the terminal
//
// Example, on throwaway data:
//
//	go build -o /tmp/m1 ./cmd/m1
//	printf 'press f\ntype #\nshow\n' | MEM1_DIR=$(mktemp -d) go run ./internal/screen/drive /tmp/m1
package main

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/gustavofsantos/mem1/internal/screen"
)

const limit = 10 * time.Second

// agents are the variables that tell m1 that an agent is running it.
var agents = map[string]bool{"AI_AGENT": true, "CLAUDECODE": true, "CURSOR_AGENT": true, "CODEX_SANDBOX": true, "GEMINI_CLI": true}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("say which program to run: drive <program> [arguments] < script")
	}
	cmd := exec.Command(args[0], args[1:]...)
	// m1 prints the guide, not the interface, when an agent runs it.
	for _, v := range os.Environ() {
		if name, _, _ := strings.Cut(v, "="); !agents[name] {
			cmd.Env = append(cmd.Env, v)
		}
	}
	t, err := screen.Start(cmd, 80, 24)
	if err != nil {
		return err
	}
	defer t.Close()
	if _, err := t.Settle(limit); err != nil {
		return err
	}
	lines := bufio.NewScanner(os.Stdin)
	for n := 1; lines.Scan(); n++ {
		verb, rest, _ := strings.Cut(lines.Text(), " ")
		if err := act(t, verb, rest); err != nil {
			return fmt.Errorf("line %d: %w", n, err)
		}
	}
	return lines.Err()
}

func act(t *screen.Terminal, verb, rest string) error {
	switch verb {
	case "", "#":
		return nil
	case "press":
		if err := t.Press(strings.Fields(rest)...); err != nil {
			return err
		}
	case "type":
		t.Type(rest)
	case "paste":
		t.Paste(strings.ReplaceAll(rest, `\n`, "\n"))
	case "resize":
		var width, height int
		if _, err := fmt.Sscan(rest, &width, &height); err != nil || width < 1 || height < 1 {
			return fmt.Errorf("resize takes columns and rows, such as: resize 40 10")
		}
		if err := t.Resize(width, height); err != nil {
			return err
		}
	case "run":
		out, err := exec.Command("sh", "-c", rest).CombinedOutput()
		os.Stdout.Write(out)
		if err != nil {
			return err
		}
	case "wait":
		return t.Wait(rest, limit)
	case "show":
		text, err := t.Settle(limit)
		if t.Exited() {
			text += "\n(the program ended)"
		}
		fmt.Println(text + "\n" + strings.Repeat("═", 20))
		return err
	default:
		return fmt.Errorf("unknown action %q; use press, type, paste, resize, wait, show or run", verb)
	}
	_, err := t.Settle(limit)
	return err
}
