//go:build windows

package main

import (
	"context"
	"os"
	"os/exec"
)

// startProgram starts exe as a new process in this console (Windows cannot replace a running
// process); this one then exits. It returns once exe has started. A variable so tests can
// stand in for it.
var startProgram = func(exe string, args []string) error {
	cmd := exec.CommandContext(context.Background(), exe, args...) // never cancelled: the child outlives us
	cmd.Stdin, cmd.Stdout, cmd.Stderr, cmd.Env = os.Stdin, os.Stdout, os.Stderr, os.Environ()
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
