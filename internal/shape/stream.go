package shape

import (
	"bytes"
	"io"
	"iter"
	"slices"
	"strings"
)

// streamBlock is how much raw output Lines reads at a time.
const streamBlock = 1 << 20

// Stream cleans raw output that arrives in pieces. It gives the lines that
// StripANSI(CollapseCR(all of it)) would, and holds only the output that later
// bytes can still change: the line being written, without the progress redraws
// a \r has already overwritten. A training run that redraws one line for a day
// therefore costs one line, not a day of output.
//
// The zero value is ready to use.
type Stream struct {
	buf  []byte
	scan int // bytes of buf that step has read

	lineEnd int  // just past the last \n outside an escape sequence, or 0
	redraw  int  // just past the last \r that later text has overwritten, or 0
	cr      int  // just past a \r with no text after it yet, or 0
	trailer bool // what follows that \r may still be part of a PROMPT_SP trailer
	keep    bool // this line has a cut-off escape, so none of it is given up early

	text    bool // the line being written has had text
	past    bool // a line with text is complete
	redrawn bool // see Redrawn
}

// Add takes the next piece of output and returns the lines it completed.
func (s *Stream) Add(chunk []byte) []string {
	s.buf = append(s.buf, chunk...)
	s.step()
	var lines []string
	from := 0
	if s.lineEnd > 0 {
		lines = splitShaped(s.buf[:s.lineEnd])
		lines = lines[:len(lines)-1] // what follows the last \n: nothing
		from = s.lineEnd
	}
	if s.redraw > from {
		// Only PROMPT_SP trailers can have ended a line in here. The text after
		// the last of them was overwritten.
		if over := s.buf[from:s.redraw]; bytes.Contains(over, promptSPTail) {
			kept := splitShaped(over)
			lines = append(lines, kept[:len(kept)-1]...)
		}
		from = s.redraw
	}
	if from > 0 {
		s.buf = append(s.buf[:0], s.buf[from:]...)
		s.scan -= from
		if s.cr > 0 {
			s.cr -= from
		}
		s.lineEnd, s.redraw = 0, 0
	}
	return lines
}

// Rest returns what the output after the last completed line reads as now. It
// is usually one line; more output can still change it.
func (s *Stream) Rest() []string { return splitShaped(s.buf) }

// Pending is how many of the last bytes added belong to a line that is not
// complete; a new Stream can go on from where they begin.
func (s *Stream) Pending() int { return len(s.buf) }

// Held is how many of the Pending bytes follow the end of a line that an escape
// sequence without an end yet may have swallowed, that end included.
func (s *Stream) Held() int {
	open := s.buf[s.scan:] // step stops where such a sequence begins
	if at := bytes.IndexByte(open, '\n'); at >= 0 {
		return len(open) - at
	}
	return 0
}

// Redrawn reports whether the first line with text was written over after a \r.
func (s *Stream) Redrawn() bool { return s.redrawn }

// Clone returns a copy that takes further output on its own.
func (s *Stream) Clone() Stream {
	c := *s
	c.buf = slices.Clone(s.buf)
	return c
}

func splitShaped(raw []byte) []string {
	return strings.Split(string(StripANSI(CollapseCR(raw))), "\n")
}

// step reads the bytes of buf it has not read, as far as the last escape
// sequence that is not complete, and notes where lines end and redraws begin.
func (s *Stream) step() {
	b := s.buf
	for s.scan < len(b) {
		i := s.scan
		switch c := b[i]; c {
		case 0x1b:
			if i+1 >= len(b) {
				return
			}
			switch b[i+1] {
			case '[':
				end := i + 2
				for end < len(b) && b[end] >= 0x20 && b[end] <= 0x3f {
					end++
				}
				if end == len(b) {
					return
				}
				s.scan = skipCSI(b, i)
			case ']', 'P', '_', 'X', '^':
				end := skipStringSeq(b, i)
				if end == len(b) {
					return // it may have no end yet
				}
				if end == i+1 {
					// Given up, on evidence a shorter stretch of buf does not
					// show. A NUL is dropped later as the ESC would be.
					b[i] = 0
				}
				s.scan = end
			case 0x1b, '%':
				// A sequence cut short, perhaps right before a trailer. The two
				// then read as something else than each alone: leave this line
				// to CollapseCR, whole.
				s.scan, s.cr, s.keep = i+2, 0, true
			default:
				s.scan = i + 2
			}
		case '\n':
			s.scan++
			s.lineEnd, s.redraw, s.cr, s.keep = s.scan, 0, 0, false
			s.past, s.text = s.past || s.text, false
		case '\r':
			s.scan++
			s.cr, s.trailer = s.scan, endsPromptSP(b[:i])
			s.past = s.past || s.text && s.trailer // it ends the line
		default:
			if s.cr > 0 && c == '%' {
				s.trailer = true // perhaps the start of one
			} else if s.cr > 0 && (c != ' ' || !s.trailer) {
				s.redrawn = s.redrawn || s.text && !s.past
				if !s.keep {
					s.redraw = s.cr
				}
				s.cr = 0
			}
			s.text = s.text || c > ' '
			s.scan++
		}
	}
}

// promptSPTail is in every match of promptSPRe.
var promptSPTail = []byte("        \r")

// endsPromptSP reports whether a \r right after b can be the one that ends the
// pad of a PROMPT_SP trailer (promptSPRe), after an inverse '%' and spaces. A
// " \r" after it then belongs to the trailer too.
func endsPromptSP(b []byte) bool {
	text := bytes.TrimRight(b, " ")
	if len(b)-len(text) < len(promptSPTail)-1 || len(text) == 0 {
		return false
	}
	last := text[len(text)-1]
	return last == '%' || last == 'm'
}

// Lines yields the lines of r as the package's text steps leave them: redraws
// and escape sequences resolved, the echo of cmd dropped as DropEchoedCommand
// does, blank lines at the end left out. Joined with \n they are what the same
// steps make of the whole output in memory; output with no text yields nothing.
// It stops early at a read error, as a journal's readers do.
func Lines(r io.Reader, cmd string) iter.Seq[string] {
	return func(yield func(string) bool) {
		var (
			s      Stream
			lead   []string // the first lines, until the echo can be looked for
			text   int      // how many of them are not blank
			blanks []string // blank lines that are left out if nothing follows
			echo   = cmd != ""
		)
		emit := func(line string) bool {
			if strings.TrimSpace(line) == "" {
				blanks = append(blanks, line)
				return true
			}
			for _, b := range blanks {
				if !yield(b) {
					return false
				}
			}
			blanks = blanks[:0]
			return yield(line)
		}
		flushLead := func() bool {
			echo = false
			if text == 0 {
				return true // nothing but blank lines, and no more to come
			}
			rest := dropEcho(strings.Join(lead, "\n"), cmd, s.Redrawn())
			last := lead[len(lead)-1]
			lead = nil
			if rest == "" && last != "" {
				return true // the echo was all of it
			}
			for line := range strings.SplitSeq(rest, "\n") {
				if !emit(line) {
					return false
				}
			}
			return true
		}
		take := func(lines []string) bool {
			for _, line := range lines {
				if !echo {
					if !emit(line) {
						return false
					}
					continue
				}
				lead = append(lead, line)
				if strings.TrimSpace(line) != "" {
					text++
				}
				if text > maxEchoWrapLines && !flushLead() {
					return false
				}
			}
			return true
		}
		block := make([]byte, streamBlock)
		first := true
		for {
			n, err := io.ReadFull(r, block)
			from := 0
			if first {
				if from = afterEcho(block[:n], cmd); from > 0 {
					echo = false
				}
				first = false
			}
			if n > 0 && !take(s.Add(block[from:n])) {
				return
			}
			if err != nil {
				break
			}
		}
		if take(s.Rest()) && echo {
			flushLead()
		}
	}
}

// RenderFrom is Render for output that is read piece by piece. It holds the
// lines it returns, never the whole output.
func RenderFrom(r io.Reader, cmd string, head, tail int) (string, int) {
	head, tail = max(head, 0), max(tail, 0)
	var first, last []string // last is a ring once it is full
	n, started := 0, false
	for line := range Lines(r, cmd) {
		if !started && strings.TrimSpace(line) == "" {
			continue
		}
		started = true
		if n < head {
			first = append(first, line)
		} else if len(last) < tail {
			last = append(last, line)
		} else if tail > 0 {
			last[(n-head)%tail] = line
		}
		n++
	}
	omitted := n - len(first) - len(last)
	kept := first
	if omitted > 0 {
		kept = append(kept, truncMarker)
	}
	if omitted > 0 && tail > 0 {
		at := (n - head) % tail
		kept = append(append(kept, last[at:]...), last[:at]...)
	} else {
		kept = append(kept, last...)
	}
	return strings.Join(kept, "\n"), omitted
}

// TailFrom returns the last n lines of what Lines makes of r, and how many
// lines came before them.
func TailFrom(r io.Reader, cmd string, n int) (string, int) {
	ring := make([]string, 0, max(n, 0))
	count := 0
	for line := range Lines(r, cmd) {
		if len(ring) < n {
			ring = append(ring, line)
		} else if n > 0 {
			ring[count%n] = line
		}
		count++
	}
	if count <= len(ring) {
		return strings.Join(ring, "\n"), 0
	}
	at := 0
	if n > 0 {
		at = count % n
	}
	return strings.Join(slices.Concat(ring[at:], ring[:at]), "\n"), count - len(ring)
}
