// Package screen works on the rendered screen of a terminal — the rows of text
// a multiplexer's capture reports — rather than on the byte stream that
// produced it. It backs two things an agent driving a full-screen program
// needs and the stream cannot give: knowing when the screen has stopped
// changing (wait --stable), and reading only what changed since it last looked
// (peek --diff).
//
// Everything here is pure except Store, which keeps per-caller baselines on
// disk. A Frame is text only: both backends capture characters, not
// attributes, so colour, bold, the cursor's position and its visibility are
// invisible to this package by construction.
package screen

import (
	"errors"
	"fmt"
	"hash/fnv"
	"regexp"
	"strconv"
	"strings"

	"github.com/treeleaves30760/pairmux/internal/shape"
)

// Frame is a captured screen, one string per row, top to bottom. Rows are
// right-trimmed: a capture pads (or does not pad) trailing spaces depending on
// the backend, and trailing spaces are invisible anyway.
type Frame []string

// Parse turns a multiplexer capture (Mux.CapturePane with no history) into a
// Frame. The sentinel boundary pairmux's own shell integration prints is
// removed, every row is right-trimmed, and the one trailing newline a capture
// ends with is not a row. Blank rows at the bottom are kept: the row count is
// the screen's height, and a diff needs it.
func Parse(capture string) Frame {
	s := strings.ReplaceAll(shape.StripBoundary(capture), "\r", "")
	s = strings.TrimSuffix(s, "\n")
	if s == "" {
		return Frame{}
	}
	rows := strings.Split(s, "\n")
	for i, r := range rows {
		rows[i] = strings.TrimRight(r, " \t")
	}
	return Frame(rows)
}

// Blank reports whether every row is empty.
func (f Frame) Blank() bool {
	for _, r := range f {
		if r != "" {
			return false
		}
	}
	return true
}

// Mask removes the parts of a screen the caller has declared volatile before
// frames are compared: whole rows, and every match of a pattern within a row.
// The zero Mask removes nothing. Masks are explicit by design — nothing here
// guesses which row is a spinner — so a caller always knows what was ignored.
type Mask struct {
	Rows    RowSpec
	Pattern *regexp.Regexp
}

// Empty reports whether the mask ignores nothing.
func (m Mask) Empty() bool { return len(m.Rows) == 0 && m.Pattern == nil }

// Apply returns a copy of f with masked rows blanked and pattern matches
// deleted (each row right-trimmed again afterwards). The row count is kept, so
// a resize still registers as a change.
func (m Mask) Apply(f Frame) Frame {
	out := make(Frame, len(f))
	copy(out, f)
	if m.Empty() {
		return out
	}
	skip := m.Rows.Resolve(len(f))
	for i := range out {
		if skip[i] {
			out[i] = ""
			continue
		}
		if m.Pattern != nil {
			out[i] = strings.TrimRight(m.Pattern.ReplaceAllString(out[i], ""), " \t")
		}
	}
	return out
}

// Hash is a 64-bit FNV-1a digest of the frame and its height. Only digests are
// kept between samples, never the frames themselves; a collision would at worst
// let one sample of a changing screen pass for unchanged.
func Hash(f Frame) uint64 {
	h := fnv.New64a()
	fmt.Fprintf(h, "%d\x00", len(f))
	for _, r := range f {
		_, _ = h.Write([]byte(r))
		_, _ = h.Write([]byte{'\n'})
	}
	return h.Sum64()
}

// RowSpec is a set of screen rows: 1-based from the top, negative from the
// bottom (-1 is the last row), each item a single row or an inclusive range.
type RowSpec []rowRange

type rowRange struct{ from, to int }

// ParseRows parses a row list such as "1", "-1", "1..2,-3..-1" or "3..-1"
// (row 3 to the last row). Row 0 does not exist and is an error; a range whose
// ends resolve the wrong way round on some screen simply selects nothing there.
func ParseRows(spec string) (RowSpec, error) {
	var out RowSpec
	for _, item := range strings.Split(spec, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		a, b, isRange := strings.Cut(item, "..")
		from, err := parseRow(a)
		if err != nil {
			return nil, err
		}
		to := from
		if isRange {
			if to, err = parseRow(b); err != nil {
				return nil, err
			}
		}
		out = append(out, rowRange{from, to})
	}
	if len(out) == 0 {
		return nil, errors.New("empty row list")
	}
	return out, nil
}

func parseRow(s string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n == 0 {
		return 0, fmt.Errorf("bad row %q: rows are 1-based from the top, or negative from the bottom (-1 is the last)", s)
	}
	return n, nil
}

// Resolve returns which of n rows (0-based) the spec selects.
func (s RowSpec) Resolve(n int) []bool {
	sel := make([]bool, n)
	abs := func(r int) int {
		if r < 0 {
			return n + r // -1 -> n-1
		}
		return r - 1
	}
	for _, rr := range s {
		from, to := abs(rr.from), abs(rr.to)
		if from < 0 {
			from = 0
		}
		if to > n-1 {
			to = n - 1
		}
		for i := from; i <= to; i++ {
			sel[i] = true
		}
	}
	return sel
}
