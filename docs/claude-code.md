# Use mem1 with Claude Code

Put this in `~/.claude/settings.json`, so that it works in every project. If
the file already has `hooks` or `permissions`, add these entries to them.

```json
{
  "hooks": {
    "SessionStart": [
      { "hooks": [{ "type": "command", "command": "m1 guide" }] }
    ],
    "PostToolUse": [
      {
        "matcher": "Bash",
        "hooks": [
          {
            "type": "command",
            "if": "Bash(git commit *)",
            "command": "if grep -q 'git commit'; then echo '{\"hookSpecificOutput\":{\"hookEventName\":\"PostToolUse\",\"additionalContext\":\"A commit often ends a step of the work. What would have saved time in this step, had it been known before? A surprise, a dead end or the reason for a decision is worth a memory in m1, if the code and the git history do not tell it: m1 guide add says how. Often there is nothing to save, and that is fine. If you used memories from m1 in this step, m1 feedback records which ones helped, and which are outdated or wrong.\"}}'; fi"
          }
        ]
      }
    ]
  },
  "permissions": { "allow": ["Bash(m1 *)"] }
}
```

Add this line to `~/.claude/CLAUDE.md`, which Claude reads in every project:

```
Search m1 for the subject of each message before you decide, if a past decision could matter.
```

Start a new session, and type `/hooks` to see that both hooks are there.

## What each part does

- **`SessionStart`** shows `m1 guide` to Claude when a session starts, and again
  after `/clear` or when the conversation is compacted.
- **The line in `CLAUDE.md`** makes Claude search during the session. With only
  the guide, it may never do so. Claude then also searches for some messages that
  need no memory. If that is too much, delete the line.
- **`PostToolUse`** reminds Claude, after each `git commit` that works, to save
  what it learned. By then the guide may be far back in the conversation, and
  what Claude discovered is still fresh. It also reminds Claude to give
  feedback on the memories it used, which `m1 stats` sums up.
- **`permissions`** lets Claude use the memory without asking you each time.

The reminder does not cover `git -C <dir> commit`, or work that ends without a
commit, such as an investigation. There, ask Claude to save what it learned.

## Change the reminder

The reminder is the text after `additionalContext`. Write it as information, not
as an order: Claude may distrust a hook that gives orders. Keep it on one line,
without quotes, apostrophes or backslashes, which would end the text early.

If Claude saves too much, make the text stricter about what is worth saving. To
stop the reminder, delete the `PostToolUse` entry.

The hook checks for `git commit` twice because `if` alone also lets through
commands that contain a variable, such as `echo $HOME`.

More in the [documentation of hooks](https://code.claude.com/docs/en/hooks).
