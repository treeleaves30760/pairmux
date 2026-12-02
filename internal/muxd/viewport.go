package muxd

import (
	"time"

	"github.com/treeleaves30760/pairmux/internal/vt"
)

// An ignore-size client ("pairmux attach --ignore-size") watches a pane
// without sizing it: attaching, resizing its window and detaching never
// resize the pane, and the pane keeps the size it would have without it.
// Because its terminal is not the pane's size, it cannot be sent the
// program's output stream (bytes drawn for one width wrap and scroll in
// different places at another). Its own loop, viewLoop, sends renderings of
// the pane's screen instead, clipped or padded to its terminal's size
// (vt.View), and only the rows that changed since the last one.
//
// Rendering is coalesced: output marks the client dirty, and the loop renders
// at most once per viewFrameInterval, after waiting at least viewSettle for a
// burst to finish. A client whose terminal is slow simply gets fewer frames,
// each showing the latest screen, so its backlog is never more than one
// frame. Typing, the prefix key and detach work as for any client.
//
// For everything that counts humans (audience, the "attached" count in
// screen, refusing a fit) an ignore-size client is attached like any other;
// it only never decides the size.

// opAttachIgnoreSize is the attach request of an ignore-size client. It is an
// operation of its own, not a field of "attach": a server from an older
// pairmux would ignore an unknown field and give the client a sizing attach,
// while an unknown operation it answers with errUnknownOp.
const opAttachIgnoreSize = "attach-ignore-size"

const (
	// viewSettle is how long a frame waits after the output that triggered
	// it, so a program redrawing in several writes is shown once, whole.
	viewSettle = 4 * time.Millisecond
	// viewFrameInterval bounds how often a busy pane is rendered for one
	// client (about 60 frames a second).
	viewFrameInterval = 16 * time.Millisecond
)

// viewState is an ignore-size client's rendering state. dirty and the
// pending size are guarded by the client's mu; view is used only by the
// client's viewLoop, under the pane's mu (it reads the screen).
type viewState struct {
	view       *vt.View
	dirty      bool
	cols, rows int // the client terminal's latest size
	resized    bool
}

func newViewState(cols, rows int) *viewState {
	return &viewState{view: vt.NewView(cols, rows), dirty: true, cols: cols, rows: rows}
}

// sizingClients counts the attached clients that decide the pane's size;
// p.mu must be held.
func (p *pane) sizingClients() int {
	n := 0
	for c := range p.clients {
		if c.view == nil {
			n++
		}
	}
	return n
}

// markViewsDirty schedules a rendering for every ignore-size client after the
// screen changed; p.mu must be held.
func (p *pane) markViewsDirty() {
	for c := range p.clients {
		if c.view != nil {
			c.mu.Lock()
			c.view.dirty = true
			c.cond.Signal()
			c.mu.Unlock()
		}
	}
}

// resizeView records the client terminal's new size; the pane is not touched.
func (c *client) resizeView(cols, rows int) {
	if cols <= 0 || rows <= 0 {
		return
	}
	c.mu.Lock()
	c.view.cols, c.view.rows = cols, rows
	c.view.dirty, c.view.resized = true, true
	c.cond.Signal()
	c.mu.Unlock()
}

// viewLoop is writeLoop for an ignore-size client: it renders the screen into
// the client's viewport whenever it changed, coalescing bursts, and ends with
// the exit frame when the pane dies.
func (c *client) viewLoop(p *pane) {
	defer c.conn.Close()
	var last time.Time
	for {
		c.mu.Lock()
		for !c.view.dirty && !c.closed && !c.ending {
			c.cond.Wait()
		}
		closed, ending := c.closed, c.ending
		c.mu.Unlock()
		if closed {
			return
		}
		if !ending {
			time.Sleep(max(viewSettle, viewFrameInterval-time.Since(last)))
		}

		p.mu.Lock()
		c.mu.Lock()
		vs := c.view
		vs.dirty = false
		if vs.resized {
			vs.view.Resize(vs.cols, vs.rows) // a full repaint at the new size
			vs.resized = false
		}
		frame := vs.view.Update(p.scr)
		// Anything pending came from finish: the exit frame, which follows
		// the last rendering.
		tail := c.pending
		c.pending, c.bytes = nil, 0
		ending = c.ending
		c.mu.Unlock()
		p.mu.Unlock()
		last = time.Now()

		if len(frame) > 0 {
			if _, err := c.conn.Write(encodeFrame(frameOutput, frame)); err != nil {
				c.close()
				return
			}
		}
		for _, f := range tail {
			if _, err := c.conn.Write(f); err != nil {
				c.close()
				return
			}
		}
		if ending {
			return
		}
	}
}
