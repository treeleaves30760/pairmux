//go:build unix

package detect

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/journal"
	"github.com/treeleaves30760/pairmux/internal/pty"
)

// rawParkedTTY starts a program that does what an idle bash or zsh does at its
// prompt — line editor on (ICANON and ECHO off), blocked waiting for a key —
// and returns its terminal once detection has seen it that way.
//
// Seen once, not settled: for the first milliseconds after `exec sleep 60` the
// new program is still loading, off the CPU one moment and on it the next, so
// the terminal can read parked here and working on the caller's next look. A
// caller that needs the parked reading at a given moment must ask until it
// gets it.
func rawParkedTTY(t *testing.T) string {
	t.Helper()
	p, err := pty.Start(pty.Options{
		Argv: []string{"/bin/sh", "-c", "stty raw -echo && echo ready && exec sleep 60"},
		Env:  os.Environ(),
	})
	if err != nil {
		t.Fatalf("start pty: %v", err)
	}
	t.Cleanup(func() {
		_ = p.Kill()
		<-p.Exited()
		_ = p.Close()
	})
	ready := make(chan struct{})
	go func() {
		var seen strings.Builder
		buf := make([]byte, 256)
		signalled := false
		for {
			n, err := p.Read(buf) // keep draining so the program never blocks on output
			seen.Write(buf[:n])
			if !signalled && strings.Contains(seen.String(), "ready") {
				signalled = true
				close(ready)
			}
			if err != nil {
				return
			}
		}
	}()
	select {
	case <-ready:
	case <-time.After(10 * time.Second):
		t.Fatal("the raw-mode program never started")
	}
	tty := p.TTY()
	deadline := time.Now().Add(10 * time.Second)
	for !(ReadTTYState(tty).RawInput() && ReadFgWait(tty) == FgParked) {
		if time.Now().After(deadline) {
			t.Fatalf("terminal %q never read as raw and parked: %+v %v", tty, ReadTTYState(tty), ReadFgWait(tty))
		}
		time.Sleep(20 * time.Millisecond)
	}
	return tty
}

// idlePrompt writes a shell prompt that has been on screen, untouched, for
// longer than any quiet threshold — an idle shell an agent is about to use.
func idlePrompt(t *testing.T, j *journal.Journal) {
	t.Helper()
	writeRawFile(t, j, []byte("bash-5.2$ "))
	old := time.Now().Add(-30 * time.Second)
	if err := os.Chtimes(j.RawPath(), old, old); err != nil {
		t.Fatal(err)
	}
}

// TestRunIgnoresThePromptItTypedAt is the TestTUIFitsAFullScreenProgram flake
// (`run sh "stty size"` answered awaiting-input with no output on a loaded CI
// runner), pinned without timing: run types its command and polls at once, so
// on a busy machine its first poll can come before the shell has echoed a
// byte. The journal then still ends at the idle prompt, which a raw-mode line
// editor holds parked and quiet — what the inferred-prompt branch looks for.
// That prompt is the shell before the command, not a question the command
// asked, so run must keep waiting rather than report awaiting-input.
func TestRunIgnoresThePromptItTypedAt(t *testing.T) {
	tty := rawParkedTTY(t)
	j := mustOpen(t)
	idlePrompt(t, j)

	// The setup does reach the branch in question: an idle line editor alone
	// classifies as an inferred raw-mode prompt. Asked until it does rather
	// than once: a single look can land on the program's start-up (see
	// rawParkedTTY), which on a loaded machine failed this check, not the
	// behaviour below. The waits after it never ask Classify while the guard
	// holds, so what they prove does not depend on when this one succeeded.
	for deadline := time.Now().Add(10 * time.Second); ; {
		st, p := Classify(j, core.StatusRunning, core.ModeHooks, tty)
		if st == core.StatusAwaitingInput && p.Raw {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("precondition: Classify = %v %+v, want an inferred raw prompt", st, p)
		}
		time.Sleep(10 * time.Millisecond)
	}

	from := j.Size() // the command was typed here; nothing has come back yet
	for _, wait := range []struct {
		name string
		run  func() (RunResult, error)
	}{
		{"sentinel", func() (RunResult, error) {
			return WaitCommand(j, from, core.ModeSentinel, false, 300*time.Millisecond, 20*time.Millisecond, tty)
		}},
		{"hooks", func() (RunResult, error) {
			return WaitCommandCorrelated(j, from, 300*time.Millisecond, 20*time.Millisecond, true, tty)
		}},
	} {
		res, err := wait.run()
		if err != nil {
			t.Fatalf("%s: %v", wait.name, err)
		}
		if res.Outcome != OutcomeTimeout {
			t.Fatalf("%s: %+v, want a timeout: the shell has not reacted to the command yet", wait.name, res)
		}
	}
}

// TestRunStillReportsAPromptItsCommandShows keeps the other half: once the
// command has produced output, a raw-mode program that then sits parked and
// quiet is still reported as waiting for input.
func TestRunStillReportsAPromptItsCommandShows(t *testing.T) {
	tty := rawParkedTTY(t)
	j := mustOpen(t)
	idlePrompt(t, j)
	from := j.Size()
	appendRaw(t, j, []byte("less notes.txt\r\n\x1b[?1049hnotes body\r\n:"))
	old := time.Now().Add(-30 * time.Second)
	if err := os.Chtimes(j.RawPath(), old, old); err != nil {
		t.Fatal(err)
	}
	for _, wait := range []struct {
		name string
		run  func() (RunResult, error)
	}{
		{"sentinel", func() (RunResult, error) {
			return WaitCommand(j, from, core.ModeSentinel, false, 10*time.Second, 20*time.Millisecond, tty)
		}},
		{"hooks", func() (RunResult, error) {
			return WaitCommandCorrelated(j, from, 10*time.Second, 20*time.Millisecond, true, tty)
		}},
	} {
		res, err := wait.run()
		if err != nil {
			t.Fatalf("%s: %v", wait.name, err)
		}
		if res.Outcome != OutcomeAwaitingInput {
			t.Fatalf("%s: %+v, want awaiting-input", wait.name, res)
		}
	}
}

// echoOffTTY starts a program that does what `read -s` does: canonical input
// with echo off, blocked on a read. It returns the terminal once detection
// sees that discipline.
func echoOffTTY(t *testing.T) string {
	t.Helper()
	p, err := pty.Start(pty.Options{
		Argv: []string{"/bin/sh", "-c", "stty -echo icanon && echo ready && exec sleep 60"},
		Env:  os.Environ(),
	})
	if err != nil {
		t.Fatalf("start pty: %v", err)
	}
	t.Cleanup(func() {
		_ = p.Kill()
		<-p.Exited()
		_ = p.Close()
	})
	go func() {
		buf := make([]byte, 256)
		for {
			if _, err := p.Read(buf); err != nil {
				return
			}
		}
	}()
	tty := p.TTY()
	deadline := time.Now().Add(10 * time.Second)
	for !ReadTTYState(tty).Secret() {
		if time.Now().After(deadline) {
			t.Fatalf("terminal %q never read as echo-off canonical: %+v", tty, ReadTTYState(tty))
		}
		time.Sleep(20 * time.Millisecond)
	}
	return tty
}

// TestRunReportsASilentSecretRead: a command that prints nothing of its own
// and reads with echo off (`read -s x`) is still reported awaiting-input, as a
// secret prompt. What the terminal showed after the command was typed is the
// shell's echo of the command line itself, which is all promptCheckDue asks
// for; the line discipline then settles the rest once the settle period has
// passed. Hooks and sentinel paths alike.
func TestRunReportsASilentSecretRead(t *testing.T) {
	tty := echoOffTTY(t)
	for _, wait := range []struct {
		name string
		run  func(j *journal.Journal, from int64) (RunResult, error)
	}{
		{"sentinel", func(j *journal.Journal, from int64) (RunResult, error) {
			return WaitCommand(j, from, core.ModeSentinel, false, 10*time.Second, 20*time.Millisecond, tty)
		}},
		{"hooks", func(j *journal.Journal, from int64) (RunResult, error) {
			return WaitCommandCorrelated(j, from, 10*time.Second, 20*time.Millisecond, true, tty)
		}},
	} {
		j := mustOpen(t)
		idlePrompt(t, j)
		from := j.Size()
		appendRaw(t, j, []byte("read -s x\r\n")) // the echo, then nothing at all
		start := time.Now()
		res, err := wait.run(j, from)
		if err != nil {
			t.Fatalf("%s: %v", wait.name, err)
		}
		if res.Outcome != OutcomeAwaitingInput || !res.Prompt.Secret() {
			t.Fatalf("%s: %+v, want a secret awaiting-input", wait.name, res)
		}
		if took := time.Since(start); took < refineQuiet-50*time.Millisecond {
			t.Fatalf("%s: reported after %s, inside the settle period", wait.name, took)
		}
	}
}
