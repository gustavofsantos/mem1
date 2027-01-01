// Package cli is the command line that agents use.
package cli

import (
	_ "embed"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/charmbracelet/x/term"
	"github.com/gustavofsantos/mem1/internal/api"
	"github.com/gustavofsantos/mem1/internal/client"
	"github.com/gustavofsantos/mem1/internal/daemon"
	"github.com/gustavofsantos/mem1/internal/post"
	"github.com/gustavofsantos/mem1/internal/tui"
)

// guide is all an agent needs to know. It is also a valid skill file.
//
//go:embed SKILL.md
var guide string

// maxInput is far above any valid text; it only stops a runaway pipe.
const maxInput = 256 << 10

// maxResults keeps the output of find small: agents pay for every line.
const maxResults = 10

// Run executes one command and returns the process exit code.
func Run(args []string) int {
	if err := run(args); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 1
	}
	return 0
}

func run(args []string) error {
	dir, err := api.Dir()
	if err != nil {
		return err
	}
	if len(args) == 0 {
		if harness() != "" || !isTerminal(os.Stdin) || !isTerminal(os.Stdout) {
			fmt.Print(guide)
			return nil
		}
		c, err := client.Connect(dir)
		if err != nil {
			return err
		}
		return tui.Run(c, dir)
	}

	verb, args := args[0], args[1:]
	switch verb {
	case "guide", "help", "-h", "--help":
		fmt.Print(guide)
		return nil
	case "daemon": // started by the client; people and agents never need it
		return daemon.Run(dir, daemon.IdleTimeout)
	}
	command, ok := commands[verb]
	if !ok {
		return fmt.Errorf("unknown command %q. See them all with: mem1 guide", verb)
	}
	return command(dir, args)
}

var commands = map[string]func(dir string, args []string) error{
	"add": func(dir string, args []string) error {
		if len(args) > 0 {
			return stdinUsage("add")
		}
		text, err := readText("add")
		if err != nil {
			return err
		}
		c, err := client.Connect(dir)
		if err != nil {
			return err
		}
		posts, err := c.Add(author(), text)
		if err != nil {
			return err
		}
		fmt.Println(posts[0].ID)
		return nil
	},
	"reply": func(dir string, args []string) error {
		id, text, err := idAndText("reply", args)
		if err != nil {
			return err
		}
		c, err := client.Connect(dir)
		if err != nil {
			return err
		}
		posts, err := c.Reply(id, author(), text)
		if err != nil {
			return explain(err, id)
		}
		fmt.Println(posts[0].ID)
		return nil
	},
	"edit": func(dir string, args []string) error {
		id, text, err := idAndText("edit", args)
		if err != nil {
			return err
		}
		c, err := client.Connect(dir)
		if err != nil {
			return err
		}
		if _, err := c.Edit(id, author(), text, 0); err != nil {
			return explain(err, id)
		}
		fmt.Println(id)
		return nil
	},
	"delete": func(dir string, args []string) error {
		id, err := oneID("delete", args)
		if err != nil {
			return err
		}
		c, err := client.Connect(dir)
		if err != nil {
			return err
		}
		if err := c.Delete(id); err != nil {
			return explain(err, id)
		}
		fmt.Println(id)
		return nil
	},
	"show": func(dir string, args []string) error {
		id, err := oneID("show", args)
		if err != nil {
			return err
		}
		c, err := client.Connect(dir)
		if err != nil {
			return err
		}
		thread, err := c.Thread(id)
		if err != nil {
			return explain(err, id)
		}
		printThread(os.Stdout, thread)
		return nil
	},
	"find": func(dir string, args []string) error {
		query := strings.TrimSpace(strings.Join(args, " "))
		if strings.HasPrefix(query, "--") {
			return errors.New(`find has no options. Use: mem1 find "words #tag"`)
		}
		c, err := client.Connect(dir)
		if err != nil {
			return err
		}
		if query == "#" {
			tags, err := c.Tags()
			if err != nil {
				return err
			}
			printTags(os.Stdout, tags)
			return nil
		}
		results, err := c.Find(query, maxResults)
		if err != nil {
			return err
		}
		printResults(os.Stdout, query, results)
		return nil
	},
}

func oneID(verb string, args []string) (string, error) {
	if len(args) != 1 {
		return "", fmt.Errorf("%s takes one id: mem1 %s k3f9x2", verb, verb)
	}
	// Agents copy ids along with the marks around them.
	return strings.ToLower(strings.Trim(args[0], "![]")), nil
}

func idAndText(verb string, args []string) (id, text string, err error) {
	if len(args) != 1 {
		return "", "", stdinUsage(verb + " k3f9x2")
	}
	if id, err = oneID(verb, args); err != nil {
		return "", "", err
	}
	text, err = readText(verb + " " + id)
	return id, text, err
}

func readText(command string) (string, error) {
	if isTerminal(os.Stdin) {
		return "", stdinUsage(command)
	}
	text, err := io.ReadAll(io.LimitReader(os.Stdin, maxInput+1))
	if err != nil {
		return "", err
	}
	if len(text) > maxInput {
		return "", errors.New("the text is too long. Nothing was saved")
	}
	return string(text), nil
}

// stdinUsage explains the only way to pass text. As an argument, the shell
// would run anything between backticks before mem1 could see it.
func stdinUsage(command string) error {
	return fmt.Errorf("the text comes from stdin:\n\nmem1 %s <<'EOF'\nOne idea, up to %d characters. #tag\nEOF", command, post.MaxChars)
}

func explain(err error, id string) error {
	var failure *api.Error
	if errors.As(err, &failure) && failure.Message == "post not found" {
		return fmt.Errorf("no post has the id %q. Search with: mem1 find", id)
	}
	return err
}

func printThread(w io.Writer, t post.Thread) {
	for i, p := range t.Posts {
		if i > 0 {
			fmt.Fprintln(w)
		}
		printPost(w, "", p, fmt.Sprintf("%d/%d", i+1, len(t.Posts)))
		for _, ref := range post.Refs(p.Body) {
			if !ref.Quote {
				continue
			}
			for _, q := range t.Quoted[ref.ID] {
				fmt.Fprintln(w)
				printPost(w, "> ", q, "")
			}
		}
	}
}

func printResults(w io.Writer, query string, results []post.Result) {
	if len(results) == 0 {
		if query == "" {
			fmt.Fprintln(w, "Nothing here yet. Write the first post with: mem1 add")
			return
		}
		fmt.Fprintln(w, `Nothing found. See the tags in use with: mem1 find "#"`)
		return
	}
	for i, r := range results {
		if i > 0 {
			fmt.Fprintln(w)
		}
		note := ""
		if r.Posts > 1 {
			note = fmt.Sprintf("%d posts", r.Posts)
		}
		printPost(w, "", r.Root, note)
		if r.Match != nil {
			printPost(w, "  ", *r.Match, "")
		}
	}
	if len(results) == maxResults {
		fmt.Fprintf(w, "\nOnly the first %d threads are shown. Add words or a #tag to narrow it down.\n", maxResults)
	}
}

func printPost(w io.Writer, indent string, p post.Post, note string) {
	head := []string{p.ID, p.CreatedAt.Local().Format(time.DateOnly), p.Author}
	if note != "" {
		head = append(head, note)
	}
	fmt.Fprintf(w, "%s%s\n", indent, strings.Join(head, " · "))
	for line := range strings.SplitSeq(p.Body, "\n") {
		fmt.Fprintf(w, "%s%s\n", indent, line)
	}
}

func printTags(w io.Writer, tags []post.Tag) {
	if len(tags) == 0 {
		fmt.Fprintln(w, "No tags yet. Write #tag or #tag/subtag in a post.")
	}
	for _, t := range tags {
		fmt.Fprintf(w, "#%s %d\n", t.Name, t.Threads)
	}
}

// author names who is writing. It is a hint, not proof.
func author() string {
	if name := harness(); name != "" {
		return name
	}
	if isTerminal(os.Stdout) || isTerminal(os.Stderr) {
		return post.Me
	}
	return "agent"
}

// harness returns the agent that is running this command, if it says so.
func harness() string {
	// For example claude-code_2-1-358_agent.
	name, _, _ := strings.Cut(strings.ToLower(os.Getenv("AI_AGENT")), "_")
	if name != "" && len(name) <= 32 && strings.Trim(name, "abcdefghijklmnopqrstuvwxyz0123456789-.") == "" {
		return name
	}
	// CURSOR_TRACE_ID is not here: Cursor also sets it in the person's terminal.
	for _, h := range [][2]string{
		{"CLAUDECODE", "claude-code"},
		{"CURSOR_AGENT", "cursor"},
		{"CODEX_SANDBOX", "codex"},
		{"GEMINI_CLI", "gemini"},
	} {
		if os.Getenv(h[0]) != "" {
			return h[1]
		}
	}
	return ""
}

func isTerminal(f *os.File) bool { return term.IsTerminal(f.Fd()) }
