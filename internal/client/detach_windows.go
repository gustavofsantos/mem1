package client

import "syscall"

// detached starts the daemon without a console and outside the caller's
// process group: DETACHED_PROCESS | CREATE_NEW_PROCESS_GROUP.
var detached = &syscall.SysProcAttr{CreationFlags: 0x00000008 | syscall.CREATE_NEW_PROCESS_GROUP}
