// Package cli is the command line that agents use.
package cli

import (
	"bufio"
	"embed"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"slices"
	"strconv"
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

// stdout is written at the end of Run, which reports when that fails.
var stdout = bufio.NewWriter(os.Stdout)

// Run executes one command and returns the process exit code.
func Run(args []string) int {
	err := run(args)
	// The output comes first, also when it ends in an error.
	if failure := stdout.Flush(); failure != nil && err == nil {
		err = fmt.Errorf("could not print the output: %w", failure)
	}
	if err != nil {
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
		if !person() {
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
	case "--version":
		_, err := fmt.Fprintln(stdout, "m1", version())
		return err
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

// version is the tag of the release, or what Go makes of the commit when there
// is none.
func version() string {
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" {
		return strings.TrimPrefix(info.Main.Version, "v")
	}
	return "unknown"
}

var commands = map[string]func(dir string, args []string) error{
	"add": func(dir string, args []string) error {
		change, _, _, rest, err := options("add", args)
		if err != nil {
			return err
		}
		if len(rest) > 0 {
			return stdinUsage("the text is not an argument", "add")
		}
		text, err := readText("add")
		if err != nil {
			return err
		}
		if strings.TrimSpace(text) == "" {
			return stdinUsage("the fact is missing, because stdin is empty. Nothing was saved", "add")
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
		return printID(m.ID)
	},
	"edit": func(dir string, args []string) error {
		// No id is one of these words: remove has an o, which ids do not.
		if len(args) == 0 || !slices.Contains([]string{"set", "add", "remove"}, args[0]) {
			return editor(dir, args)
		}
		verb := "edit " + args[0]
		change, text, revision, rest, err := options(verb, args[1:])
		if err != nil {
			return err
		}
		if verb == "edit set" && len(rest) > 1 {
			return stdinUsage("edit set takes one id, and the text is not an argument", "edit set k3f9x2 --revision N --text")
		}
		id, err := oneID(verb, rest)
		if err != nil {
			return err
		}
		switch {
		case text && revision == 0:
			return fmt.Errorf("--text replaces the whole text, so say which revision of it you read: --revision N, with the number that m1 show %s prints. Nothing was saved", id)
		case text:
			command := verb + " " + id + " --revision N --text"
			text, err := readText(command)
			if err != nil {
				return err
			}
			if strings.TrimSpace(text) == "" {
				return stdinUsage("the fact is missing, because stdin is empty. Nothing was saved", command)
			}
			setText(&change, text)
		case change == memory.Change{} && verb == "edit set":
			return stdinUsage("nothing to change: give an option, or --text to read the text", verb+" "+id+" --revision N --text")
		case change == memory.Change{}:
			return fmt.Errorf("nothing to change: m1 %s %s --ref <id>", verb, id)
		}
		c, err := client.Connect(dir)
		if err != nil {
			return err
		}
		if _, err := c.Edit(id, author(), change, revision); err != nil {
			if failure := (*api.Error)(nil); errors.As(err, &failure) && failure.Current != nil {
				return fmt.Errorf("the memory %s is now at revision %d. Nothing was saved. Read it again with: m1 show %s", id, failure.Current.Revision, id)
			}
			return explain(err, id)
		}
		return printID(id)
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
		if err := c.Delete(id, author()); err != nil {
			return explain(err, id)
		}
		return printID(id)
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
		count(c, memory.Read, id)
		printMemory(stdout, m)
		return nil
	},
	"find": func(dir string, args []string) error {
		query := strings.TrimSpace(strings.Join(args, " "))
		if slices.ContainsFunc(args, func(arg string) bool { return strings.HasPrefix(arg, "--") }) {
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
		out := &printer{w: stdout, today: memory.Today()}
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
		matched := slices.Clone(found)
		title := "RESULTS"
		if query == "" {
			title = "LATEST"
			out.section("DATES", notices.Dates)
		}
		found = slices.DeleteFunc(found, out.printed)
		out.section(title, found[:min(len(found), maxResults)])
		if query != "" { // the latest ones were not searched for
			var ids []string
			for _, m := range matched {
				if out.printed(m) {
					ids = append(ids, m.ID)
				}
			}
			count(c, memory.Found, ids...)
		}
		switch {
		case !any && query == "":
			out.note("Nothing here yet. Save the first memory with: m1 add")
		case !any:
			out.note(`Nothing found. See the tags in use with: m1 find "#"`)
		case len(found) > maxResults:
			if query == "" {
				out.note("There are more. Search with words or a #tag.")
			} else {
				out.note("There are more. Use fewer words or add a #tag to narrow it down.")
			}
		}
		return nil
	},
	"feedback": func(dir string, args []string) error {
		var reason string
		flags := flag.NewFlagSet("feedback", flag.ContinueOnError)
		flags.SetOutput(io.Discard) // Run prints the error
		flags.StringVar(&reason, "reason", "", "")
		rest, err := parse(flags, args)
		if err != nil {
			return fmt.Errorf("%.120v. Nothing was saved.\nThe only option of feedback is --reason. See: m1 guide feedback", err)
		}
		if len(rest) != 2 {
			return errors.New("feedback takes one id and what you say about it: m1 feedback k3f9x2 helped\nIt is helped, unhelpful, outdated or wrong. See: m1 guide feedback")
		}
		id, err := memory.ParseID(rest[0])
		if err != nil {
			return err
		}
		f, err := memory.Feedback{Verdict: memory.Verdict(rest[1]), Reason: reason, Author: author()}.Check()
		if err != nil {
			return err
		}
		c, err := client.Connect(dir)
		if err != nil {
			return err
		}
		if err := c.Feedback(id, f); err != nil {
			return explain(err, id)
		}
		return printID(id)
	},
	"stats": func(dir string, args []string) error {
		if len(args) > 0 {
			return errors.New("stats takes nothing else: m1 stats. See: m1 guide stats")
		}
		c, err := client.Connect(dir)
		if err != nil {
			return err
		}
		st, err := c.Stats()
		if err != nil {
			return err
		}
		printStats(stdout, st)
		return nil
	},
}

// count records what an agent did with memories. What a person does in a
// terminal is not counted. A failure is not reported: the agent has its answer,
// and a count that is missing does no harm.
func count(c *client.Client, use memory.Use, ids ...string) {
	if author() != memory.Me {
		_ = c.Use(use, ids...)
	}
}

// printGuide prints one page of the manual. The first one, when none is named,
// ends with what an agent must know today.
func printGuide(dir string, pages []string) error {
	if len(pages) > 0 {
		page, err := guide.ReadFile("guide/" + pages[0] + ".txt")
		if err != nil || len(pages) > 1 {
			return fmt.Errorf("the guide has no page %q. Its pages are find, show, add, edit, delete, feedback, stats and dates", strings.Join(pages, " "))
		}
		_, err = stdout.Write(page)
		return err
	}
	page, err := guide.ReadFile("guide/guide.txt")
	if err != nil {
		return err
	}
	stdout.Write(page)
	c, err := client.Connect(dir)
	if err != nil {
		return err
	}
	notices, err := c.Notices()
	if err != nil {
		return err
	}
	out := &printer{w: stdout, today: memory.Today(), started: true}
	out.section("CRITICAL", notices.Critical)
	out.section("DATES", notices.Dates)
	return nil
}

// editor is m1 edit <id>, for people: agents have set, add and remove.
func editor(dir string, args []string) error {
	if slices.ContainsFunc(args, func(arg string) bool { return strings.HasPrefix(arg, "-") }) {
		return errors.New("the options of edit come after set, add or remove: m1 edit set k3f9x2 --importance high\nSee: m1 guide edit")
	}
	if len(args) > 1 {
		return stdinUsage("edit takes set, add or remove and one id, and the text is not an argument", "edit set k3f9x2 --revision N --text")
	}
	id, err := oneID("edit", args)
	if err != nil {
		return err
	}
	if !person() {
		return stdinUsage("m1 edit "+id+" opens an editor, for a person in a terminal. Use set, with --text or the options to change", "edit set "+id+" --revision N --text")
	}
	c, err := client.Connect(dir)
	if err != nil {
		return err
	}
	if err := tui.Edit(c, dir, id); err != nil {
		return explain(err, id)
	}
	return printID(id)
}

// options reads the options of a command, which may come before or after the
// id. An option that is not given stays nil. Only edit set has text, which is
// whether the text is in stdin, and revision, the one that the author read.
func options(command string, args []string) (change memory.Change, text bool, revision int, rest []string, err error) {
	var importance *string
	var refs []string
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(io.Discard) // Run prints the error
	fields := map[string]**string{"importance": &importance, "from": &change.From, "until": &change.Until, "rrule": &change.RRule}
	names := "options of " + command + " are --importance, --from, --until, --rrule and --ref"
	switch command {
	case "edit set":
		flags.BoolVar(&text, "text", false, "")
		flags.Func("revision", "", func(value string) error {
			if revision, err = strconv.Atoi(value); err != nil || revision < 1 {
				return errors.New("that is the number that m1 show prints")
			}
			return nil
		})
		names = "options of edit set are --text, --revision, --importance, --from, --until, --rrule and --ref"
	case "edit add", "edit remove":
		fields = nil
		names = "only option of " + command + " is --ref"
	}
	page, _, _ := strings.Cut(command, " ")
	flags.Func("ref", "", func(value string) error {
		refs = append(refs, value)
		return nil
	})
	for name, field := range fields {
		flags.Func(name, "", func(value string) error {
			if strings.HasPrefix(value, "--") {
				return errors.New("that is an option, not a value")
			}
			if value == "none" && name != "importance" {
				value = ""
			}
			*field = &value
			return nil
		})
	}
	if rest, err = parse(flags, args); err != nil {
		// Cut short, as it may quote a whole text that starts with a dash.
		return change, false, 0, nil, fmt.Errorf("%.120v. Nothing was saved.\nThe %s. See: m1 guide %s", err, names, page)
	}
	if importance != nil {
		level, err := memory.ParseImportance(*importance)
		if err != nil {
			return change, false, 0, nil, err
		}
		change.Importance = &level
	}
	if refs == nil {
		return change, text, revision, rest, nil
	}
	ids := ""
	if command == "edit add" || command == "edit remove" || !slices.Equal(refs, []string{"none"}) {
		for i, ref := range refs {
			if refs[i], err = memory.ParseID(ref); err != nil {
				return change, false, 0, nil, fmt.Errorf("--ref: %w\nNothing was saved", err)
			}
		}
		ids = strings.Join(refs, " ")
	}
	switch command {
	case "edit add":
		change.AddRefs = ids
	case "edit remove":
		change.RemoveRefs = ids
	default:
		change.Refs = &ids
	}
	return change, text, revision, rest, nil
}

// parse reads options wherever they are, and returns what is not one.
func parse(flags *flag.FlagSet, args []string) (rest []string, err error) {
	for {
		if err := flags.Parse(args); err != nil {
			return nil, err
		}
		if flags.NArg() == 0 {
			return rest, nil
		}
		// Parse stops at what is not an option. More may come after it.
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
	return memory.ParseID(args[0])
}

// printID ends a command that wrote something. Who does not see the id must
// not think that nothing was written.
func printID(id string) error {
	if _, err := fmt.Println(id); err != nil {
		return fmt.Errorf("the change to %s was saved, but printing the id failed: %w", id, err)
	}
	return nil
}

func readText(command string) (string, error) {
	if isTerminal(os.Stdin) {
		return "", stdinUsage("the text comes from stdin, not from the keyboard", command)
	}
	text, err := io.ReadAll(io.LimitReader(os.Stdin, maxInput+1))
	if err != nil {
		return "", fmt.Errorf("reading the text from stdin: %w. Nothing was saved", err)
	}
	if len(text) > maxInput {
		return "", fmt.Errorf("the text has more than %d KiB; the fact takes %d characters and the details %d. Nothing was saved",
			maxInput>>10, memory.MaxFact, memory.MaxDetails)
	}
	return string(text), nil
}

// stdinUsage explains the only way to pass text. As an argument, the shell
// would run anything between backticks before m1 could see it.
func stdinUsage(problem, command string) error {
	return fmt.Errorf("%s. The text comes from stdin:\n\nm1 %s <<'EOF'\nThe fact, in one sentence. #tag\n\nDetails, if needed.\nEOF", problem, command)
}

func explain(err error, id string) error {
	var failure *api.Error
	if errors.As(err, &failure) {
		switch failure.Message {
		case "memory not found":
			return fmt.Errorf("no memory has the id %q. Search with: m1 find", id)
		case "memory not found: it was deleted":
			return fmt.Errorf("the memory %s was deleted. Search with: m1 find", id)
		}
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
	for _, d := range m.Disputes {
		fmt.Fprintf(w, "disputed: %s, %s, by %s: %s\n", d.Verdict, d.At.Local().Format(time.DateOnly), d.Author, d.Reason)
	}
	fmt.Fprintf(w, "\n%s\n", m.Text())
	(&printer{w: w, today: today, started: true}).section("REFERENCES", m.References)
}

func printStats(w io.Writer, st memory.Stats) {
	share := func(n, all int) string {
		if all == 0 {
			return fmt.Sprint(n)
		}
		return fmt.Sprintf("%d (%d%%)", n, (100*n+all/2)/all)
	}
	fmt.Fprintf(w, "FROM %s TO %s\n", st.From, st.Until)
	fmt.Fprintf(w, "searches by agents: %d\n", st.Searches)
	fmt.Fprintf(w, "  found nothing: %s\n", share(st.Empty, st.Searches))
	fmt.Fprintf(w, "memories: %d\n", st.Memories)
	fmt.Fprintf(w, "  found: %s\n", share(st.Found, st.Memories))
	fmt.Fprintf(w, "  read: %s\n", share(st.Read, st.Memories))
	fmt.Fprintf(w, "  helped: %s\n", share(st.Helped, st.Memories))
	fmt.Fprintf(w, "  unhelpful: %s\n", share(st.Unhelpful, st.Memories))

	out := &printer{w: w, today: st.Until, started: true}
	for _, list := range []struct {
		title    string
		memories []memory.Used
	}{{"HELPED MOST", st.Best}, {"UNHELPFUL", st.Worst}} {
		if len(list.memories) > 0 {
			out.note(list.title)
		}
		for _, m := range list.memories {
			fmt.Fprintf(w, "%s · helped %d · unhelpful %d · read %d · found %d · %s\n", m.ID, m.Helped, m.Unhelpful, m.Read, m.Found, m.Fact)
		}
	}
	out.section("DISPUTED", st.Disputed)
	out.section("NEVER USED", st.Unfound)
	if st.UnfoundFrom != "" {
		out.note("From " + st.UnfoundFrom + " on, the memories that no agent uses are listed here.")
	}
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
		if m.Disputed != "" {
			line = append(line, "disputed: "+string(m.Disputed))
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

// person reports whether someone is at a terminal to use an interface.
func person() bool { return harness() == "" && isTerminal(os.Stdin) && isTerminal(os.Stdout) }

// harness returns the agent that is running this command, if it says so.
func harness() string {
	// For example claude-code_2-1-358_agent.
	name, _, _ := strings.Cut(strings.ToLower(os.Getenv("AI_AGENT")), "_")
	if name != "" && len(name) <= memory.MaxAuthor && strings.Trim(name, "abcdefghijklmnopqrstuvwxyz0123456789-.") == "" {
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
