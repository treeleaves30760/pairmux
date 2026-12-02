//go:build darwin || linux

package pty

import (
	"io"
	"os"
	"testing"
	"time"
)

// A reader that stalled past the drain bound after the program exited (and
// said so with Stalled) still gets the output waiting in the terminal; one
// that did not say so gets EOF, which is the bound working. darwin lets a
// session leader finish exiting only once its terminal's output has been
// read, so there the situation cannot arise and the test is skipped.
func TestStalledReaderKeepsTheDrain(t *testing.T) {
	for _, stalled := range []bool{true, false} {
		p, err := Start(Options{Argv: shellArgv(`printf leftover`), Env: os.Environ()})
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		select {
		case <-p.Exited():
		case <-time.After(2 * time.Second):
			p.Kill()
			p.Close()
			t.Skip("the program does not exit while its output is unread (darwin)")
		}
		time.Sleep(drainMax + 500*time.Millisecond)
		if stalled {
			p.(DrainStaller).Stalled(start)
		}
		b := make([]byte, 64)
		n, err := p.Read(b)
		if stalled && string(b[:n]) != "leftover" {
			t.Errorf("stalled reader got %q, %v", b[:n], err)
		}
		if !stalled && (n != 0 || err != io.EOF) {
			t.Errorf("reader past the drain bound got %q, %v; want EOF", b[:n], err)
		}
		p.Close()
	}
}
