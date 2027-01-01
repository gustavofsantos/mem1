# The m1 interface: a manual

The interface is where you read, search and correct what your agents remember.
To open it, run `m1` with nothing after it.

You do not need to learn the keys. The line at the bottom shows the main ones,
and `?` shows all of them. To work with commands instead, read
[the manual of the command line](cli.md).

- [The keys you need](#the-keys-you-need)
- [Read the list](#read-the-list)
- [Read one memory](#read-one-memory)
- [Find a memory](#find-a-memory)
- [Write a memory](#write-a-memory)
- [Change a memory](#change-a-memory)
- [Delete a memory, and undo it](#delete-a-memory-and-undo-it)
- [When something goes wrong](#when-something-goes-wrong)
- [All the keys](#all-the-keys)

## The keys you need

| Key | What it does |
| --- | --- |
| `↑` `↓` | move |
| `enter` | open |
| `f` | filter the list as you type |
| `a` | write a new memory |
| `esc` | go back; on the full list, quit |
| `?` | show all the keys |

If you are lost, press `esc` until you see the full list. Nothing you saved is
lost.

## Read the list

```
    Memories:    6
    Filter:      none                                               f filter

 !! Production is in code freeze: no deploys or changes.        until Jan 15
    Invoices are sent to customers on day 5 of each month.          on Jan 5
    The deploy script needs Node 20.                        disputed · 23:08
  ! Retry a failed charge at most three times.                         23:08
    The staging database is reset every Sunday night.                  23:08
    Charge is idempotent by order key, not by customer key.            23:08

    enter open   e edit       c copy id      d delete     ? keys   esc quit
```

Each line is one memory. What matters today comes first:

1. critical memories that apply today
2. memories that apply only for a time, now or from a day in the next 7 days
3. all the others, the latest first

**On the left** is the importance: `!!` is critical, `!` is high, and nothing is
normal.

**On the right** is when the memory applies, such as `until Jan 15`. If it always
applies, you see when it was last changed.

**`disputed`** means that someone, usually an agent, found the memory outdated or
wrong. Open it to see why.

### New memories

Agents may save memories while you read. The list does not move. You see this
at the bottom instead:

```
                                                       1 new memory   g show
```

Press `g` when you want to see them.

## Read one memory

Press `enter` on a line.

```
    Memory:      3efq9x
    Tags:        #deploy

    The deploy script needs Node 20.

    Disputed:    outdated, says codex, 23:08: The script runs on Node 24
                 now.
    Written:     23:08, by claude-code
```

If the memory has references, they are below, in two lists:

- **Refers to**: memories that help to understand this one
- **Referred to by**: memories that point to this one

Move to one with `↓` and press `enter` to open it. `esc` brings you back.

## Find a memory

1. Press `f`.
2. Type part of what you remember. The list changes as you type.
3. Press `enter` to go to the results, and `enter` again to open one.
4. Press `esc` to go back to the results, and again to clear the filter.

You do not need to type whole words:

- You can leave letters out: `chkt` finds "checkout". Keep the first letter, and
  the others in order.
- Capital letters and accents make no difference.
- With more than one word, you see only the memories that match **all** of them.
  In `m1 find`, one of the words is enough.
- The filter looks in the whole memory, its tags and its id.

### Find by tag

Press `f` and type `#`. You see all the tags, and how many memories each one
has. Keep typing to narrow them down, such as `#check`.

To see only the memories of one tag, press `enter`, go to the tag with `↑` or
`↓`, and press `enter` again. `#checkout` includes its subtags, such as
`#checkout/charge`.

## Write a memory

Press `a`. Your editor opens with an empty memory:

```


Importance: normal
From:
Until:
RRule:
Refs:
```

Write at the top. Leave an empty line between the fact and the details:

```
Refunds need approval from finance above 500 euros. #billing/refund

Agreed with finance in January. The limit is per order, not per customer.

Importance: high
From:
Until: 2027-06-30
RRule:
Refs: k3f9x2
```

Save and quit the editor, and the memory is in the list. To give up, quit
without saving.

**If you never chose an editor, Vim probably opens.** This is all you need:

| To | Press |
| --- | --- |
| start to write | `i` |
| save and quit | `esc`, then type `:wq` and press `enter` |
| give up | `esc`, then type `:q!` and press `enter` |

To use another one, see [Choose your editor](#choose-your-editor).

| Part | What to write |
| --- | --- |
| First paragraph | The **fact**: one sentence that makes sense on its own. At most 140 characters. The list shows only this. |
| Other paragraphs | The **details**: why, or when it does not hold. Optional, at most 600 characters. |
| `#tag` | Anywhere in the text. Use `/` for a subtag: `#billing/refund`. |
| `Importance` | `normal`, `high` or `critical`. See [which one to choose](cli.md#choose-the-importance). |
| `From`, `Until` | The first and the last day it applies, such as `2027-06-30`. Empty means always. |
| `RRule` | For what repeats, such as every Friday. See [the examples](cli.md#set-the-days). |
| `Refs` | Ids of other memories, with a space between them. |

To get the id for `Refs`, select the other memory and press `c`. It copies the
id.

### Choose your editor

m1 uses the editor in `$VISUAL`, or else in `$EDITOR`. If neither is set, it
looks for Neovim, Vim, vi and nano, in that order.

An editor with its own window must tell m1 to wait until you close the file. For
VS Code, add this to `~/.zshrc` or `~/.bashrc`:

```sh
export EDITOR="code --wait"
```

## Change a memory

Select the memory, or open it, and press `e`. It opens in your editor, with the
same parts as above. Change what you want, save and quit.

While it is open, agents cannot change or delete it.

If a memory is `disputed`, this is how you solve it: correct its text or its
dates, and the mark goes away. If the memory is right as it is, say so with
`m1 feedback <id> helped`.

## Delete a memory, and undo it

Press `d`. The memory is deleted **at once, without a question**. It stays on
screen, crossed out, and the bottom shows how to undo it:

```
    1 deleted   ctrl+z undo
```

Press `ctrl+z` to bring it back. If you deleted several, press it once for each.

**Undo right away.** Undo is no longer possible after you open, add or edit a
memory, use the filter, go back or quit. Moving in the list is fine.

If a memory only ended, do not delete it. Press `e` and fill in `Until`. It stays
in the list, marked `ended`, but a critical one is no longer on top.

## When something goes wrong

### "Not saved"

m1 shows your text and what is wrong with it. The part that is over the limit is
marked. Press `e` to correct it.

You can also press `esc` and do it later. Your text is kept: it opens again the
next time you press `a`, or `e` on that memory.

### "Changed by … while you were editing"

The memory was changed somewhere else while you had it open, such as in another
terminal. You see both versions: **Saved now** and **Yours**.

- `s` saves yours. It replaces everything in the other one, importance and dates
  included.
- `e` opens yours again, so that you can add what the other one has.
- `esc` decides later. Your text is kept.

### Other problems

| What you see | What to do |
| --- | --- |
| The editor opens with an old text | It is what you did not save last time. Finish it, or delete all the text and save, to start again. |
| You closed the editor and nothing was saved | You quit without saving, or with an error, such as `:cq` in Vim. Open it again: what you had saved to the file is there. |
| Your editor opens, but m1 saves nothing | The editor does not wait. See [Choose your editor](#choose-your-editor). |
| "the editor did not open" | Set `$EDITOR` to an editor that is installed. |
| "at most 5 critical memories" | Too many are critical on the same day. Use `high`, or change one of the others. |
| "too small" | Make the terminal window larger. |
| `m1` prints a page of text instead | m1 thinks that an agent runs it, or its output does not go to a terminal. Run it in a normal terminal window. |

## All the keys

| Key | Where | What it does |
| --- | --- | --- |
| `↑` `↓` | everywhere | move; scroll when a text is long |
| `enter` | list, references | open |
| `f` | list, memory | filter all the memories |
| `a` | list, memory | add a memory |
| `e` | list, memory | edit in your editor |
| `c` | list, memory | copy the id |
| `d` | list, memory | delete |
| `ctrl+z` | list, memory | undo the last deletion |
| `g` | list | show new memories |
| `s` | after a conflict | save your version |
| `?` | list, memory | show or hide the keys |
| `esc` | everywhere | clear the filter, go back, or quit |
| `ctrl+c` | everywhere | quit |

If you press `a` while you see only one tag, the new memory already has that tag.
