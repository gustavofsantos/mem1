# The m1 command line: a manual

With `m1` you save, find and correct memories from your terminal. A memory is a
short fact that you and your coding agents share. This manual is for you; agents
have their own, `m1 guide`.

If you prefer to read and edit on a screen with keys, run `m1` alone and read
[the manual of the interface](tui.md). Both use the same memories.

- [Start here](#start-here)
- [Find a memory](#find-a-memory)
- [Read one memory](#read-one-memory)
- [Save a memory](#save-a-memory)
- [Change a memory](#change-a-memory)
- [Delete a memory](#delete-a-memory)
- [Say that a memory is wrong, or that it helped](#say-that-a-memory-is-wrong-or-that-it-helped)
- [See if the memories are useful](#see-if-the-memories-are-useful)
- [When something goes wrong](#when-something-goes-wrong)
- [All the commands](#all-the-commands)

## Start here

If the terminal does not find `m1`, [install it](../README.md#install) first.

Save a memory. Copy all three lines. (In fish, see [Save a memory](#save-a-memory).)

```sh
m1 add <<'EOF'
The staging database is reset every Sunday night. #staging
EOF
```

m1 prints its id, which is 6 letters and digits:

```
k3f9x2
```

Find it again:

```sh
m1 find staging
```

Read it, with the id that you got:

```sh
m1 show k3f9x2
```

Change it in your editor:

```sh
m1 edit k3f9x2
```

If Vim opens and you do not know it, here is
[how to write, save and quit](tui.md#write-a-memory).

That is enough for most days. Use the rest of this page when you need it. In the
examples, replace `k3f9x2` and `h7k2mx` with your own ids.

## Find a memory

| To find | Run |
| --- | --- |
| a word | `m1 find charge` |
| any of some words | `m1 find "retry charge"` |
| a tag and its subtags | `m1 find "#checkout"` |
| words inside a tag | `m1 find "#checkout retry"` |
| the latest memories | `m1 find` |
| all the tags | `m1 find "#"` |

**Put quotes around a tag.** Without them, many shells ignore everything from
the `#` on.

The answer has one memory per line:

```
CRITICAL
f9ft6e · until Jan 15 · Production is in code freeze: no deploys or changes. #production

RESULTS
jsf4bk · high · Retry a failed charge at most three times. #checkout/retry
vppvbs · Charge is idempotent by order key, not by customer key. #checkout/charge [more]
```

Each line has the id, then the importance and the dates if there are any, and
then the fact.

- **CRITICAL** is on top of every search, whatever you look for, on the days it
  applies.
- **DATES** are memories that apply only for a time, now or from a day in the
  next 7 days. You see them when you run `m1 find` alone.
- **`[more]`** means that the memory has details. Read them with `m1 show`.
- **`disputed: wrong`** or **`disputed: outdated`** means that someone found a
  problem in the memory. See why with `m1 show`.

More words find more memories, because one of them is enough. In the interface it
is the opposite: the filter shows only memories that match every word.

You see at most 10 results. If there are more, m1 says so: use fewer words, or
add a tag.

**Nothing found?** m1 looks for the words as they are written, not for their
meaning. Try another word for the same thing. From 4 letters on, the beginning
of a word is enough: `retr` finds "retry".

## Read one memory

```sh
m1 show jsf4bk
```

```
id: jsf4bk
revision: 1
date: 2027-01-01
author: me
importance: high

Retry a failed charge at most three times. #checkout/retry

REFERENCES
vppvbs · Charge is idempotent by order key, not by customer key. #checkout/charge [more]
```

- **revision** grows by one each time the memory changes.
- **author** is who wrote this revision: `me` is you, and an agent has its name.
- **REFERENCES** are other memories that help to understand this one.

## Save a memory

The text goes between `<<'EOF'` and `EOF`:

```sh
m1 add <<'EOF'
Charge is idempotent by order key, not by customer key. #checkout/charge

One customer can place two identical orders within a minute.
EOF
```

Keep the quotes in `'EOF'`. Without them, the shell changes the text before m1
reads it.

The text has two parts, with an empty line between them:

1. **The fact.** One sentence that makes sense on its own, at most 140
   characters. Searches show only this.
2. **The details.** Why, or when it does not hold. Optional, at most 600
   characters.

Write **tags** anywhere in the text. `#checkout/charge` is also found as
`#checkout`.

Do not save passwords, keys or other secrets. The files are not encrypted, and
agents send what they read to their provider.

To save a text that is already in a file, run `m1 add < note.txt`. This also
works in shells that do not have `<<`, such as fish.

### Choose the importance

```sh
m1 add --importance high <<'EOF'
Retry a failed charge at most three times. #checkout/retry
EOF
```

| Importance | Use it when | What it does |
| --- | --- | --- |
| `normal` | most of the time | It is the default. |
| `high` | it weighs on decisions about its subject | It comes first in the searches that find it. |
| `critical` | ignoring it does harm | On the days it applies, it is on top of every search. At most 5 can apply on the same day. |

### Set the days

Without dates, a memory always applies. Dates are year, month, day, and both
days are included:

```sh
m1 add --importance critical --from 2027-01-04 --until 2027-01-15 <<'EOF'
Production is in code freeze: no deploys or changes. #production
EOF
```

For something that repeats, use `--rrule`:

```sh
m1 add --rrule 'FREQ=MONTHLY;BYMONTHDAY=5' <<'EOF'
Invoices are sent to customers on day 5 of each month. #billing
EOF
```

Copy the rule that you need, and keep the quotes around it:

| It repeats | Rule |
| --- | --- |
| every Friday | `FREQ=WEEKLY;BYDAY=FR` |
| on day 5 of each month | `FREQ=MONTHLY;BYMONTHDAY=5` |
| on days 20 to 22 of each month | `FREQ=MONTHLY;BYMONTHDAY=20,21,22` |
| on the last day of each month | `FREQ=MONTHLY;BYMONTHDAY=-1` |
| every April 7 | `FREQ=YEARLY;BYMONTH=4;BYMONTHDAY=7` |

These are recurrence rules of iCalendar (RFC 5545), the format that calendars
use.

### Refer to another memory

Use `--ref` with its id. Repeat it for each memory:

```sh
m1 add --ref k3f9x2 --ref h7k2mx <<'EOF'
The seed script runs after each reset. #staging
EOF
```

## Change a memory

The easy way is your editor:

```sh
m1 edit k3f9x2
```

It shows the text, and below it the importance, the dates and the references.
Change what you want, save and quit. To give up, quit without saving. m1 prints
the id in both cases; to see what was saved, run `m1 show k3f9x2`. The manual
of the interface explains [each part](tui.md#write-a-memory) and
[how to choose the editor](tui.md#choose-your-editor).

### Change it without the editor

Give only what changes. The rest stays as it is:

| To | Run |
| --- | --- |
| change the importance | `m1 edit set k3f9x2 --importance high` |
| set the last day | `m1 edit set k3f9x2 --until 2027-03-31` |
| remove the last day | `m1 edit set k3f9x2 --until none` |
| add a reference | `m1 edit add k3f9x2 --ref h7k2mx` |
| remove a reference | `m1 edit remove k3f9x2 --ref h7k2mx` |

`none` also clears `--from`, `--rrule` and `--ref`.

To replace the whole text, first run `m1 show k3f9x2` and look at the revision.
Then give that number:

```sh
m1 edit set k3f9x2 --revision 1 --text <<'EOF'
The staging database is reset every Saturday night. #staging
EOF
```

If someone changed the memory after you read it, m1 saves nothing and tells you.
This way, you never erase a change that you did not see.

## Delete a memory

```sh
m1 delete k3f9x2
```

**m1 does not ask you to confirm, and no command brings the memory back.** If you
may want to undo it, delete it [in the interface](tui.md#delete-a-memory-and-undo-it).

Often there is a better way:

- It is outdated: correct it with `m1 edit k3f9x2`.
- It ended: set its last day with `m1 edit set k3f9x2 --until 2027-01-15`. It stays
  in searches, marked `ended`, but a critical one is no longer on top.

## Say that a memory is wrong, or that it helped

If you know what is right, correct the memory. If you do not, mark it, so that
nobody trusts it without checking:

```sh
m1 feedback k3f9x2 wrong --reason 'The reset did not run last Sunday.'
```

Do not use an apostrophe in the reason: write `did not`, not `didn't`. It would
end the quotes.

| Say | When | Reason |
| --- | --- | --- |
| `helped` | it changed what you did | no |
| `unhelpful` | it is true, but of no use | no |
| `outdated` | it was true, and no longer is | needed |
| `wrong` | it does not match what you see | needed |

`outdated` and `wrong` mark the memory as **disputed** in every search. The mark
goes away when its text or dates change, or when someone says that it `helped`.

## See if the memories are useful

```sh
m1 stats
```

It shows how much your agents used the memories in the last 30 days: what they
searched for and did not find, which memories helped, and which ones nobody
used. Your own searches are not counted. `m1 guide stats` explains each line.

Use it to clean up: correct what is under `DISPUTED`, and look at what is under
`NEVER USED`, which appears after the first 30 days.

## When something goes wrong

m1 says what is wrong and what to do next. If it says
`Nothing was saved`, your memories are as they were.

| What you see | What to do |
| --- | --- |
| "the text comes from stdin" | The text does not go after the command. Use `<<'EOF'`, as in [Save a memory](#save-a-memory). |
| The terminal waits and shows `>`, `heredoc>` or `quote>` | If you were writing a text with `<<'EOF'`, type `EOF` alone on a line, with no spaces, and press `enter`. Otherwise, a quote is not closed: press `ctrl+c` and try again. |
| "the fact has … characters; the limit is 140" | Shorten the first sentence. Or move part of it to the details, after an empty line. |
| `m1 find #tag` shows the latest memories instead | Use quotes: `m1 find "#tag"` |
| "is not an id" | An id has 6 letters and digits. Get it with `m1 find`. |
| "the memory … is now at revision …" | It changed after you read it. Run `m1 show` again, and repeat your change. |
| "the editor closed without saving" | Nothing changed. What you had saved to the file opens again with `m1 edit`. |
| "at most 5 critical memories" | m1 lists them. Use `high` for this one, or change one of those. |

## All the commands

| Command | What it does |
| --- | --- |
| `m1` | open the [interface](tui.md) |
| `m1 find [query]` | search |
| `m1 show <id>` | read one memory |
| `m1 add [options]` | save a memory |
| `m1 edit <id>` | change a memory in your editor |
| `m1 edit set <id> [options]` | change a memory without the editor |
| `m1 edit add <id> --ref <id>` | add a reference |
| `m1 edit remove <id> --ref <id>` | remove a reference |
| `m1 delete <id>` | delete a memory |
| `m1 feedback <id> <verdict>` | say what a memory was worth |
| `m1 stats` | see how much agents use the memories |
| `m1 guide [page]` | read the manual for agents |
| `m1 --version` | see the version |

Options of `add` and `edit set`:

| Option | Value |
| --- | --- |
| `--importance` | `normal`, `high` or `critical` |
| `--from`, `--until` | a date, such as `2027-01-15` |
| `--rrule` | a rule, such as `'FREQ=WEEKLY;BYDAY=FR'` |
| `--ref` | the id of another memory; `edit set` replaces all of them |
| `--text`, `--revision` | only in `edit set`, to replace the text |

Your memories are in `~/.local/share/mem1`, and never leave your computer unless
an agent reads them. [Privacy](../README.md#privacy) says what each file is.
