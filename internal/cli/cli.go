// Package cli is the command line that agents use.
package cli

import (
	"embed"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/x/term"
	"github.com/gustavofsantos/mem1/internal/api"
	"github.com/gustavofsantos/mem1/internal/client"
	"github.com/gustavofsantos/mem1/internal/daemon"
	"github.com/gustavofsantos/mem1/internal/memory"
	"github.com/gustavofsantos/mem1/internal/tui"
)

// guide holds the manual. Agents read guide.txt at the start of every
// session, so it only says what there is and points to the other pages.
//
//go:embed guide/*.txt
var guide embed.FS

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
			return printGuide(dir, nil)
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
		return printGuide(dir, args)
	case "daemon": // started by the client; people and agents never need it
		return daemon.Run(dir, daemon.IdleTimeout)
	}
	command, ok := commands[verb]
	if !ok {
		return fmt.Errorf("unknown command %q. See them all with: m1 guide", verb)
	}
	if slices.Contains(args, "--help") || slices.Contains(args, "-h") {
		return printGuide(dir, []string{verb})
	}
	return command(dir, args)
}

var commands = map[string]func(dir string, args []string) error{
	"add": func(dir string, args []string) error {
		change, rest, err := options("add", args)
		if err != nil {
			return err
		}
		if len(rest) > 0 {
			return stdinUsage("add")
		}
		text, err := readText("add")
		if err != nil {
			return err
		}
		setText(&change, text)
		c, err := client.Connect(dir)
		if err != nil {
			return err
		}
		m, err := c.Add(author(), change)
		if err != nil {
			return err
		}
		fmt.Println(m.ID)
		return nil
	},
	"edit": func(dir string, args []string) error {
		change, rest, err := options("edit", args)
		if err != nil {
			return err
		}
		if len(rest) != 1 {
			return stdinUsage("edit k3f9x2")
		}
		id, err := oneID("edit", rest)
		if err != nil {
			return err
		}
		onlyOptions := change != (memory.Change{})
		if !onlyOptions || !isTerminal(os.Stdin) {
			text, err := readText("edit " + id)
			if err != nil {
				return err
			}
			if strings.TrimSpace(text) != "" {
				setText(&change, text)
			} else if !onlyOptions {
				return stdinUsage("edit " + id)
			}
		}
		c, err := client.Connect(dir)
		if err != nil {
			return err
		}
		if _, err := c.Edit(id, author(), change, 0); err != nil {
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
		m, err := c.Get(id)
		if err != nil {
			return explain(err, id)
		}
		printMemory(os.Stdout, m)
		return nil
	},
	"find": func(dir string, args []string) error {
		query := strings.TrimSpace(strings.Join(args, " "))
		if strings.HasPrefix(query, "--") {
			return errors.New(`find has no options. Use: m1 find "words #tag". See: m1 guide find`)
		}
		c, err := client.Connect(dir)
		if err != nil {
			return err
		}
		notices, err := c.Notices()
		if err != nil {
			return err
		}
		out := &printer{w: os.Stdout, today: memory.Today()}
		out.section("CRITICAL", notices.Critical)
		if query == "#" {
			tags, err := c.Tags()
			if err != nil {
				return err
			}
			out.tags(tags)
			return nil
		}
		// One more than shown tells whether there are others.
		found, err := c.Find(query, maxResults+len(notices.Critical)+len(notices.Dates)+1)
		if err != nil {
			return err
		}
		any := len(found) > 0
		title := "RESULTS"
		if query == "" {
			title = "LATEST"
			out.section("DATES", notices.Dates)
		}
		found = slices.DeleteFunc(found, out.printed)
		out.section(title, found[:min(len(found), maxResults)])
		switch {
		case !any && query == "":
			out.note("Nothing here yet. Save the first memory with: m1 add")
		case !any:
			out.note(`Nothing found. See the tags in use with: m1 find "#"`)
		case len(found) > maxResults:
			out.note("There are more. Use fewer words or add a #tag to narrow it down.")
		}
		return nil
	},
}

// printGuide prints one page of the manual. The first one, when none is named,
// ends with what an agent must know today.
func printGuide(dir string, pages []string) error {
	if len(pages) > 0 {
		page, err := guide.ReadFile("guide/" + pages[0] + ".txt")
		if err != nil || len(pages) > 1 {
			return fmt.Errorf("the guide has no page %q. Its pages are find, show, add, edit, delete and dates", strings.Join(pages, " "))
		}
		_, err = os.Stdout.Write(page)
		return err
	}
	page, err := guide.ReadFile("guide/guide.txt")
	if err != nil {
		return err
	}
	os.Stdout.Write(page)
	c, err := client.Connect(dir)
	if err != nil {
		return err
	}
	notices, err := c.Notices()
	if err != nil {
		return err
	}
	out := &printer{w: os.Stdout, today: memory.Today(), started: true}
	out.section("CRITICAL", notices.Critical)
	out.section("DATES", notices.Dates)
	return nil
}

// options reads the options of add and edit, which may come before or after
// the id. An option that is not given stays nil.
func options(verb string, args []string) (change memory.Change, rest []string, err error) {
	flags := flag.NewFlagSet(verb, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.Func("importance", "", func(name string) error {
		level, err := memory.ParseImportance(name)
		change.Importance = &level
		return err
	})
	for name, field := range map[string]**string{"from": &change.From, "until": &change.Until, "rrule": &change.RRule} {
		flags.Func(name, "", func(value string) error {
			if value == "none" {
				value = ""
			}
			*field = &value
			return nil
		})
	}
	for {
		if err := flags.Parse(args); err != nil {
			return change, nil, fmt.Errorf("%w\nThe options of %s are --importance, --from, --until and --rrule. See: m1 guide %s", err, verb, verb)
		}
		if flags.NArg() == 0 {
			return change, rest, nil
		}
		rest, args = append(rest, flags.Arg(0)), flags.Args()[1:]
	}
}

func setText(change *memory.Change, text string) {
	fact, details := memory.Split(text)
	change.Fact, change.Details = &fact, &details
}

func oneID(verb string, args []string) (string, error) {
	if len(args) != 1 {
		return "", fmt.Errorf("%s takes one id: m1 %s k3f9x2", verb, verb)
	}
	// Agents copy ids along with the marks around them.
	return strings.ToLower(strings.Trim(args[0], "![]")), nil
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
// would run anything between backticks before m1 could see it.
func stdinUsage(command string) error {
	return fmt.Errorf("the text comes from stdin:\n\nm1 %s <<'EOF'\nThe fact, in one sentence. #tag\n\nDetails, if needed.\nEOF", command)
}

func explain(err error, id string) error {
	var failure *api.Error
	if errors.As(err, &failure) && failure.Message == "memory not found" {
		return fmt.Errorf("no memory has the id %q. Search with: m1 find", id)
	}
	return err
}

// printMemory writes one field per line, then the text as edit takes it.
func printMemory(w io.Writer, m memory.Full) {
	today := memory.Today()
	for _, f := range [][2]string{
		{"id", m.ID},
		{"revision", fmt.Sprint(m.Revision)},
		{"date", m.RevisedAt.Local().Format(time.DateOnly)},
		{"author", m.Author},
		{"importance", m.Importance.String()},
		{"from", m.From},
		{"until", m.Until},
		{"rrule", m.RRule},
		{"applies", m.Label(today)},
	} {
		if f[1] != "" {
			fmt.Fprintf(w, "%s: %s\n", f[0], f[1])
		}
	}
	fmt.Fprintf(w, "\n%s\n", m.Text())
	(&printer{w: w, today: today, started: true}).section("REFERENCES", m.Refs)
}

// printer writes sections of facts, each memory at most once.
type printer struct {
	w       io.Writer
	today   string
	started bool
	ids     []string
}

func (p *printer) printed(m memory.Memory) bool { return slices.Contains(p.ids, m.ID) }

func (p *printer) section(title string, memories []memory.Memory) {
	if len(memories) == 0 {
		return
	}
	p.note(title)
	for _, m := range memories {
		p.ids = append(p.ids, m.ID)
		line := []string{m.ID}
		if m.Importance > memory.Normal && title != "CRITICAL" {
			line = append(line, m.Importance.String())
		}
		if label := m.Label(p.today); label != "" {
			line = append(line, label)
		}
		if m.Deleted {
			line = append(line, "deleted")
		}
		fact := m.Fact
		if m.Details != "" {
			fact += " [more]"
		}
		fmt.Fprintln(p.w, strings.Join(append(line, fact), " · "))
	}
}

func (p *printer) tags(tags []memory.Tag) {
	if len(tags) == 0 {
		p.note("No tags yet. Write #tag or #tag/subtag in a memory.")
		return
	}
	p.note("TAGS")
	for _, t := range tags {
		fmt.Fprintf(p.w, "#%s %d\n", t.Name, t.Memories)
	}
}

// note writes a line after an empty one, unless it is the first.
func (p *printer) note(text string) {
	if p.started {
		fmt.Fprintln(p.w)
	}
	p.started = true
	fmt.Fprintln(p.w, text)
}

// author names who is writing. It is a hint, not proof.
func author() string {
	if name := harness(); name != "" {
		return name
	}
	if isTerminal(os.Stdout) || isTerminal(os.Stderr) {
		return memory.Me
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
