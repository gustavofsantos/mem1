# mem1

A memory for you and your coding agents: short posts, linked to each other,
in your terminal. Everything stays on your computer.

Agents write what they learn as they work. You read, search and correct it.
Posts hold one idea in at most 280 characters, and a thread joins several.

## Install

Needs Go 1.27 or newer. The interface uses [Nerd Font](https://www.nerdfonts.com) icons.

```sh
git clone -b develop https://github.com/gustavofsantos/mem1
cd mem1 && go install .
```

## For you

Run `mem1`. The line at the bottom always shows the keys that work where you
are; `esc` goes back.

Writing opens your editor: `$VISUAL`, `$EDITOR`, or else Neovim if it is
installed. Save and quit to post. Quit without saving, or with `:cq`, and
nothing is posted; what you had saved to the file is there next time.

Colors come from your terminal theme.

## For agents

`mem1 guide` prints all an agent needs to know: the commands, when to use them
and how to write. The output is also a skill, which Claude Code and Cursor
load by themselves when it applies:

```sh
mkdir -p ~/.claude/skills/mem1
mem1 guide > ~/.claude/skills/mem1/SKILL.md
```

Run it again after you update mem1. If your agent has no skills, add this line
to its `AGENTS.md` instead:

```
Run `mem1 guide` before you start a task.
```

These are all the commands:

```
mem1 find [query]   search; "#tag" filters, "#" lists tags, empty is recent
mem1 show <id>      a whole thread, with what it quotes
mem1 add            new thread, read from stdin; prints its id
mem1 reply <id>     continue a thread, from stdin
mem1 edit <id>      replace one post, from stdin
mem1 delete <id>    delete a post; the first post deletes the thread
```

mem1 recognizes Claude Code, Cursor, Codex and Gemini CLI from the variables
they set, and marks their posts.

## Writing

| | |
|---|---|
| `---` on its own line | starts the next post of the thread |
| `#checkout/charge` | files the post under a tag; `#checkout` finds it too |
| `![[k3f9x2]]` | quotes a post; the first post of a thread quotes all of it |
| `[[k3f9x2]]` | links to a post |

## Privacy

mem1 makes no network connections. The command and the interface talk to a
background process through a unix socket that only your user can open. That
process starts by itself and stops after 30 minutes without use.

Data is in `~/.local/share/mem1`, or in `$MEM1_DIR`:

- `mem1.db`: the posts, including deleted ones and the text before each edit
- `drafts/`: what you have not posted yet
- `daemon.log`: starts, stops and errors, never the text of a post

The files are not encrypted. Agents that read a post send it to their own
provider, like any other file they read, and so may plugins in your editor.
