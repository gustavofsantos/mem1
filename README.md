# mem1

A long-term memory for your coding agents, whichever they are, and for you.
It lives in your terminal, and everything stays on your computer.

Agents save what a future session will need, as short facts, and find it again
before they start a task. You read, search and correct the same memory.

## Install

Needs Go 1.27 or newer. The interface uses [Nerd Font](https://www.nerdfonts.com) icons.

```sh
git clone https://github.com/gustavofsantos/mem1
cd mem1 && go install .
```

## For you

Run `mem1`. The line at the bottom always shows the keys that work where you
are; `esc` goes back.

Writing opens your editor: `$VISUAL`, `$EDITOR`, or else Neovim if it is
installed. Save and quit to keep the memory. Quit without saving, or with
`:cq`, and nothing changes; what you had saved to the file is there next time.

Colors come from your terminal theme.

## For agents

`mem1 guide` prints a manual page with all an agent needs to know: the
commands, when to use them and how to write. Tell your agent to read it, in the
`CLAUDE.local.md`, `CLAUDE.md` or `AGENTS.md` of each project:

```
Run `mem1 guide` before you start a task, and follow it.
```

These are all the commands:

```
mem1 find [query]         search; "#tag" filters, "#" lists tags
mem1 show <id>            one memory, with its details and references
mem1 add [options]        save a memory, read from stdin; prints its id
mem1 edit <id> [options]  change a memory; text from stdin, if any
mem1 delete <id>          remove a memory
```

mem1 recognizes Claude Code, Cursor, Codex and Gemini CLI from the variables
they set, and marks what they write.

## What a memory is

```sh
mem1 add --importance critical --from 2027-01-04 --until 2027-01-15 <<'EOF'
Production is in code freeze: no deploys or changes. #production

Month-end closing depends on a stable release.
EOF
```

- **Fact**: the first paragraph, at most 140 characters. Searches show only it.
- **Details**: the rest, optional, at most 600 characters.
- **Tags**: `#checkout/charge` is also found as `#checkout`.
- **References**: `[[k3f9x2]]` refers to another memory; `mem1 show` prints its
  current fact.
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

- `mem1.db`: every revision, and the memories you deleted
- `drafts/`: what you have not saved yet
- `daemon.log`: starts, stops and errors, never the text of a memory

The files are not encrypted. Agents that read a memory send it to their own
provider, like any other file they read, and so may plugins in your editor.
