//go:build darwin || linux

package pty

import (
	"io"
	"os"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestDrainEndsDespiteAChattyLeftoverJob(t *testing.T) {
	// The shell exits at once, leaving a background job that ignores SIGHUP
	// and keeps writing for ~4s. EOF must not wait for the job. Both darwin
	// and Linux hang up the terminal when its session leader exits, so the
	// job's writes fail and EOF comes promptly; drainMax is the backstop for
	// output that would otherwise keep arriving.
	script := `(trap '' HUP; i=0; while [ $i -lt 400 ]; do echo spam; sleep 0.01; i=$((i+1)); done) & exit 0`
	p, err := Start(Options{Argv: shellArgv(script), Env: os.Environ()})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	start := time.Now()
	readAll(t, p, 10*time.Second)
	if took := time.Since(start); took > drainMax+time.Second {
		t.Fatalf("drain took %s; want it bounded near %s", took, drainMax)
	}
}

// TestKilledWaitsForTheGroupsSIGKILL: a group member that ignores SIGHUP
// outlives the program; Killed closes only once SIGKILL has been sent, after
// killGrace, and the member is gone then. A group that dies of the hang-up
// closes Killed at once.
func TestKilledWaitsForTheGroupsSIGKILL(t *testing.T) {
	pidFile := t.TempDir() + "/child.pid"
	script := `(trap '' HUP; while :; do sleep 0.05; done) & echo $! >'` + pidFile + `'; wait`
	p, err := Start(Options{Argv: shellArgv(script), Env: os.Environ()})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	go func() { _, _ = io.Copy(io.Discard, p) }()
	var child int
	deadline := time.Now().Add(5 * time.Second)
	for child == 0 && time.Now().Before(deadline) {
		if b, err := os.ReadFile(pidFile); err == nil {
			child, _ = strconv.Atoi(strings.TrimSpace(string(b)))
		}
		time.Sleep(10 * time.Millisecond)
	}
	if child == 0 {
		t.Fatal("the background child never recorded its pid")
	}
	start := time.Now()
	_ = p.Kill()
	select {
	case <-p.Killed():
	case <-time.After(killGrace + 3*time.Second):
		t.Fatal("Killed did not close")
	}
	if took := time.Since(start); took < killGrace-100*time.Millisecond {
		t.Fatalf("Killed closed after %s, before the SIGKILL was due (%s)", took, killGrace)
	}
	deadline = time.Now().Add(2 * time.Second)
	for syscall.Kill(child, 0) == nil && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if syscall.Kill(child, 0) == nil {
		_ = syscall.Kill(child, syscall.SIGKILL)
		t.Fatal("the SIGHUP-ignoring child survived Kill")
	}

	q, err := Start(Options{Argv: shellArgv(`sleep 30`), Env: os.Environ()})
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	go func() { _, _ = io.Copy(io.Discard, q) }()
	start = time.Now()
	_ = q.Kill()
	select {
	case <-q.Killed():
	case <-time.After(killGrace):
		t.Fatal("Killed waited for the grace period although the group died of SIGHUP")
	}
	if took := time.Since(start); took > time.Second {
		t.Fatalf("Killed took %s for a group that died of SIGHUP", took)
	}
}

func TestStartEmptyEnvDoesNotInherit(t *testing.T) {
	t.Setenv("PMX_PTY_SECRET", "leaked")
	for name, env := range map[string][]string{"empty": {}, "nil": nil} {
		t.Run(name, func(t *testing.T) {
			p, err := Start(Options{Argv: []string{"/usr/bin/env"}, Env: env})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			out := readAll(t, p, 5*time.Second)
			if strings.Contains(out, "PMX_PTY_SECRET") {
				t.Fatalf("Env=%v inherited parent environment: %q", env, out)
			}
		})
	}
}
