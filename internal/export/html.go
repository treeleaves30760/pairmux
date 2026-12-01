package export

import (
	"bufio"
	_ "embed"
	"encoding/json"
	"fmt"
	"html"
	"strings"

	"github.com/treeleaves30760/pairmux/internal/output"
	"github.com/treeleaves30760/pairmux/internal/vt"
)

// The HTML replay is one file: the page, its stylesheet, its player script
// and the replay data. Nothing is fetched (a Content-Security-Policy of
// default-src 'none' forbids it), so it works from file:// and offline.
//
// The data is screen keyframes rendered here with package vt, not the byte
// stream: the page needs no terminal emulator. Each frame lists only the rows
// that changed since the previous frame, by id into a table of distinct rows
// that grows as frames introduce new ones, so a screen that keeps showing the
// same lines costs a few integers per frame.
//
// Everything in the data is terminal output, a command line or a note, and
// none of it is trusted. It is embedded as JSON inside a
// <script type="application/json"> element, and encoding/json escapes <, >
// and & (and U+2028/U+2029) in every string, so no string can close the
// element. The player only ever puts data into the page with textContent.

//go:embed player.html
var playerTemplate string

const (
	dataMarker  = "/*PAIRMUX-REPLAY-DATA*/"
	titleMarker = "{{TITLE}}"
	minFrameMS  = 40 // at most 25 frames per second of replay
)

type htmlFrame struct {
	T int64             `json:"t"`
	C []int             `json:"c,omitempty"` // row index, row id, ...
	R []json.RawMessage `json:"r,omitempty"` // rows first used by this frame
	S []string          `json:"s,omitempty"` // styles first used by this frame
	Z []int             `json:"z,omitempty"` // new size [cols, rows]
}

type htmlSink struct {
	w   *bufio.Writer
	cw  *countingWriter
	scr *vt.Screen

	cols, rows int
	resized    bool

	rowIDs   map[string]int
	styleIDs map[vt.Style]int
	prev     []int

	newRows   []json.RawMessage
	newStyles []string

	frames   int
	dirty    bool
	lastFed  int64
	lastSnap int64
	tail     string
	hdr      header
}

func newHTMLSink(cw *countingWriter) *htmlSink {
	return &htmlSink{
		w:        bufio.NewWriterSize(cw, 64<<10),
		cw:       cw,
		rowIDs:   map[string]int{},
		styleIDs: map[vt.Style]int{{}: 0},
		lastSnap: -minFrameMS,
	}
}

func (h *htmlSink) begin(hd header) error {
	h.hdr = hd
	h.cols, h.rows = hd.cols, hd.rows
	h.scr = vt.New(hd.cols, hd.rows, 0)
	h.scr.SetForwarding(false)
	h.prev = make([]int, hd.rows)
	for i := range h.prev {
		h.prev[i] = -1
	}
	title := "pairmux replay"
	if hd.title != "" {
		title += ": " + hd.title
	}
	i := strings.Index(playerTemplate, dataMarker)
	if i < 0 {
		return fmt.Errorf("export: player template has no data marker")
	}
	head := strings.Replace(playerTemplate[:i], titleMarker, html.EscapeString(output.PrintableLine(title)), 1)
	h.tail = playerTemplate[i+len(dataMarker):]
	meta := map[string]any{
		"v":             1,
		"title":         output.PrintableLine(title),
		"cols":          hd.cols,
		"rows":          hd.rows,
		"timing":        hd.timing,
		"idle_limit_ms": hd.idleLimit.Milliseconds(),
		"start_unix":    hd.startUnix,
	}
	if !hd.now.IsZero() {
		meta["exported"] = hd.now.UTC().Format("2006-01-02T15:04:05Z")
	}
	b, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	// Open the object without its closing brace, then stream the frames.
	if _, err := h.w.WriteString(head); err != nil {
		return err
	}
	if _, err := h.w.Write(b[:len(b)-1]); err != nil {
		return err
	}
	_, err = h.w.WriteString(`,"frames":[`)
	return err
}

func (h *htmlSink) output(ms int64, data []byte) error {
	if h.dirty && ms != h.lastFed && h.lastFed-h.lastSnap >= minFrameMS {
		if err := h.snapshot(h.lastFed); err != nil {
			return err
		}
	}
	h.scr.Feed(data)
	h.dirty, h.lastFed = true, ms
	return nil
}

func (h *htmlSink) resize(ms int64, cols, rows int) error {
	if h.dirty {
		if err := h.snapshot(h.lastFed); err != nil {
			return err
		}
	}
	h.scr.Resize(cols, rows)
	h.cols, h.rows = h.scr.Size()
	h.prev = make([]int, h.rows)
	for i := range h.prev {
		h.prev[i] = -1
	}
	h.resized, h.dirty, h.lastFed = true, true, ms
	return nil
}

func (h *htmlSink) marker(m Marker) error {
	if h.dirty {
		return h.snapshot(h.lastFed)
	}
	return nil
}

func (h *htmlSink) styleID(s vt.Style) int {
	if id, ok := h.styleIDs[s]; ok {
		return id
	}
	id := len(h.styleIDs)
	h.styleIDs[s] = id
	h.newStyles = append(h.newStyles, styleCSS(s))
	return id
}

func (h *htmlSink) rowID(spans []vt.Span) (int, error) {
	parts := make([]any, 0, len(spans))
	for _, sp := range spans {
		if id := h.styleID(sp.Style); id != 0 {
			parts = append(parts, []any{sp.Text, id})
		} else {
			parts = append(parts, sp.Text)
		}
	}
	b, err := json.Marshal(parts)
	if err != nil {
		return 0, err
	}
	if id, ok := h.rowIDs[string(b)]; ok {
		return id, nil
	}
	id := len(h.rowIDs)
	h.rowIDs[string(b)] = id
	h.newRows = append(h.newRows, b)
	return id, nil
}

func (h *htmlSink) snapshot(ms int64) error {
	h.dirty = false
	h.lastSnap = ms
	f := htmlFrame{T: ms}
	for y, spans := range h.scr.StyledRows() {
		id, err := h.rowID(spans)
		if err != nil {
			return err
		}
		if y < len(h.prev) && h.prev[y] != id {
			h.prev[y] = id
			f.C = append(f.C, y, id)
		}
	}
	if h.resized {
		f.Z = []int{h.cols, h.rows}
		h.resized = false
	}
	if len(f.C) == 0 && f.Z == nil {
		return nil
	}
	f.R, f.S = h.newRows, h.newStyles
	h.newRows, h.newStyles = nil, nil
	b, err := json.Marshal(f)
	if err != nil {
		return err
	}
	if h.frames > 0 {
		if err := h.w.WriteByte(','); err != nil {
			return err
		}
	}
	h.frames++
	_, err = h.w.Write(b)
	return err
}

func (h *htmlSink) end(s *Stats, markers []Marker) error {
	if h.dirty {
		if err := h.snapshot(h.lastFed); err != nil {
			return err
		}
	}
	if markers == nil {
		markers = []Marker{}
	}
	for i := range markers {
		markers[i].Label = output.PrintableLine(markers[i].Label)
	}
	rest := map[string]any{
		"markers":           markers,
		"duration_ms":       s.DurationMS,
		"masked":            s.Masked,
		"dropped_sequences": s.Dropped,
		"redacted":          s.Redacted,
	}
	b, err := json.Marshal(rest)
	if err != nil {
		return err
	}
	if err := h.w.WriteByte(']'); err != nil {
		return err
	}
	b[0] = ','
	if _, err := h.w.Write(b); err != nil {
		return err
	}
	if _, err := h.w.WriteString(h.tail); err != nil {
		return err
	}
	s.Frames = h.frames
	return h.w.Flush()
}

// styleCSS is a style as inline CSS. Only numbers from the emulator go into
// it, never text from the stream.
func styleCSS(s vt.Style) string {
	fg, bg := colorCSS(s.FG), colorCSS(s.BG)
	if s.Reverse {
		if fg == "" {
			fg = "var(--fg)"
		}
		if bg == "" {
			bg = "var(--bg)"
		}
		fg, bg = bg, fg
	}
	var parts []string
	if s.Invisible {
		fg = "transparent"
	}
	if fg != "" {
		parts = append(parts, "color:"+fg)
	}
	if bg != "" {
		parts = append(parts, "background:"+bg)
	}
	if s.Bold {
		parts = append(parts, "font-weight:bold")
	}
	if s.Dim {
		parts = append(parts, "opacity:.65")
	}
	if s.Italic {
		parts = append(parts, "font-style:italic")
	}
	var deco []string
	if s.Underline {
		deco = append(deco, "underline")
	}
	if s.Strike {
		deco = append(deco, "line-through")
	}
	if len(deco) > 0 {
		parts = append(parts, "text-decoration:"+strings.Join(deco, " "))
	}
	return strings.Join(parts, ";")
}

func colorCSS(c vt.Color) string {
	switch c.Kind {
	case vt.ColorIndexed:
		if c.Value < 16 {
			return fmt.Sprintf("var(--c%d)", c.Value)
		}
		return xterm256(c.Value)
	case vt.ColorRGB:
		return fmt.Sprintf("#%06x", c.Value&0xffffff)
	}
	return ""
}

// xterm256 is the xterm palette entry 16–255: a 6x6x6 color cube, then 24
// grays.
func xterm256(i uint32) string {
	if i >= 232 {
		v := 8 + 10*(i-232)
		return fmt.Sprintf("#%02x%02x%02x", v, v, v)
	}
	i -= 16
	lvl := func(x uint32) uint32 {
		if x == 0 {
			return 0
		}
		return 55 + 40*x
	}
	return fmt.Sprintf("#%02x%02x%02x", lvl(i/36), lvl(i/6%6), lvl(i%6))
}
