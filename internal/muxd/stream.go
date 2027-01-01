package muxd

import (
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"github.com/treeleaves30760/pairmux/internal/mux"
	"github.com/treeleaves30760/pairmux/internal/pty"
)

// A stream client (pairmux attach --stream) receives the program's output as
// a stream and is never sent a rendering of the screen in place of it, so a
// consumer that scans the bytes — a secret scrubber feeding a shared page —
// sees what the program wrote, contiguous, as it would on a pty of its own:
//
//   - Its bytes are vt.Screen.FeedStream's stream output: the filter a
//     sizing client gets (queries answered and removed, the modes that would
//     break a terminal removed), except that alternate screen switches and
//     RIS pass through as written instead of becoming a Render.
//   - It is never redrawn: not on attach (except the one synchronisation
//     frame below), not when the pane is resized, and not when it falls
//     behind. A client whose backlog would pass streamBacklog stalls the
//     pane's reader instead (waitRoom): nothing is dropped, and the program
//     blocks once the OS buffer between it and the server is full.
//   - It sizes the pane exactly as a plain attach does, and counts as
//     attached wherever attached clients are counted (send's warning,
//     PaneAudience, a TUI's fit).
//
// The synchronisation frame: a stream client that attaches after the pane
// has read output from its program is first sent ESC[?1049h when the
// alternate screen is active, then one Render of the screen. That frame is
// the only rendering a stream client is ever sent; one that attaches before
// any output was read (a held terminal, new-window-held) is sent nothing, and
// its stream begins with the program's first byte.
const (
	opAttachStream  = "attach-stream"
	opNewWindowHeld = "new-window-held"
)

// opServerEnv reads one variable of the server's own environment.
const opServerEnv = "server-env"

// streamBacklog bounds the output queued for one stream client before the
// pane stops reading its program's output. A variable so tests can lower it.
var streamBacklog = clientBacklog

// ErrStreamUnsupported reports a built-in server, started by an older
// pairmux, that does not know stream attaches.
var ErrStreamUnsupported = errors.New("the running built-in multiplexer is from an older pairmux and cannot attach a stream client (--stream)")

// streamClients counts the attached stream clients; p.mu must be held.
func (p *pane) streamClients() int {
	n := 0
	for c := range p.clients {
		if c.stream {
			n++
		}
	}
	return n
}

// offer queues frame for a stream client if its backlog has room for it (an
// empty backlog always has), or unconditionally with force, and reports
// whether it was queued. A client that is closing takes nothing and reports
// true: there is nobody to wait for. Called with or without the pane's mu.
func (c *client) offer(frame []byte, force bool) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.ending {
		return true
	}
	if !force && c.bytes > 0 && c.bytes+len(frame) > streamBacklog {
		return false
	}
	c.pending = append(c.pending, frame)
	c.bytes += len(frame)
	c.cond.Signal()
	return true
}

// signalDrained wakes a pane waiting for room in this client's backlog.
func (c *client) signalDrained() {
	select {
	case c.drained <- struct{}{}:
	default:
	}
}

// waitRoom blocks the pane's reader — never holding p.mu, so every other
// operation on the pane goes on — until frame fits into the stream client's
// backlog or the client is gone. Once the pane is being killed, or the
// server is shutting down, frame is queued at once instead: what is left to
// read is bounded by the OS buffer, and the pane must be able to finish.
func (p *pane) waitRoom(c *client, frame []byte) {
	start := time.Now()
	for !c.offer(frame, false) {
		select {
		case <-c.drained:
		case <-p.unstall:
			c.offer(frame, true)
			return
		}
	}
	if ds, ok := p.pty.(pty.DrainStaller); ok {
		ds.Stalled(start)
	}
}

// stopBackpressure prepares a pane for its kill: it ends every present and
// future waitRoom, and a hold, so its reader drains whatever is left. A held
// program blocked on a full terminal must have its output read to end: on
// darwin a process cannot finish exiting while output it wrote to its
// terminal is unread, so waiting for its exit before reading would wait out
// the kill's whole bound.
func (p *pane) stopBackpressure() {
	p.unstallOnce.Do(func() { close(p.unstall) })
	p.mu.Lock()
	p.releaseHoldLocked()
	p.mu.Unlock()
}

// holdBuffer bounds the output a held pane reads ahead and keeps (readHeld).
var holdBuffer = clientBacklog

// readHeld is the reader of a held pane (new-window-held). Until the first
// sizing client attaches (releaseHoldLocked) or the program exits, what the
// program writes is read from the terminal and kept, untouched: nothing
// reaches the journal, the screen or any client, and no query is answered.
// Past holdBuffer bytes it stops reading, so the program blocks once the OS
// buffer is full too. On release the kept output is processed in order, with
// the releasing client already registered, then reading goes on as usual.
//
// A kill or the server's shutdown releases it too (stopBackpressure).
//
// The output is read ahead rather than left in the terminal because on darwin
// a program that exits waits until the output it left in its terminal has
// been read: a held program could not otherwise end, and its end is one of
// the things that release it.
func (p *pane) readHeld() {
	type chunk struct {
		b   []byte
		err error
	}
	ch := make(chan chunk)
	go func() { // the pane's only pty reader from here on
		buf := make([]byte, 64<<10)
		for {
			n, err := p.pty.Read(buf)
			ch <- chunk{append([]byte(nil), buf[:n]...), err}
			if err != nil {
				return
			}
		}
	}()
	var kept [][]byte
	size, limit := 0, holdBuffer
	var end error
	for released := false; !released; {
		in := ch
		if size >= limit || end != nil {
			in = nil // stop reading: the program blocks on a full buffer
		}
		select {
		case c := <-in:
			if len(c.b) > 0 {
				kept = append(kept, c.b)
				size += len(c.b)
			}
			end = c.err
		case <-p.hold:
			released = true
		case <-p.pty.Exited():
			released = true
		}
	}
	p.mu.Lock()
	p.releaseHoldLocked()
	p.mu.Unlock()
	for _, b := range kept {
		p.output(b)
	}
	for end == nil {
		c := <-ch
		if len(c.b) > 0 {
			p.output(c.b)
		}
		end = c.err
	}
	p.logReadErr(end)
}

// releaseHoldLocked lets a held pane's reader start, once and for good; p.mu
// must be held.
func (p *pane) releaseHoldLocked() {
	if p.held {
		p.held = false
		close(p.hold)
	}
}

// syncFrameLocked is the one rendering a stream client is sent, when it
// attaches to a pane that has already read output (see the package comment
// above); nil when it has not. p.mu must be held.
func (p *pane) syncFrameLocked() []byte {
	if !p.readAny {
		return nil
	}
	var b []byte
	if p.scr.Modes().AltScreen {
		b = append(b, "\x1b[?1049h"...)
	}
	return encodeFrame(frameOutput, append(b, p.scr.Render()...))
}

// Stream is a stream client's connection (mux.Stream).
type Stream struct {
	conn net.Conn
	wmu  sync.Mutex
	rbuf []byte
	msg  string
	err  error
}

var _ mux.Stream = (*Stream)(nil)
var _ mux.StreamAttacher = (*Client)(nil)

// AttachStream attaches to paneID as a stream client of size cols x rows;
// see mux.StreamAttacher. A server started by an older pairmux refuses it:
// ErrStreamUnsupported, which also matches mux.ErrStreamAttachUnsupported.
func (c *Client) AttachStream(paneID string, cols, rows int) (mux.Stream, error) {
	s, err := c.attachStream(paneID, cols, rows)
	if err != nil {
		return nil, err
	}
	return s, nil
}

func (c *Client) attachStream(paneID string, cols, rows int) (*Stream, error) {
	conn, err := c.dial()
	if err != nil {
		return nil, err
	}
	_ = conn.SetDeadline(time.Now().Add(callTimeout))
	if err := writeMsg(conn, request{Op: opAttachStream, Proto: protoVersion, Pane: paneID, Cols: cols, Rows: rows}); err != nil {
		conn.Close()
		return nil, fmt.Errorf("attach: %w", err)
	}
	var resp response
	if err := readMsg(conn, &resp); err != nil {
		conn.Close()
		return nil, fmt.Errorf("attach: no reply: %w", err)
	}
	if !resp.OK {
		conn.Close()
		return nil, attachRefusal(opAttachStream, resp.Error)
	}
	_ = conn.SetDeadline(time.Time{})
	return &Stream{conn: conn}, nil
}

// Read returns the pane's output. It returns io.EOF once the pane is gone
// (Message says why) and another error if the connection is lost.
func (s *Stream) Read(b []byte) (int, error) {
	for len(s.rbuf) == 0 {
		if s.err != nil {
			return 0, s.err
		}
		typ, payload, err := readFrame(s.conn)
		if err != nil {
			s.err = fmt.Errorf("lost the connection to the built-in multiplexer: %w", err)
			return 0, s.err
		}
		switch typ {
		case frameOutput:
			s.rbuf = payload
		case frameExit:
			s.msg, s.err = string(payload), io.EOF
		}
	}
	n := copy(b, s.rbuf)
	s.rbuf = s.rbuf[n:]
	return n, nil
}

// Message is why the stream ended, once Read has returned io.EOF: the
// server's message (e.g. the program's exit status).
func (s *Stream) Message() string { return s.msg }

func (s *Stream) send(typ byte, payload []byte) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	_, err := s.conn.Write(encodeFrame(typ, payload))
	return err
}

// Write sends b to the program as typed input, unchanged.
func (s *Stream) Write(b []byte) (int, error) {
	if len(b) == 0 {
		return 0, nil
	}
	if err := s.send(frameInput, b); err != nil {
		return 0, err
	}
	return len(b), nil
}

// Resize gives the pane a new size, as a plain attach's terminal resize does.
func (s *Stream) Resize(cols, rows int) error {
	return s.send(frameResize, resizePayload(cols, rows))
}

// Close detaches.
func (s *Stream) Close() error {
	_ = s.send(frameDetach, nil)
	return s.conn.Close()
}
