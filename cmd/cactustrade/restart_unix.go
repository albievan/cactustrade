//go:build !windows

package main

import (
	"os"
	"syscall"
)

// startProgram replaces this process with exe (Linux, macOS): the same pid, terminal, log
// and service manager (systemd, launchd). It only returns when that fails. A variable so
// tests do not replace themselves.
var startProgram = func(exe string, args []string) error {
	return syscall.Exec(exe, append([]string{exe}, args...), os.Environ())
}
