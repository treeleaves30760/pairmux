package vt

import "strconv"

// View renders a Screen into a client terminal whose size is not the
// screen's: a human watching from a window that is not allowed to resize the
// program's terminal. The client shows the top-left cols x rows corner of the
// active buffer — clipped when it is smaller, padded with blank cells when it
// is larger — so its coordinates are the screen's own (mouse reports from it
// need no translation).
//
// The program's raw output cannot be relayed to such a client: a byte stream
// drawn for one width wraps and scrolls at different places on another.
// Instead View remembers what it last drew and Update emits only the rows
// that changed since, plus the cursor, the input modes and the title. Every
// row is drawn from an absolute cursor position and never past the client's
// last column, so nothing it sends wraps or scrolls the client.
//
// What reaches the client: the cells (text, wide and combining characters,
// SGR), the cursor position and visibility (hidden while it is outside the
// viewport), the cursor style, the title, and the modes that decide how the
// client's terminal encodes the human's keys and mouse: cursor key mode,
// keypad mode, bracketed paste, focus events, mouse tracking and encoding.
// What does not: anything that is not screen state — the bell, OSC 52
// clipboard writes, hyperlinks (the linked text is drawn, the link is not),
// shell-integration marks, images.
//
// A View is not safe for concurrent use, and Update reads the Screen, so the
// caller serializes both with the Screen's other users.
type View struct {
	cols, rows int
	valid      bool     // lines describes the client; false forces a full repaint
	lines      [][]cell // what the client shows, row by row
	row        []cell   // scratch for one target row

	cursorOn bool // the client's cursor is visible
	cx, cy   int  // where the client's cursor was left visible

	modes       Modes // the input modes last sent (see sendModes)
	cursorStyle int
	title       string
}

// NewView returns a View for a client terminal of cols x rows. Its first
// Update is a full repaint.
func NewView(cols, rows int) *View {
	v := &View{}
	v.Resize(cols, rows)
	return v
}

// Size returns the client terminal's size.
func (v *View) Size() (cols, rows int) { return v.cols, v.rows }

// Resize records a new client size. The next Update repaints everything, since
// a terminal that changed size may have reflowed or cleared what it showed.
func (v *View) Resize(cols, rows int) {
	cols, rows = clampSize(cols, rows)
	v.cols, v.rows = cols, rows
	v.Invalidate()
}

// Invalidate makes the next Update a full repaint.
func (v *View) Invalidate() { v.valid = false }

// Update returns the bytes that bring the client terminal from what the View
// last drew to the screen's current state, or nil when nothing it shows has
// changed. The output is wrapped in synchronized-update brackets (?2026), so a
// terminal that supports them shows each update at once; others ignore them.
//
// The client must be on a screen it may freely draw on (the attaching side
// keeps it on its alternate screen). Update leaves it with autowrap on,
// insert mode off, origin mode off, the full scroll region, ASCII character
// sets and SGR reset; the input modes are the program's.
func (v *View) Update(s *Screen) []byte {
	var body []byte
	full := !v.valid
	if full {
		// Autowrap stays on, as in Render: no row is ever drawn past the
		// client's last column, so a glyph there only leaves a wrap pending
		// (cancelled by the next cursor move), and a combining mark that
		// follows it attaches to it rather than to its left neighbour.
		body = append(body, "\x1b[?25l\x1b[?6l\x1b[r\x1b[4l\x1b[?7h"...)
		body = append(body, "\x1b(B\x1b)B\x1b*B\x1b+B\x0f"...)
		body = append(body, "\x1b[0m\x1b[H\x1b[2J"...)
		v.lines = make([][]cell, v.rows)
		for i := range v.lines {
			v.lines[i] = make([]cell, v.cols)
		}
		v.cursorOn = false
		v.valid = true
	}

	drawn := false
	var pen attr // the client's SGR: every update starts and ends at the default
	for y := 0; y < v.rows; y++ {
		target := v.targetRow(s, y)
		old := v.lines[y]
		d := 0
		for d < v.cols && target[d] == old[d] {
			d++
		}
		if d == v.cols {
			continue
		}
		e := v.cols - 1
		for target[e] == old[e] {
			e--
		}
		if !drawn && v.cursorOn {
			body = append(body, "\x1b[?25l"...)
			v.cursorOn = false
		}
		drawn = true
		body, pen = appendRowDiff(body, pen, y, target, d, e)
		copy(old, target)
	}
	if pen != (attr{}) {
		body = append(body, "\x1b[0m"...)
	}

	body = v.sendModes(body, s, full)

	cx, cy := s.cx, s.cy
	want := s.modes.CursorVisible && cx < v.cols && cy < v.rows
	switch {
	case want && (drawn || !v.cursorOn || cx != v.cx || cy != v.cy):
		body = appendCUP(body, cy+1, cx+1)
		if !v.cursorOn {
			body = append(body, "\x1b[?25h"...)
		}
		v.cursorOn, v.cx, v.cy = true, cx, cy
	case !want && v.cursorOn:
		body = append(body, "\x1b[?25l"...)
		v.cursorOn = false
	}

	if len(body) == 0 {
		return nil
	}
	out := make([]byte, 0, len(body)+16)
	out = append(out, "\x1b[?2026h"...)
	out = append(out, body...)
	return append(out, "\x1b[?2026l"...)
}

// targetRow returns row y as the client should show it: the screen's cells
// clipped or padded to the client's width, with a wide glyph whose right half
// falls outside the client replaced by a blank of its attributes. Rows below
// the screen are blank. The result is scratch, valid until the next call.
func (v *View) targetRow(s *Screen, y int) []cell {
	if cap(v.row) < v.cols {
		v.row = make([]cell, v.cols)
	}
	row := v.row[:v.cols]
	clear(row)
	if y >= s.rows {
		return row
	}
	n := copy(row, s.buf.lines[y].cells)
	if n == v.cols && row[n-1].flags&cellWide != 0 {
		row[n-1] = cell{a: row[n-1].a}
	}
	return row
}

// appendRowDiff redraws columns d..e of row y (0-based, inclusive), where
// target differs from what the client shows. Cells that are blank in their
// default rendition at the end of the row are cleared with EL instead of
// written. pen is the client's current SGR, returned updated.
func appendRowDiff(b []byte, pen attr, y int, target []cell, d, e int) ([]byte, attr) {
	if target[d].flags&cellPad != 0 && d > 0 {
		d-- // start at the left half of the wide glyph
	}
	last := len(target) - 1 // the last cell that must be written
	for last >= 0 && target[last] == (cell{}) {
		last--
	}
	b = appendCUP(b, y+1, d+1)
	end := min(e, last)
	for x := d; x <= end; x++ {
		c := &target[x]
		if c.flags&cellPad != 0 {
			continue
		}
		if c.a != pen {
			b = appendSGR(b, pen, c.a)
			pen = c.a
		}
		b = appendCellText(b, c)
	}
	if e > last {
		// Everything from last+1 on is default blank: erase it in one go.
		// The cursor is at max(d, last+1) <= e, with no wrap pending, since
		// nothing was written in the last column.
		if pen != (attr{}) {
			b = append(b, "\x1b[0m"...)
			pen = attr{}
		}
		b = append(b, "\x1b[K"...)
	}
	return b, pen
}

// sendModes appends the mode, cursor style and title changes since the last
// call (all of them when full).
func (v *View) sendModes(b []byte, s *Screen, full bool) []byte {
	m := &s.modes
	o := &v.modes
	if full || m.AppCursor != o.AppCursor {
		b = appendMode(b, 1, m.AppCursor)
	}
	if full || m.AppKeypad != o.AppKeypad {
		if m.AppKeypad {
			b = append(b, "\x1b="...)
		} else {
			b = append(b, "\x1b>"...)
		}
	}
	if full || m.BracketedPaste != o.BracketedPaste {
		b = appendMode(b, 2004, m.BracketedPaste)
	}
	if full || m.FocusEvents != o.FocusEvents {
		b = appendMode(b, 1004, m.FocusEvents)
	}
	if full || m.MouseTracking != o.MouseTracking {
		b = append(b, "\x1b[?9;1000;1002;1003l"...)
		if m.MouseTracking != 0 {
			b = appendMode(b, m.MouseTracking, true)
		}
	}
	if full || m.MouseEncoding != o.MouseEncoding {
		b = append(b, "\x1b[?1005;1006;1015;1016l"...)
		if m.MouseEncoding != 0 {
			b = appendMode(b, m.MouseEncoding, true)
		}
	}
	*o = *m
	if full || s.cursorStyle != v.cursorStyle {
		b = append(b, "\x1b["...)
		b = strconv.AppendInt(b, int64(s.cursorStyle), 10)
		b = append(b, " q"...)
		v.cursorStyle = s.cursorStyle
	}
	if s.title != v.title || (full && s.title != "") {
		b = append(b, "\x1b]2;"...)
		b = append(b, s.title...)
		b = append(b, bel)
		v.title = s.title
	}
	return b
}
