// Package api is what the daemon and its clients agree on: where the data
// lives and the JSON they exchange over the unix socket.
package api

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/gustavofsantos/mem1/internal/memory"
)

// Write is the body of POST /memories and PUT /memories/{id}.
type Write struct {
	memory.Change
	Author string `json:"author"`
	// Revision is for PUT only: fail if this is no longer the latest one.
	Revision int `json:"revision,omitempty"`
}

// Use is the body of POST /uses.
type Use struct {
	Use memory.Use `json:"use"`
	IDs []string   `json:"ids"`
}

// Error is the body of every response that is not 2xx.
type Error struct {
	Message string         `json:"error"`
	Current *memory.Memory `json:"current,omitempty"` // what an edit conflicted with
}

func (e *Error) Error() string { return e.Message }

// Health is the body of GET /health.
type Health struct {
	Build string `json:"build"`
}

// Dir returns the directory that holds everything mem1 stores.
func Dir() (string, error) {
	if dir := os.Getenv("MEM1_DIR"); dir != "" {
		return filepath.Abs(dir)
	}
	if dir := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(dir) {
		return filepath.Join(dir, "mem1"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("where the memories are is unknown: %w. Set HOME, or MEM1_DIR to their directory", err)
	}
	return filepath.Join(home, ".local", "share", "mem1"), nil
}

// Socket returns the path of the daemon's socket in dir.
func Socket(dir string) string { return filepath.Join(dir, "mem1.sock") }

// Log returns the path of the daemon's log in dir.
func Log(dir string) string { return filepath.Join(dir, "daemon.log") }

// Build identifies the running binary, so that a client can tell when the
// daemon was started from a different one.
func Build() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	info, err := os.Stat(exe)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%d-%d", info.Size(), info.ModTime().UnixNano())
}
