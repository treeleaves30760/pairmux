package vt

import "unicode/utf8"

// ColorKind says how a Color is to be read.
type ColorKind uint8

// Color kinds: the terminal's default color, a palette index (0–255) or a
// 24-bit RGB value.
const (
	ColorDefault ColorKind = iota
	ColorIndexed
	ColorRGB
)

// Color is an exported view of a cell color.
type Color struct {
	Kind  ColorKind
	Value uint32 // palette index for ColorIndexed, 0xRRGGBB for ColorRGB
}

// Style is the subset of a cell's graphic rendition a static rendering can
// show: colors and the common text attributes.
type Style struct {
	FG, BG                    Color
	Bold, Dim, Italic         bool
	Underline, Strike         bool
	Reverse, Invisible, Blink bool
}

// Span is a run of adjacent cells of one row sharing a Style.
type Span struct {
	Text  string
	Style Style
}

func exportColor(c color) Color {
	switch c & colorKind {
	case colorIndexed:
		return Color{Kind: ColorIndexed, Value: uint32(c & 0xff)}
	case colorRGB:
		return Color{Kind: ColorRGB, Value: uint32(c & 0xffffff)}
	}
	return Color{}
}

func exportStyle(a attr) Style {
	return Style{
		FG:        exportColor(a.fg),
		BG:        exportColor(a.bg),
		Bold:      a.flags&attrBold != 0,
		Dim:       a.flags&attrDim != 0,
		Italic:    a.flags&attrItalic != 0,
		Underline: a.ul != 0,
		Strike:    a.flags&attrStrike != 0,
		Reverse:   a.flags&attrReverse != 0,
		Invisible: a.flags&attrInvisible != 0,
		Blink:     a.flags&attrBlink != 0,
	}
}

// StyledRows returns the visible rows of the active buffer as runs of styled
// text, for renderers that are not terminals (an HTML replay). Like Capture,
// wide glyphs appear once and blank cells as spaces; unlike Capture, trailing
// blank cells are kept when their background is not the default, and other
// trailing blanks are trimmed. History is not included.
func (s *Screen) StyledRows() [][]Span {
	out := make([][]Span, len(s.buf.lines))
	var text []byte
	for y, l := range s.buf.lines {
		cells := l.cells
		n := len(cells)
		for n > 0 {
			c := &cells[n-1]
			if (c.r == 0 || c.r == ' ') && c.comb == "" && c.a.bg == 0 && c.a.flags&attrReverse == 0 && c.flags&cellPad == 0 {
				n--
				continue
			}
			break
		}
		var spans []Span
		var cur attr
		text = text[:0]
		flush := func() {
			if len(text) > 0 {
				spans = append(spans, Span{Text: string(text), Style: exportStyle(cur)})
				text = text[:0]
			}
		}
		for i := 0; i < n; i++ {
			c := &cells[i]
			if c.flags&cellPad != 0 {
				continue
			}
			if c.a != cur {
				flush()
				cur = c.a
			}
			if c.r == 0 {
				text = append(text, ' ')
			} else {
				text = utf8.AppendRune(text, c.r)
				text = append(text, c.comb...)
			}
		}
		flush()
		out[y] = spans
	}
	return out
}
