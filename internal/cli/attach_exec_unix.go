//go:build unix

package cli

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"github.com/treeleaves30760/pairmux/internal/output"
	"github.com/treeleaves30760/pairmux/internal/tmux"
)

// execTmuxAttach replaces this process with a tmux client on the pairmux
// session; on success nothing after it runs and the human sees a full-screen
// tmux (so nothing is printed first).
//
// With quiet, tmux runs as a child instead, with its standard output (where
// it prints "[detached (from session …)]" as it exits) discarded: it draws on
// the terminal through its standard input, so the screen is unaffected. Its
// errors still reach standard error.
func (c *Ctx) execTmuxAttach(opt attachOpts) int {
	tmuxPath, err := exec.LookPath("tmux")
	if err != nil {
		return c.fail(output.CodeTmux, "tmux not found on PATH: "+err.Error(), "install tmux >= 3.2, or use PAIRMUX_BACKEND=builtin")
	}
	t := tmux.New(c.Mux.SocketName())
	// A popup runs in the tmux server's environment and working directory.
	// Resolve both paths here, while they still belong to this invocation.
	exe, exeErr := os.Executable()
	dir, dirErr := filepath.Abs(c.StateDir)
	// The hint and the menu belong to the session and the server, so every
	// attached client shares them: a --quiet attach leaves them as they are
	// rather than taking them away from the others. Only the explicit
	// PAIRMUX_ATTACH_HINT=0 removes what an earlier attach installed.
	if exeErr == nil && dirErr == nil {
		switch {
		case opt.hint():
			t.PrepareAttach(true, exe, dir)
		case opt.hintOff():
			t.PrepareAttach(false, exe, dir)
		}
	}
	argv := t.AttachArgv()
	if opt.ignoreSize {
		argv = t.AttachArgvIgnoreSize()
	}
	if opt.quiet {
		cmd := exec.Command(tmuxPath, argv[1:]...)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, nil, os.Stderr
		if err := cmd.Run(); err != nil {
			var ee *exec.ExitError
			if errors.As(err, &ee) && ee.ExitCode() > 0 {
				return ee.ExitCode() // tmux has said why on standard error
			}
			return c.fail(output.CodeTmux, "tmux attach: "+err.Error(), "pairmux ls")
		}
		return 0
	}
	if err := syscall.Exec(tmuxPath, argv, os.Environ()); err != nil {
		return c.fail(output.CodeTmux, "exec tmux attach: "+err.Error(), "pairmux ls")
	}
	return 0 // unreachable: a successful Exec has replaced this process
}
