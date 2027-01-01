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
  computed again from them.
- What agents set is an explicit option, never a convention inside the text.
- Errors say what to do next; agents learn the tool from them.

Check with `go vet ./... && go test ./...`. `cmd/m1/main_test.go` runs the real
command and daemon. To try the interface on throwaway data:
`MEM1_DIR=$(mktemp -d) go run ./cmd/m1`

`internal/screen` runs the interface in a terminal without a window. Use it from
a script with `go run ./internal/screen/drive` (its first lines say how), or in
`cmd/m1/tui_test.go`. After a change to the interface, try more random sessions:
`go test ./cmd/m1 -run Stress -seeds 40`

After a change to what is accepted or how it is saved, try more random input:
`go test ./internal/memory -fuzz FuzzValidity -fuzztime 1m` and
`go test ./internal/store -fuzz FuzzStore -fuzztime 1m`. Commit the failing
input that they leave in `testdata` along with the fix.
