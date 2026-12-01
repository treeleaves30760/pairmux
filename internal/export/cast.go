package export

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"strconv"

	"github.com/treeleaves30760/pairmux/internal/output"
)

// asciicast v2 (https://docs.asciinema.org/manual/asciicast/v2/): a header
// object on the first line, then one event per line, each a JSON array
// [time, code, data] with time in seconds (a float, non-decreasing from the
// start of the recording), code "o" (output), "i" (input), "m" (marker) or
// "r" (resize, data "COLSxROWS"), and data a string. Every output event here
// is made of whole tokens, so no event ends inside a UTF-8 character or an
// escape sequence.

type castHeader struct {
	Version   int               `json:"version"`
	Width     int               `json:"width"`
	Height    int               `json:"height"`
	Timestamp int64             `json:"timestamp,omitempty"`
	Title     string            `json:"title,omitempty"`
	Env       map[string]string `json:"env"`
}

type castSink struct {
	w      *bufio.Writer
	under  io.Writer
	events int

	pending   []byte // output not yet written, all at pendingAt
	pendingAt int64
	has       bool
}

func newCastSink(w io.Writer) *castSink {
	return &castSink{w: bufio.NewWriterSize(w, 64<<10), under: w}
}

func (c *castSink) begin(h header) error {
	title := "pairmux replay"
	if h.title != "" {
		title += ": " + h.title
	}
	b, err := json.Marshal(castHeader{
		Version: 2, Width: h.cols, Height: h.rows, Timestamp: h.startUnix,
		Title: output.PrintableLine(title),
		Env:   map[string]string{"TERM": "xterm-256color"},
	})
	if err != nil {
		return err
	}
	b = append(b, '\n')
	_, err = c.w.Write(b)
	return err
}

func castTime(ms int64) string {
	return strconv.FormatFloat(float64(ms)/1000, 'f', 6, 64)
}

func (c *castSink) event(ms int64, code, data string) error {
	d, err := json.Marshal(data)
	if err != nil {
		return err
	}
	c.events++
	_, err = fmt.Fprintf(c.w, "[%s, %q, %s]\n", castTime(ms), code, d)
	return err
}

func (c *castSink) flushPending() error {
	if !c.has {
		return nil
	}
	c.has = false
	err := c.event(c.pendingAt, "o", string(c.pending))
	c.pending = c.pending[:0]
	return err
}

func (c *castSink) output(ms int64, data []byte) error {
	if c.has && ms != c.pendingAt {
		if err := c.flushPending(); err != nil {
			return err
		}
	}
	c.pending = append(c.pending, data...)
	c.pendingAt, c.has = ms, true
	if len(c.pending) >= 32<<10 {
		return c.flushPending()
	}
	return nil
}

func (c *castSink) resize(ms int64, cols, rows int) error {
	if err := c.flushPending(); err != nil {
		return err
	}
	return c.event(ms, "r", fmt.Sprintf("%dx%d", cols, rows))
}

func (c *castSink) marker(m Marker) error {
	if err := c.flushPending(); err != nil {
		return err
	}
	return c.event(m.PlayMS, "m", markerText(m))
}

func (c *castSink) end(s *Stats, _ []Marker) error {
	if err := c.flushPending(); err != nil {
		return err
	}
	s.Events = c.events
	return c.w.Flush()
}

// markerText is a marker's one-line label.
func markerText(m Marker) string {
	var s string
	switch m.Kind {
	case "cmd":
		s = fmt.Sprintf("$ %s", m.Label)
		if m.Exit != nil {
			s += fmt.Sprintf("  [exit %d]", *m.Exit)
		}
	case "note":
		s = "note: " + m.Label
	default:
		s = m.Label
	}
	return output.PrintableLine(s)
}
