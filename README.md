# mem1

A long-term memory for your coding agents, whichever they are, and for you.
It lives in your terminal, and everything stays on your computer.

Agents save what a future session will need, as short facts, and find it again
before they start a task. You read, search and correct the same memory.

## Install

On macOS or Linux, with [Homebrew](https://brew.sh):

```sh
brew install gustavofsantos/tap/mem1
```

Without it, download an archive from the
[releases](https://github.com/gustavofsantos/mem1/releases), or build it with
Go 1.27 or newer: `go install github.com/gustavofsantos/mem1/cmd/m1@latest`.
`gh attestation verify <archive> -R gustavofsantos/mem1` proves that an archive
was built from this repository.

To try what comes next, use `brew install --HEAD gustavofsantos/tap/mem1`, or the
newest archive marked as a nightly in the releases. If it changes `mem1.db`, the
last release no longer opens it, but [a copy from before](#privacy) stays there.

The command is `m1`. It was `mem1` before: your memories stay where they are,
but delete the old binary (`rm "$(which mem1)"`) and change `mem1 guide` to
`m1 guide` in the instructions of your agents.

## For you

Run `m1`. The line at the bottom always shows the keys that work where you
are, `?` shows all of them, and `esc` goes back.

What is critical and what has a near date come first, and then the latest. What
agents write meanwhile waits for `g`, so that the list does not move while you
read. `f` filters as you type, and forgives missing letters: `chkt` finds
"checkout". Start with `#` to find tags. `c` copies the id of a memory, to give
it as a reference in another one. `ctrl+z` brings back what you deleted.

Writing opens your editor: `$VISUAL`, `$EDITOR`, or else Neovim if it is
installed. Save and quit to keep the memory. Quit without saving, or with
`:cq`, and nothing changes; what you had saved to the file is there next time.
`m1 edit <id>` opens one memory in your editor without the interface.
While a memory is open there, agents cannot change or delete it.

Colors come from your terminal theme.

Two manuals explain everything step by step: [the interface](docs/tui.md) and
[the command line](docs/cli.md).

## For agents

Agents learn m1 a little at a time, to spend few tokens. `m1 guide` is one
short page: when to use the memory, the commands, and what matters today. It
points to a page for each command, such as `m1 guide add`, which is also what
`m1 add --help` prints.

In Claude Code, hooks show that page at the start of every session and remind
Claude to save what it learned after each commit. To set them up, follow
[Use mem1 with Claude Code](docs/claude-code.md).

For other agents, add this line to the `AGENTS.md` of each project:

```
Run `m1 guide` before you start a task, and follow it.
```

These are all the commands:

```
m1 find [query]         search; "#tag" filters, "#" lists tags
m1 show <id>            one memory, with its details and references
m1 add [options]        save a memory, read from stdin; prints its id
m1 edit <id>            change a memory in your editor
m1 edit set <id> [options]
                        replace what the options give; --text reads stdin and
                        needs --revision, the number that m1 show prints
m1 edit add <id> --ref <id>
m1 edit remove <id> --ref <id>
                        change the set of references
m1 delete <id>          remove a memory
m1 feedback <id> <helped|unhelpful|outdated|wrong> [--reason <sentence>]
                        say what a memory was worth; outdated and wrong
                        need the reason, and mark it as disputed
m1 stats                how much agents find, read and are helped by memories
m1 guide [page]         the manual, one page at a time
```

m1 recognizes Claude Code, Cursor, Codex and Gemini CLI from the variables
they set, and marks what they write.

## Are the memories useful?

`m1 stats` tells, for the last 30 days:

- how many searches by agents found nothing
- how many memories were found, read with `m1 show`, and helped
- which ones helped most, were unhelpful or disputed, and which no agent used

Agents say what a memory was worth with `m1 feedback`. They may forget to, so
the real numbers can be higher. The counts cannot tell when a search missed a
memory that would have helped. Your own searches and reading are not counted.

A memory that someone found `outdated` or `wrong` is **disputed**: agents see it
in every search, and you see it in the interface, with the reason. It stays so
until its text or dates change, or someone says after that that it `helped`.

## What a memory is

```sh
m1 add --importance critical --from 2027-01-04 --until 2027-01-15 <<'EOF'
Production is in code freeze: no deploys or changes. #production

Month-end closing depends on a stable release.
EOF
```

- **Fact**: the first paragraph, at most 140 characters. Searches show only it.
- **Details**: the rest, optional, at most 600 characters.
- **Tags**: `#checkout/charge` is also found as `#checkout`.
- **References**: `--ref k3f9x2` refers to another memory; `m1 show` prints its
  current fact. Repeat it for each one.
- **Importance**: `normal`, `high` (first in the searches it matches) or
  `critical` (on top of every search while it applies, at most 5 at a time).
- **Validity**: `--from` and `--until` are ISO 8601 dates, both included.
  `--rrule` is a recurrence rule of iCalendar (RFC 5545), for what repeats:
  `FREQ=MONTHLY;BYMONTHDAY=12`.

An edit never erases: it adds a revision, and the latest one counts.

## Privacy

mem1 makes no network connections. The command and the interface talk to a
background process through a unix socket that only your user can open. That
process starts by itself and stops after 30 minutes without use.

Data is in `~/.local/share/mem1`, or in `$MEM1_DIR`:

- `mem1.db`: every revision, the memories you deleted, the feedback, and how many
  times a day agents used each memory, but not what they searched for
- `mem1-version3.db`, or another number: a copy from before an update that changed `mem1.db`, if
  there was one. Delete it when you no longer want it
- `drafts/`: what you have not saved yet
- `daemon.log`: starts, stops and errors, never the text of a memory

The files are not encrypted. Agents that read a memory send it to their own
provider, like any other file they read, and so may plugins in your editor.

## License

[MIT](LICENSE). To take part, see [CONTRIBUTING.md](CONTRIBUTING.md).
