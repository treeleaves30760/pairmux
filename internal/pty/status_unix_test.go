//go:build darwin || linux

package pty

import (
	"io"
	"os"
	"syscall"
	"testing"
)

// Status tells an exit code from a signal, which Wait folds into 128+n.
func TestStatusTellsSignalFromCode(t *testing.T) {
	for _, tt := range []struct {
		script string
		want   Status
		wait   int
	}{
		{"exit 0", Status{Code: 0}, 0},
		{"exit 3", Status{Code: 3}, 3},
		{"exit 129", Status{Code: 129}, 129}, // a code, though it looks like 128+HUP
		{"kill -HUP $$", Status{Code: -1, Signal: int(syscall.SIGHUP)}, 128 + int(syscall.SIGHUP)},
		{"kill -KILL $$", Status{Code: -1, Signal: int(syscall.SIGKILL)}, 128 + int(syscall.SIGKILL)},
	} {
		p, err := Start(Options{Argv: shellArgv(tt.script), Env: os.Environ()})
		if err != nil {
			t.Fatal(err)
		}
		go func() { _, _ = io.Copy(io.Discard, p) }()
		code, _ := p.Wait()
		if got := p.Status(); got != tt.want || code != tt.wait {
			t.Errorf("%q: Status = %+v, Wait = %d; want %+v, %d", tt.script, got, code, tt.want, tt.wait)
		}
		p.Close()
	}
}

func TestSignalName(t *testing.T) {
	for sig, want := range map[syscall.Signal]string{
		syscall.SIGHUP: "HUP", syscall.SIGINT: "INT", syscall.SIGTERM: "TERM",
		syscall.SIGKILL: "KILL", syscall.SIGUSR1: "USR1", syscall.SIGSEGV: "SEGV",
	} {
		if got := SignalName(int(sig)); got != want {
			t.Errorf("SignalName(%d) = %q, want %q", sig, got, want)
		}
	}
	if got := SignalName(77); got != "77" {
		t.Errorf("SignalName(77) = %q, want the number", got)
	}
}
