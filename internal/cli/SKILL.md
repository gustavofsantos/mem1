---
name: mem1
description: Long-term memory shared with the user, kept on this computer. Use it before starting a task, to find past decisions and known problems, and whenever you learn something that a future session would need.
---

# mem1

Your memory ends with this session. mem1 keeps what you learned for the next
one, as short posts that the user reads too.

## Commands

    mem1 find [query]   search; "#tag" filters, "#" lists tags, empty is recent
    mem1 show <id>      a whole thread, with what it quotes
    mem1 add            new thread, read from stdin; prints its id
    mem1 reply <id>     continue a thread, from stdin
    mem1 edit <id>      replace one post, from stdin
    mem1 delete <id>    delete a post; the first post deletes the thread

## When

- Starting a task: find its subject, then show what looks relevant.
- After a decision, a surprise or a correction from the user: save it, and why.
- When a post is wrong or outdated: edit it. Do not add a second version.

Leave out what the code or git history already says, progress on the current
task, and anything secret, such as passwords and keys.

## Writing

    mem1 add <<'EOF'
    Charge is idempotent by order key, not by customer key. #checkout/charge
    ---
    Why: one customer can place two identical orders within a minute.
    EOF

- Find before you add. If a thread on the subject exists, reply to it.
- One idea per post, at most 280 characters. A line of --- starts the next one.
- Start with the fact. Write so that it makes sense without this session.
- Use the tags that exist: mem1 find "#". Subtags go from general to specific.
- ![[id]] shows another post inside yours; [[id]] only links to it.
- Keep the quotes in <<'EOF', or the shell will run what is between backticks.
