# Working on mem1

- No network, ever: no listener but the unix socket, no client to any host.
- Never write the text of a post, a query or a draft to the log.
- Only the daemon opens the database. The CLI and the TUI use `internal/client`.
- One way to do each thing. Before adding a command, flag or key, look for
  what it could replace.
- Code, commands and interface text are in plain English.
- Colors come from the terminal. Never paint a background other than the
  selected row's.
- Errors say what to do next; agents learn the tool from them.

Check with `go vet ./... && go test ./...`. `main_test.go` runs the real
command and daemon. To try the interface on throwaway data:
`MEM1_DIR=$(mktemp -d) go run .`
