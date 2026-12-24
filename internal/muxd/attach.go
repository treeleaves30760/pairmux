package muxd

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"sync"
	"syscall"
)

// PrefixKey is the attach prefix, Ctrl-b, the same key tmux uses: Ctrl-b d
// detaches and Ctrl-b Ctrl-b types a literal Ctrl-b. Keeping tmux's binding
// means the handoff instructions pairmux already gives stay correct.
const PrefixKey = 0x02

// enterSeq puts the human's terminal on its alternate screen for the attach,
// so their own scrollback is untouched; the server's first frame redraws the
// pane onto it.
const enterSeq = "\x1b[?1049h\x1b[H\x1b[2J"

// leaveSeq undoes every mode a program in the pane may have switched on in
// the human's terminal — cursor and keypad modes, bracketed paste, mouse,
// focus, colour-scheme and size reporting, scroll region, attributes, charset —
// then returns to the normal screen. The keyboard protocols are not here
// because none reaches the human's terminal (see internal/vt).
const leaveSeq = "\x1b[0m\x1b[r\x1b[?25h\x1b[?1l\x1b>\x1b[?2004l" +
	"\x1b[?1000l\x1b[?1002l\x1b[?1003l\x1b[?1005l\x1b[?1006l\x1b[?1015l" +
	"\x1b[?1004l\x1b[?2031l\x1b[?2048l\x1b[?7h\x1b[4l\x1b[0 q\x1b(B\x1b[?1049l"

// AttachResult says how an attach ended.
type AttachResult struct {
	Detached bool   // the human asked to detach
	Manager  bool   // continue in the session manager
	Message  string // why the attach ended otherwise (e.g. the program exited)
}

// terminal is the human's terminal in raw mode.
type terminal interface {
	read(p []byte) (int, error)
	write(p []byte)
	size() (cols, rows int)
	watchResize(func(cols, rows int)) (stop func())
	restore()
}

// Attach connects this process's terminal to paneID until the human detaches
// or the pane's program exits. The pane takes the terminal's size while
// attached.
func Attach(socket, paneID string) (AttachResult, error) {
	return AttachWith(socket, paneID, AttachOptions{})
}

// AttachWith is Attach with options (see AttachOptions).
func AttachWith(socket, paneID string, opt AttachOptions) (AttachResult, error) {
	if opt.Stream {
		if opt.IgnoreSize {
			return AttachResult{}, errors.New("attach: a stream client sizes the terminal; it cannot ignore its size")
		}
		return attachStreamTerminal(socket, paneID)
	}
	conn, err := New(socket).dial()
	if err != nil {
		return AttachResult{}, err
	}
	defer conn.Close()

	t, err := openTerminal()
	if err != nil {
		return AttachResult{}, fmt.Errorf("attach: %w", err)
	}
	return attachInteractive(conn, t, paneID, opt)
}

func attachInteractive(conn io.ReadWriter, t terminal, paneID string, opt AttachOptions) (AttachResult, error) {
	cols, rows := t.size()
	ui := newAttachUI(t, cols, rows, opt)
	defer ui.restore()

	op := "attach"
	if opt.IgnoreSize {
		op = opAttachIgnoreSize
	}
	if err := writeMsg(conn, request{Op: op, Proto: protoVersion, Pane: paneID, Cols: cols, Rows: rows}); err != nil {
		return AttachResult{}, fmt.Errorf("attach: %w", err)
	}
	var resp response
	if err := readMsg(conn, &resp); err != nil {
		return AttachResult{}, fmt.Errorf("attach: no reply: %w", err)
	}
	if !resp.OK {
		return AttachResult{}, attachRefusal(op, resp.Error)
	}
	ui.enter()

	var wmu sync.Mutex
	send := func(typ byte, payload []byte) error {
		wmu.Lock()
		defer wmu.Unlock()
		_, err := conn.Write(encodeFrame(typ, payload))
		return err
	}
	done := make(chan AttachResult, 2)

	go func() { // server → terminal
		for {
			typ, payload, err := readFrame(conn)
			if err != nil {
				done <- AttachResult{Message: "lost the connection to the built-in multiplexer"}
				return
			}
			switch typ {
			case frameOutput:
				ui.output(payload)
			case frameExit:
				done <- AttachResult{Message: string(payload)}
				return
			}
		}
	}()

	go func() { // terminal → server
		buf := make([]byte, 4096)
		for {
			n, err := t.read(buf)
			if err != nil {
				done <- AttachResult{Message: "terminal input closed"}
				return
			}
			out, res := ui.input(buf[:n])
			if len(out) > 0 {
				if err := send(frameInput, out); err != nil {
					done <- AttachResult{Message: "lost the connection to the built-in multiplexer"}
					return
				}
			}
			if res.Detached || res.Message != "" {
				done <- res
				return
			}
		}
	}()

	stop := t.watchResize(func(c, r int) {
		ui.resize(c, r)
		_ = send(frameResize, resizePayload(c, r))
	})
	res := <-done
	stop()
	if res.Detached {
		// Record the key's result first. Closing the server side in response
		// to this frame must not race the manager request with an EOF.
		_ = send(frameDetach, nil)
	}
	return res, nil
}

// attachStreamTerminal connects this process's terminal to paneID as a stream
// client (AttachOptions.Stream): the terminal is put in raw mode and receives
// nothing but the server's output frames — no alternate screen of the
// attach's own, no reset on the way out — and every key typed is sent as is.
// It ends when the pane's program exits or this process is sent SIGINT,
// SIGTERM or SIGHUP (raw mode turns ^C into a key for the program, so these
// come from outside); the terminal's mode is restored either way.
func attachStreamTerminal(socket, paneID string) (AttachResult, error) {
	t, err := openTerminal()
	if err != nil {
		return AttachResult{}, fmt.Errorf("attach: %w", err)
	}
	var outMu sync.Mutex
	outClosed := false
	restore := func() {
		outMu.Lock()
		defer outMu.Unlock()
		if !outClosed {
			outClosed = true
			t.restore()
		}
	}
	defer restore()

	cols, rows := t.size()
	s, err := New(socket).attachStream(paneID, cols, rows)
	if err != nil {
		return AttachResult{}, err
	}
	defer s.conn.Close()

	done := make(chan AttachResult, 3)
	go func() { // server → terminal
		buf := make([]byte, 64<<10)
		for {
			n, err := s.Read(buf)
			if n > 0 {
				outMu.Lock()
				if !outClosed {
					t.write(buf[:n])
				}
				outMu.Unlock()
			}
			if err == io.EOF {
				done <- AttachResult{Message: s.Message()}
				return
			}
			if err != nil {
				done <- AttachResult{Message: "lost the connection to the built-in multiplexer"}
				return
			}
		}
	}()
	go func() { // terminal → server, verbatim
		buf := make([]byte, 4096)
		for {
			n, err := t.read(buf)
			if err != nil {
				done <- AttachResult{Message: "terminal input closed"}
				return
			}
			if _, err := s.Write(buf[:n]); err != nil {
				done <- AttachResult{Message: "lost the connection to the built-in multiplexer"}
				return
			}
		}
	}()
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(sig)
	quit := make(chan struct{})
	defer close(quit)
	go func() {
		select {
		case v := <-sig:
			done <- AttachResult{Message: "attach ended by " + v.String()}
		case <-quit:
		}
	}()

	stop := t.watchResize(func(c, r int) { _ = s.Resize(c, r) })
	res := <-done
	stop()
	restore()
	_ = s.Close() // detaches; ends the server-to-terminal goroutine
	return res, nil
}
