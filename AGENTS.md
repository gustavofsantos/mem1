# Working on mem1

- No network, ever: no listener but the unix socket, no client to any host.
- Never write the text of a memory, a query or a draft to the log.
- Only the daemon opens the database. The CLI and the TUI use `internal/client`.
- One way to do each thing. Before adding a command, flag or key, look for
  what it could replace.
- Code, commands and interface text are in plain English.
- Colors come from the terminal. Never paint a background other than the
  selected row's.
- Revisions never change. `tags`, `search` and `periods` are indexes that can be
  computed again from them. `uses`, `searches` and `feedback` cannot, and never
  hold the text of a query.
- What agents set is an explicit option, never a convention inside the text.
- Errors say what to do next; agents learn the tool from them.

`make` lists the commands for working on mem1. Check with `make check`, which
checks what CI does. `cmd/m1/main_test.go` runs the real command and daemon. To
try the interface on throwaway data: `make try`

`internal/screen` runs the interface in a terminal without a window. Use it from
a script with `make drive < script` (the first lines of
`internal/screen/drive/main.go` say how to write one), or in
`cmd/m1/tui_test.go`. After a change to the interface, try more random sessions:
`make stress`

After a change to what is accepted or how it is saved, try more random input:
`make fuzz`. Commit the failing input that it leaves in `testdata` along with
the fix.

To release a version, follow `RELEASING.md`.
