//go:build !windows

package client

import "syscall"

// detached starts the daemon in its own session, so that closing the
// terminal or stopping an agent's command does not stop it.
var detached = &syscall.SysProcAttr{Setsid: true}
