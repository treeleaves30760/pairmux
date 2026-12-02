//go:build integration

package conformance

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/mux"
)

const streamOnWindows = "ConPTY re-renders the program's output, so its bytes are not compared (unverified)"

// collect reads a stream until it ends and returns what it has read so far.
func collect(s mux.Stream) func() []byte {
	var mu sync.Mutex
	var buf bytes.Buffer
	go func() {
		b := make([]byte, 4096)
		for {
			n, err := s.Read(b)
			mu.Lock()
			buf.Write(b[:n])
			mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	return func() []byte {
		mu.Lock()
		defer mu.Unlock()
		return append([]byte(nil), buf.Bytes()...)
	}
}

// TestNewWindowHoldOutput — NewWindowReq.HoldOutput.
//
// Contract: a backend either starts the program and processes none of its
// output until the first sizing attach — PaneInfo.Held is true until then and
// false once the attach is answered, the journal stays empty and the screen
// blank; a stream client attaching then gets the output as the
// program wrote it, with no rendering of a screen that had already been
// drawn; and a held pane can be killed — or refuses with
// ErrHoldOutputUnsupported and creates nothing (deviation hold-output: tmux
// refuses).
func TestNewWindowHoldOutput(t *testing.T) {
	unixOnly(t, streamOnWindows)
	eachBackend(t, func(t *testing.T, e *endpoint) {
		p, err := e.tryCreate(t, "held", fixture("print", hexArg("HELD-OUTPUT")), func(o *createOpts) { o.hold = true })
		differ(t, e, "hold-output", "NewWindow holding its output", errClass(err), "ErrHoldOutputUnsupported", "nil")
		if err != nil {
			panes, lerr := e.m.ListManaged()
			same(t, e, "panes after a refused hold", fmt.Sprint(len(panes), lerr), "0 <nil>")
			return
		}
		info, ok := e.listed(t, p.id)
		same(t, e, "listed held", fmt.Sprint(ok, info.Held), "true true")
		time.Sleep(500 * time.Millisecond)
		data, _ := os.ReadFile(p.journal)
		same(t, e, "journal of a held pane", string(data), "")
		screen, err := e.m.CapturePane(p.id, 0)
		same(t, e, "screen of a held pane", fmt.Sprint(strings.TrimSpace(screen), " ", err), " <nil>")
		// The output was held, not merely not printed yet: the stream gets
		// it exactly, which a pane that had processed it would not send (a
		// late stream client is first sent a rendering of the screen).
		st, err := mux.AttachStream(e.m, p.id, 80, 24)
		if err != nil {
			t.Fatalf("AttachStream: %v", err)
		}
		info, ok = e.listed(t, p.id)
		same(t, e, "listed held once a stream client attached", fmt.Sprint(ok, info.Held), "true false")
		got := collect(st)
		waitFor(t, waitLong, "the held output on the stream", func() (bool, string) {
			return len(got()) >= len("HELD-OUTPUT"), fmt.Sprintf("%q", got())
		})
		same(t, e, "held output on the stream", string(got()), "HELD-OUTPUT")
		st.Close()

		held := e.create(t, "held2", fixture("sleep"), func(o *createOpts) { o.hold = true })
		if _, ok := e.listed(t, held.id); !ok {
			t.Fatalf("held pane %s not listed", held.id)
		}
		if err := e.m.KillWindowOf(held.id); err != nil {
			t.Fatalf("KillWindowOf a held pane: %v", err)
		}
		e.waitUnlisted(t, held.id)
	})
}

// TestAttachStream — mux.StreamAttacher (pairmux attach --stream).
//
// Contract: on the built-in backend a stream client attached to a held pane
// receives the program's output from its first byte, exactly as written —
// an alternate screen switch included — and counts as attached; tmux does
// not implement it and mux.AttachStream returns ErrStreamAttachUnsupported
// (deviation attach-stream).
func TestAttachStream(t *testing.T) {
	unixOnly(t, streamOnWindows)
	eachBackend(t, func(t *testing.T, e *endpoint) {
		const out = "first\x1b[?1049hon the alternate screen\x1b[?1049lback"
		var p *pane
		if e.builtin() {
			p = e.create(t, "stream", fixture("print", hexArg(out)), func(o *createOpts) { o.hold = true })
		} else {
			p = e.create(t, "stream", fixture("sleep"))
		}
		s, err := mux.AttachStream(e.m, p.id, 80, 24)
		differ(t, e, "attach-stream", "AttachStream", errClass(err), "ErrStreamAttachUnsupported", "nil")
		if err != nil {
			return
		}
		got := collect(s)
		waitFor(t, waitLong, "the program's output on the stream", func() (bool, string) {
			return len(got()) >= len(out), fmt.Sprintf("%q", got())
		})
		same(t, e, "stream bytes", string(got()), out)
		n, _, err := e.m.PaneAudience(p.id)
		same(t, e, "audience with a stream client", fmt.Sprint(n, err), "1 <nil>")
		if err := s.Close(); err != nil && err != io.EOF {
			t.Logf("close: %v", err)
		}
		waitFor(t, waitLong, "the stream client to leave", func() (bool, string) {
			n, _, err := e.m.PaneAudience(p.id)
			return err == nil && n == 0, fmt.Sprint(n, err)
		})
	})
}
