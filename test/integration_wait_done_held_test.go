//go:build integration

// wait --done --idle on a command that finished unobserved, on a shell that
// writes no command-start (C) mark. Shares the harness with the other files.
package integration

import (
	"strings"
	"testing"
	"time"
)

// TestWaitDoneIdleSeesAnUnobservedCompletion: run times out into running, the
// command finishes while nothing is listening, and the terminal sits quiet at
// its prompt for longer than --idle. wait --done --idle must then report the
// completion, as it does on zsh — not idle, which used to win on bash 3.2
// because its C-less completion mark is held for a grace period and the idle
// check in the same poll saw the quiet prompt first. The completion is then
// reported, so a following wait --done waits for the next command.
//
// Bash 4.4 and later write C from PS0, so PS0 is cleared first: the shell then
// behaves like macOS's bash 3.2 on any version (see
// TestRunAcceptsAfterATimedOutCommandFinishes).
func TestWaitDoneIdleSeesAnUnobservedCompletion(t *testing.T) {
	for _, shell := range []string{bashShell, "/bin/zsh"} {
		t.Run(shell, func(t *testing.T) {
			e := newEnv(t, shell)
			pmx(t, e, "new", "--name", "t1")
			if shell == bashShell {
				if env, _ := pmx(t, e, "run", "t1", "PS0=", "--timeout", "10s"); env.Status != "done" {
					t.Fatalf("clearing PS0: %+v", env)
				}
			}
			for i := 1; i <= 3; i++ {
				if env, _ := pmx(t, e, "run", "t1", "sleep 0.3; echo late", "--timeout", "100ms"); env.Status != "running" {
					t.Fatalf("round %d: run should have timed out into running: %+v", i, env)
				}
				time.Sleep(2 * time.Second) // finished, and quiet past --idle
				env, code := pmx(t, e, "wait", "t1", "--done", "--idle", "800", "--timeout", "5s")
				if code != 0 || env.Status != "done" || !strings.Contains(env.Output, "late") {
					t.Fatalf("round %d: wait --done --idle 800: code=%d env=%+v, want done with the output", i, code, env)
				}
				if env, _ := pmx(t, e, "wait", "t1", "--done", "--timeout", "1s"); env.Status != "timeout" {
					t.Fatalf("round %d: following wait --done: %+v, want timeout — the completion was reported", i, env)
				}
			}
		})
	}
}
