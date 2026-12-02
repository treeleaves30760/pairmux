package vt

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

// clientOf returns a fresh emulator standing in for the client's terminal.
func clientOf(cols, rows int) *Screen { return New(cols, rows, 0) }

// sameShown reports whether the client cell shows what the target cell
// asks for. A blank written as a space (r == ' ') and a never-written blank
// (r == 0) look the same.
func sameShown(got, want cell) bool {
	if got.r == ' ' && got.comb == "" {
		got.r = 0
	}
	if want.r == ' ' && want.comb == "" {
		want.r = 0
	}
	return got == want
}

// joinsNeighbours reports whether a screen holds glyphs that cannot be
// redrawn one cell at a time without the client joining them to a neighbour
// (see checkRenderText): ZWJ sequences, VS16-widened glyphs, regional
// indicators.
func joinsNeighbours(s *Screen) bool {
	for _, l := range s.buf.lines {
		for _, c := range l.cells {
			if strings.ContainsAny(c.comb, "‍️") || isRegionalIndicator(c.r) {
				return true
			}
		}
	}
	return false
}

// checkView asserts that the client emulator shows exactly the top-left
// corner of the pane (with the View's clipping rules), the cursor where the
// pane has it (or hidden), and the pane's input modes.
func checkView(t *testing.T, step string, pane, client *Screen, v *View) {
	t.Helper()
	for y := 0; y < v.rows; y++ {
		want := v.targetRow(pane, y)
		got := client.buf.lines[y].cells
		for x := 0; x < v.cols; x++ {
			if !sameShown(got[x], want[x]) {
				t.Fatalf("%s: client %dx%d, pane %dx%d: cell (%d,%d) = %+v, want %+v\nclient:\n%s\npane:\n%s",
					step, v.cols, v.rows, pane.cols, pane.rows, x, y, got[x], want[x], client.Capture(0), pane.Capture(0))
			}
		}
	}
	visible := pane.modes.CursorVisible && pane.cx < v.cols && pane.cy < v.rows
	if client.modes.CursorVisible != visible {
		t.Fatalf("%s: client cursor visible %v, want %v (pane cursor %d,%d)", step, client.modes.CursorVisible, visible, pane.cx, pane.cy)
	}
	if visible && (client.cx != pane.cx || client.cy != pane.cy) {
		t.Fatalf("%s: client cursor %d,%d, want %d,%d", step, client.cx, client.cy, pane.cx, pane.cy)
	}
	pm, cm := pane.modes, client.modes
	if pm.AppCursor != cm.AppCursor || pm.AppKeypad != cm.AppKeypad || pm.BracketedPaste != cm.BracketedPaste ||
		pm.FocusEvents != cm.FocusEvents || pm.MouseTracking != cm.MouseTracking || pm.MouseEncoding != cm.MouseEncoding {
		t.Fatalf("%s: client modes %+v, want the pane's %+v", step, cm, pm)
	}
	if !cm.Autowrap || cm.Insert || cm.OriginMode || client.altActive {
		t.Fatalf("%s: client left with autowrap %v, insert %v, origin %v, alt %v", step, cm.Autowrap, cm.Insert, cm.OriginMode, client.altActive)
	}
	if client.title != pane.title {
		t.Fatalf("%s: client title %q, want %q", step, client.title, pane.title)
	}
}

func TestViewClipsSmallerClient(t *testing.T) {
	pane := New(20, 6, 0)
	pane.Feed([]byte("\x1b[31mred text runs past\x1b[0m\r\nline two\r\n0123456789abcdef"))
	v := NewView(10, 3)
	client := clientOf(10, 3)
	client.Feed(v.Update(pane))
	if got, want := client.Capture(0), "red text r\nline two\n0123456789\n"; got != want {
		t.Fatalf("client shows %q, want %q", got, want)
	}
	checkView(t, "clip", pane, client, v)
	// The pane's cursor (column 16, row 2) is outside: hidden.
	if client.modes.CursorVisible {
		t.Fatal("cursor outside the viewport is shown")
	}
}

func TestViewPadsLargerClient(t *testing.T) {
	pane := New(8, 2, 0)
	pane.Feed([]byte("abc\r\n\x1b[44mxyz\x1b[0m"))
	v := NewView(30, 10)
	client := clientOf(30, 10)
	client.Feed([]byte(strings.Repeat("garbage!", 40))) // whatever was there before
	client.Feed(v.Update(pane))
	if got, want := client.Capture(0), "abc\nxyz\n"+strings.Repeat("\n", 8); got != want {
		t.Fatalf("client shows %q, want %q", got, want)
	}
	checkView(t, "pad", pane, client, v)
	if !client.modes.CursorVisible || client.cx != 3 || client.cy != 1 {
		t.Fatalf("cursor %d,%d visible %v", client.cx, client.cy, client.modes.CursorVisible)
	}
}

func TestViewCutsWideGlyphAtTheEdge(t *testing.T) {
	pane := New(10, 2, 0)
	pane.Feed([]byte("abcd中文\r\n\x1b[42m中文中文中\x1b[0m"))
	v := NewView(5, 2) // 中 at columns 4-5 is cut in half
	client := clientOf(5, 2)
	client.Feed(v.Update(pane))
	if got, want := client.Capture(0), "abcd\n中文\n"; got != want {
		t.Fatalf("client shows %q, want %q", got, want)
	}
	checkView(t, "wide edge", pane, client, v)
	// The cut half keeps the glyph's background.
	if c := client.buf.lines[1].cells[4]; c.a.bg == 0 || c.flags != 0 {
		t.Fatalf("cut cell = %+v", c)
	}
}

func TestViewUpdatesOnlyChangedRows(t *testing.T) {
	pane := New(40, 10, 0)
	for i := range 10 {
		fmt.Fprintf(nopWriter{pane}, "row %d of the screen\r\n", i)
	}
	v := NewView(40, 10)
	client := clientOf(40, 10)
	client.Feed(v.Update(pane))
	if out := v.Update(pane); out != nil {
		t.Fatalf("no change produced %q", out)
	}
	pane.Feed([]byte("\x1b[3;5HX"))
	out := string(v.Update(pane))
	if strings.Contains(out, "\x1b[2J") || strings.Contains(out, "row") {
		t.Fatalf("one changed cell repainted more: %q", out)
	}
	if !strings.HasPrefix(out, "\x1b[?2026h") || !strings.HasSuffix(out, "\x1b[?2026l") {
		t.Fatalf("update not synchronized: %q", out)
	}
	client.Feed([]byte(out))
	checkView(t, "one cell", pane, client, v)
	// A cursor move alone is just a cursor move.
	pane.Feed([]byte("\x1b[1;1H"))
	if out := string(v.Update(pane)); out != "\x1b[?2026h\x1b[1H\x1b[?2026l" {
		t.Fatalf("cursor move = %q", out)
	}
}

type nopWriter struct{ s *Screen }

func (w nopWriter) Write(p []byte) (int, error) { w.s.Feed(p); return len(p), nil }

func TestViewFollowsPaneResize(t *testing.T) {
	pane := New(30, 8, 50)
	pane.Feed([]byte("first line\r\nsecond line\r\n\x1b[?1h\x1b[?2004h\x1b[?1000h\x1b[?1006h"))
	v := NewView(20, 5)
	client := clientOf(20, 5)
	client.Feed(v.Update(pane))
	checkView(t, "before", pane, client, v)
	pane.Resize(12, 3)
	pane.Feed([]byte("\x1b[H\x1b[2Jsmall now"))
	client.Feed(v.Update(pane))
	checkView(t, "pane shrank", pane, client, v)
	pane.Resize(50, 20)
	pane.Feed([]byte("\x1b[15;1Hfar down"))
	client.Feed(v.Update(pane))
	checkView(t, "pane grew", pane, client, v)
}

func TestViewCursorAndModes(t *testing.T) {
	pane := New(20, 5, 0)
	v := NewView(10, 5)
	client := clientOf(10, 5)
	client.Feed(v.Update(pane))
	checkView(t, "start", pane, client, v)
	pane.Feed([]byte("\x1b[?25l\x1b=\x1b[?1004h\x1b[5 q\x1b]2;my title\x07"))
	client.Feed(v.Update(pane))
	checkView(t, "modes on", pane, client, v)
	if client.cursorStyle != 5 {
		t.Fatalf("cursor style %d", client.cursorStyle)
	}
	pane.Feed([]byte("\x1b[?25h\x1b[2;15H")) // visible, but right of the viewport
	client.Feed(v.Update(pane))
	checkView(t, "cursor outside", pane, client, v)
	pane.Feed([]byte("\x1b[2;3H"))
	client.Feed(v.Update(pane))
	checkView(t, "cursor back", pane, client, v)
}

// A client that changes size is repainted in full at its new size.
func TestViewClientResize(t *testing.T) {
	pane := New(30, 10, 0)
	pane.Feed([]byte("hello\r\nworld\x1b[5;20Hthere"))
	v := NewView(10, 4)
	client := clientOf(10, 4)
	client.Feed(v.Update(pane))
	checkView(t, "small", pane, client, v)
	v.Resize(40, 12)
	client.Resize(40, 12)
	client.Feed(v.Update(pane))
	checkView(t, "grown", pane, client, v)
}

// viewStream is random program output exercising what a View must track:
// text with SGR, wide and combining glyphs, wrapping, scrolling (also inside
// a region), erasing, insertion and deletion, the alternate screen, modes,
// cursor visibility and titles.
func viewStream(rng *rand.Rand, cols, rows int) []byte {
	var b strings.Builder
	words := []string{"hello", "world", "naïve", "é", "über", "-", "|", "Ω", "pairmux", "中文", "測試", "😀", "한글", "ä"}
	for range 200 {
		switch rng.Intn(20) {
		case 0, 1, 2, 3, 4, 5:
			for range 1 + rng.Intn(10) {
				b.WriteString(words[rng.Intn(len(words))])
				if rng.Intn(3) == 0 {
					b.WriteByte(' ')
				}
			}
			if rng.Intn(2) == 0 {
				b.WriteString("\r\n")
			}
		case 6:
			fmt.Fprintf(&b, "\x1b[%d;%dH", 1+rng.Intn(rows+2), 1+rng.Intn(cols+2))
		case 7:
			fmt.Fprintf(&b, "\x1b[%d%c", rng.Intn(6), "ABCDEFGd"[rng.Intn(8)])
		case 8:
			fmt.Fprintf(&b, "\x1b[%dK", rng.Intn(3))
		case 9:
			fmt.Fprintf(&b, "\x1b[%dJ", rng.Intn(3))
		case 10:
			fmt.Fprintf(&b, "\x1b[%d%c", 1+rng.Intn(4), "@PXLMST"[rng.Intn(7)])
		case 11:
			codes := []string{"0", "1", "3", "4", "7", "31", "42", "38;5;200", "48;2;10;20;30", "4:3", "9", "2"}
			fmt.Fprintf(&b, "\x1b[%sm", codes[rng.Intn(len(codes))])
		case 12:
			top := 1 + rng.Intn(rows)
			fmt.Fprintf(&b, "\x1b[%d;%dr", top, top+rng.Intn(rows-top+1))
		case 13:
			b.WriteString([]string{"\x1b[?1049h", "\x1b[?1049l", "\x1b[?47h", "\x1b[?47l"}[rng.Intn(4)])
		case 14:
			b.WriteString([]string{"\x1b[?1h", "\x1b[?1l", "\x1b=", "\x1b>", "\x1b[?2004h", "\x1b[?2004l",
				"\x1b[?1000h", "\x1b[?1002h", "\x1b[?1000l", "\x1b[?1006h", "\x1b[?1006l", "\x1b[?1004h", "\x1b[?1004l"}[rng.Intn(13)])
		case 15:
			b.WriteString([]string{"\x1b[?25l", "\x1b[?25h"}[rng.Intn(2)])
		case 16:
			fmt.Fprintf(&b, "\x1b]2;title %d\x07", rng.Intn(100))
		case 17:
			b.WriteString([]string{"\x1b[4h", "\x1b[4l", "\x1b[?7l", "\x1b[?7h", "\x1b[?6h", "\x1b[?6l", "\x1b7", "\x1b8"}[rng.Intn(8)])
		case 18:
			b.WriteString(strings.Repeat("=", rng.Intn(2*cols)))
		case 19:
			b.WriteString("\r\n\r\n\n\x1bM\x1bD")
		}
	}
	return []byte(b.String())
}

// Replaying random output into a pane, and the View's updates into a client
// emulator, the client always shows exactly the clipped or padded pane —
// across pane resizes, client resizes and arbitrary chunking (the coalescing
// a server does by updating only every so often).
func TestViewRandomReplay(t *testing.T) {
	seeds := 300
	if testing.Short() {
		seeds = 50
	}
	for seed := 1; seed <= seeds; seed++ {
		rng := rand.New(rand.NewSource(int64(seed)))
		pcols, prows := 2+rng.Intn(40), 1+rng.Intn(14)
		if seed%3 == 0 {
			pcols, prows = 20+rng.Intn(60), 8+rng.Intn(20) // randomStream's minimum
		}
		pane := New(pcols, prows, rng.Intn(30))
		vcols, vrows := 1+rng.Intn(50), 1+rng.Intn(16)
		v := NewView(vcols, vrows)
		client := clientOf(vcols, vrows)
		var data []byte
		if seed%3 == 0 {
			data, _ = randomStream(seed, pcols, prows, seed%2 == 0)
		} else {
			data = viewStream(rng, pcols, prows)
		}
		for i, chunk := range randomChunks(data, rng, 1+rng.Intn(200)) {
			pane.Feed(chunk)
			switch rng.Intn(25) {
			case 0:
				pane.Resize(2+rng.Intn(40), 1+rng.Intn(14))
			case 1:
				vcols, vrows = 1+rng.Intn(50), 1+rng.Intn(16)
				v.Resize(vcols, vrows)
				client.Resize(vcols, vrows)
			}
			if rng.Intn(3) == 0 {
				continue // coalesced: the next update covers this chunk too
			}
			if joinsNeighbours(pane) {
				break // cannot be redrawn cell by cell; see joinsNeighbours
			}
			client.Feed(v.Update(pane))
			checkView(t, fmt.Sprintf("seed %d chunk %d", seed, i), pane, client, v)
		}
	}
}

func BenchmarkViewUpdateBusyScreen(b *testing.B) {
	pane := New(220, 50, 1000)
	v := NewView(120, 40)
	line := []byte("\x1b[32mINFO\x1b[0m compiling package github.com/example/project/internal/thing ... ok\r\n")
	b.ResetTimer()
	for range b.N {
		pane.Feed(line)
		_ = v.Update(pane)
	}
}
