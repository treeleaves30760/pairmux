//go:build integration

// run's settlement of a command an earlier run timed out on. Shares the
// harness (TestMain, pmx, newEnv, ...) with the other files.
package integration

import (
	"os/exec"
	"strings"
	"testing"
	"time"
)

// TestRunAcceptsAfterATimedOutCommandFinishes: run on a terminal that has sat
// at its prompt, and run after a command an earlier run timed out on. In the
// second case run timed out into running,
// the command finished, and the terminal has sat at its prompt for longer than
// the raw-mode prompt heuristic's two seconds. peek says idle, so the next run
// must be accepted — every time, not only the first.
//
// The path that used to refuse needs a shell that emits no command-start (C)
// mark: macOS's bash 3.2 never does. Bash 4.4 and later emit it from PS0, so
// the test clears PS0 first; the shell then behaves like bash 3.2 here on any
// version, and the test means the same on a Linux runner.
func TestRunAcceptsAfterATimedOutCommandFinishes(t *testing.T) {
	e := newEnv(t, bashShell)
	if out, err := exec.Command(bashShell, "--version").Output(); err == nil {
		t.Logf("%s", strings.SplitN(string(out), "\n", 2)[0])
	}
	pmx(t, e, "new", "--name", "t1")
	if env, _ := pmx(t, e, "run", "t1", "PS0=", "--timeout", "10s"); env.Status != "done" {
		t.Fatalf("clearing PS0: %+v", env)
	}

	// A run typed into a terminal that has sat at its prompt past the same
	// threshold must wait for the command, not report the idle prompt it was
	// typed at as a question (the wait's first poll used to see the old silence).
	for i := 1; i <= 3; i++ {
		time.Sleep(2500 * time.Millisecond)
		env, code := pmx(t, e, "run", "t1", "echo fresh", "--timeout", "10s")
		if code != 0 || env.Status != "done" || !strings.Contains(env.Output, "fresh") {
			t.Fatalf("round %d: run on a terminal idle for 2.5s: code=%d env=%+v err=%+v", i, code, env, env.Error)
		}
	}

	for i := 1; i <= 3; i++ {
		if env, _ := pmx(t, e, "run", "t1", "sleep 0.3; echo late", "--timeout", "100ms"); env.Status != "running" {
			t.Fatalf("round %d: run should have timed out into running: %+v", i, env)
		}
		time.Sleep(3 * time.Second) // finished, and quiet past the 2s raw-mode threshold
		if env, _ := pmx(t, e, "peek", "t1"); env.Status != "idle" {
			t.Fatalf("round %d: peek = %q, want idle", i, env.Status)
		}
		env, code := pmx(t, e, "run", "t1", "echo accepted", "--timeout", "10s")
		if code != 0 || env.Status != "done" || !strings.Contains(env.Output, "accepted") {
			t.Fatalf("round %d: run after the timed-out command finished: code=%d env=%+v err=%+v", i, code, env, env.Error)
		}
	}
}
