package muxd

import (
	"log"
	"net"
	"sync"
)

// client is one human attached to a pane. Output is queued per client and
// written by the client's own goroutine, so a slow terminal never stalls the
// pane or the other humans watching it.
type client struct {
	conn net.Conn

	mu      sync.Mutex
	cond    *sync.Cond
	pending [][]byte
	bytes   int
	redraw  bool // backlog discarded (or size changed): send a fresh screen
	ending  bool // write what is pending, then close
	closed  bool

	// view is set for an ignore-size client (viewport.go): it is sent
	// renderings of the screen, never the forwarded stream.
	view *viewState
	// stream is set for a stream client (stream.go): it is sent the stream
	// output, is never redrawn, and is never dropped from; drained wakes a
	// pane waiting for room in its backlog (waitRoom).
	stream  bool
	drained chan struct{}
}

func newClient(conn net.Conn) *client {
	c := &client{conn: conn, drained: make(chan struct{}, 1)}
	c.cond = sync.NewCond(&c.mu)
	return c
}

// push queues one frame. Called with the pane's mu held.
func (c *client) push(frame []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.view != nil {
		return // it is sent renderings instead (markViewsDirty)
	}
	if c.closed || c.ending || c.redraw {
		return // a pending redraw will show this output anyway
	}
	if c.bytes+len(frame) > clientBacklog {
		c.pending, c.bytes, c.redraw = nil, 0, true
	} else {
		c.pending = append(c.pending, frame)
		c.bytes += len(frame)
	}
	c.cond.Signal()
}

// requestRedraw replaces the backlog with a fresh screen. Called with the
// pane's mu held.
func (c *client) requestRedraw() {
	c.mu.Lock()
	if c.stream {
		// Never: a stream client is sent output, not renderings of it.
	} else if c.view != nil {
		c.view.dirty = true // a diff against what it shows is a redraw
		c.cond.Signal()
	} else if !c.closed && !c.ending {
		c.pending, c.bytes, c.redraw = nil, 0, true
		c.cond.Signal()
	}
	c.mu.Unlock()
}

// finish queues a last frame and lets the writer close the connection once it
// is delivered. Called with the pane's mu held.
func (c *client) finish(frame []byte) {
	c.mu.Lock()
	if !c.closed && !c.ending {
		c.pending = append(c.pending, frame)
		c.ending = true
		c.cond.Signal()
	}
	c.mu.Unlock()
}

func (c *client) close() {
	c.mu.Lock()
	c.closed = true
	c.cond.Broadcast()
	c.mu.Unlock()
	c.signalDrained() // a pane waiting for room in its backlog waits no more
	_ = c.conn.Close()
}

// writeLoop delivers queued frames. A redraw is rendered under the pane's lock
// (then the client's, the same order output uses), so the screen it shows and
// the output queued after it are exactly contiguous.
func (c *client) writeLoop(p *pane) {
	defer c.conn.Close()
	for {
		c.mu.Lock()
		for len(c.pending) == 0 && !c.redraw && !c.closed && !c.ending {
			c.cond.Wait()
		}
		if c.closed {
			c.mu.Unlock()
			return
		}
		redraw := c.redraw
		c.mu.Unlock()

		if redraw {
			p.mu.Lock()
			c.mu.Lock()
			if c.redraw {
				// While a redraw is pending push drops output (the render will
				// show it), so anything queued now came from finish: the exit
				// frame, which must still follow the render.
				r := encodeFrame(frameOutput, p.scr.Render())
				c.pending = append([][]byte{r}, c.pending...)
				c.bytes += len(r)
				c.redraw = false
			}
			c.mu.Unlock()
			p.mu.Unlock()
		}

		c.mu.Lock()
		batch := c.pending
		c.pending, c.bytes = nil, 0
		ending := c.ending
		c.mu.Unlock()
		c.signalDrained()
		for _, f := range batch {
			if _, err := c.conn.Write(f); err != nil {
				c.close()
				return
			}
		}
		if ending {
			c.mu.Lock()
			done := len(c.pending) == 0
			c.mu.Unlock()
			if done {
				return
			}
		}
	}
}

// attach turns conn into a live view of one pane. The pane takes the human's
// terminal size while they are attached (the most recent attach or resize
// wins) and returns to its home size once nobody is watching, so agents keep
// their wide screen (or the size the terminal was created with).
func (s *Server) attach(conn net.Conn, req request) {
	p, resp, ok := s.lookup(req.Pane)
	if !ok {
		resp.Proto = protoVersion
		_ = writeMsg(conn, resp)
		return
	}
	c := newClient(conn)
	ignoreSize := req.Op == opAttachIgnoreSize
	if ignoreSize {
		c.view = newViewState(req.Cols, req.Rows)
	}
	c.stream = req.Op == opAttachStream

	// Register under the pane's lock, against the dead flag finish sets under
	// the same lock: a client added here is always told when the pane exits.
	p.mu.Lock()
	if p.dead {
		p.mu.Unlock()
		_ = writeMsg(conn, response{Proto: protoVersion, Error: "terminal has exited"})
		return
	}
	p.clients[c] = struct{}{}
	if !ignoreSize {
		p.endFitLocked() // an attached human owns the size from now on
		p.resizeLocked(req.Cols, req.Rows)
	}
	if c.stream {
		// The one rendering it ever gets, and only if output was read
		// before it came (stream.go).
		if f := p.syncFrameLocked(); f != nil {
			c.offer(f, true)
		}
	} else {
		c.requestRedraw() // the first thing a new client sees is the whole screen
	}
	if !ignoreSize {
		// A held pane starts reading only now, with this client registered:
		// it sees the program's output from the first byte.
		p.releaseHoldLocked()
	}
	p.mu.Unlock()

	if err := writeMsg(conn, response{OK: true, Proto: protoVersion, Pane: p.id}); err != nil {
		p.detach(c)
		return
	}
	if ignoreSize {
		go c.viewLoop(p)
	} else {
		go c.writeLoop(p)
	}

loop:
	for {
		typ, payload, err := readFrame(conn)
		if err != nil {
			break
		}
		switch typ {
		case frameInput:
			if err := p.enqueue(payload); err != nil {
				log.Printf("pane %s: attach input: %v", p.id, err)
			}
		case frameResize:
			if cols, rows, ok := parseResize(payload); ok && ignoreSize {
				c.resizeView(cols, rows)
			} else if ok {
				p.mu.Lock()
				p.resizeLocked(cols, rows)
				p.mu.Unlock()
			}
		case frameDetach:
			break loop
		}
	}
	p.detach(c)
}

// detach removes a client and returns the pane to its home size — the size it
// was created with, by default the agents' wide one — once nobody who sizes
// it is watching it.
func (p *pane) detach(c *client) {
	p.mu.Lock()
	delete(p.clients, c)
	if c.view == nil && p.sizingClients() == 0 {
		p.resizeLocked(p.homeCols, p.homeRows)
	}
	p.mu.Unlock()
	c.close()
}
