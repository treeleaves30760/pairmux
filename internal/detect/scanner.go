// Package detect turns pairmux's raw.log byte stream into completion signals.
// It provides a stateful, incremental scanner for OSC 133 shell-integration
// marks and the pairmux sentinel sequence, plus the waiting/status-derivation
// helpers built on top of a terminal's journal.
package detect

import (
	"bytes"
	"strconv"
	"strings"

	"github.com/treeleaves30760/pairmux/internal/core"
)

// MarkKind identifies a recognized OSC mark.
type MarkKind int

const (
	MarkA        MarkKind = iota // OSC 133;A — prompt start
	MarkB                        // OSC 133;B — prompt end / command start (input)
	MarkC                        // OSC 133;C — command output start
	MarkD                        // OSC 133;D[;exit] — command finished
	MarkSentinel                 // OSC 7779;p;exit — pairmux run sentinel
	MarkBoundary                 // core.SentinelBoundary text — where a sentinel's output ends
)

func (k MarkKind) String() string {
	switch k {
	case MarkA:
		return "A"
	case MarkB:
		return "B"
	case MarkC:
		return "C"
	case MarkD:
		return "D"
	case MarkSentinel:
		return "sentinel"
	case MarkBoundary:
		return "boundary"
	default:
		return "unknown"
	}
}

// Mark is a recognized sequence located in the stream. Start and End are
// absolute stream offsets: Start is the offset of the leading ESC (for a
// boundary, of its first byte), End is the offset one past the sequence's last
// byte. ExitCode is -1 when absent.
type Mark struct {
	Kind     MarkKind
	ExitCode int
	Start    int64
	End      int64
}

const (
	esc = 0x1b // ESC
	bel = 0x07 // BEL, one of the two OSC terminators

	// payloadCap bounds the bytes collected after an OSC introducer. An
	// introducer that runs this long without a BEL or ST terminator is
	// abandoned so a malformed/binary stream cannot swallow later marks.
	payloadCap = 160
)

type scanState int

const (
	stGround scanState = iota // outside any escape sequence
	stEsc                     // saw ESC in ground
	stOSC                     // collecting OSC payload after ESC ]
	stOSCEsc                  // saw ESC inside an OSC (possible ST, or restart)
)

// Scanner incrementally recognizes OSC marks across arbitrarily-split chunks.
// A single Scanner must be fed the stream in order; sequences may straddle Feed
// boundaries. It is not safe for concurrent use.
type Scanner struct {
	state     scanState
	pos       int64  // absolute offset of the next byte to consume
	markStart int64  // offset of the ESC that began the current OSC
	payload   []byte // OSC payload bytes collected so far (excludes ESC ] and terminator)
	bnd       int    // bytes of core.SentinelBoundary matched so far in ground state
}

// NewScanner returns a Scanner whose first fed byte sits at absolute offset base.
func NewScanner(base int64) *Scanner {
	return &Scanner{state: stGround, pos: base}
}

// Feed consumes chunk and returns any marks that completed within it. Marks
// whose sequence began in an earlier Feed are reported here, at their true
// absolute offsets. The input is never modified.
func (s *Scanner) Feed(chunk []byte) []Mark {
	var marks []Mark
	for i := 0; i < len(chunk); i++ {
		if s.state == stGround && s.bnd == 0 {
			n := skippable(chunk[i:])
			i += n
			s.pos += int64(n)
			if i == len(chunk) {
				break
			}
		}
		b := chunk[i]
		off := s.pos
		s.pos++

		switch s.state {
		case stGround:
			if b == esc {
				s.state = stEsc
				s.markStart = off
				s.bnd = 0
			} else if s.matchBoundary(b) {
				start := s.pos - int64(len(core.SentinelBoundary))
				marks = append(marks, Mark{Kind: MarkBoundary, ExitCode: -1, Start: start, End: s.pos})
			}

		case stEsc:
			switch b {
			case ']':
				s.state = stOSC
				s.payload = s.payload[:0]
			case esc:
				// Consecutive ESC: restart the escape at this byte.
				s.markStart = off
			default:
				// Some other escape (CSI, charset, ...) — not ours.
				s.state = stGround
			}

		case stOSC:
			switch b {
			case bel:
				if m, ok := s.finish(off + 1); ok {
					marks = append(marks, m)
				}
				s.state = stGround
			case esc:
				// Possible ST terminator (ESC \) or a fresh sequence.
				s.state = stOSCEsc
			default:
				s.payload = append(s.payload, b)
				if len(s.payload) > payloadCap {
					// Abandon the over-long introducer. The collected bytes
					// held neither ESC nor BEL, so nothing recoverable is
					// dropped; later marks are still detected.
					s.state = stGround
					s.payload = s.payload[:0]
				}
			}

		case stOSCEsc:
			switch b {
			case '\\':
				// ST terminator (ESC \).
				if m, ok := s.finish(off + 1); ok {
					marks = append(marks, m)
				}
				s.state = stGround
			case ']':
				// The ESC started a new OSC; restart from that ESC.
				s.state = stOSC
				s.markStart = off - 1
				s.payload = s.payload[:0]
			case esc:
				// Another ESC — cancel this OSC, keep the new ESC pending.
				s.state = stEsc
				s.markStart = off
			default:
				// Stray ESC cancelled the OSC; nothing to emit.
				s.state = stGround
			}
		}
	}
	return marks
}

// skippable returns how many leading bytes of b a Scanner in its ground state
// can pass over without looking at them one by one: none of them is an ESC or
// belongs to a boundary. Program output is nearly all such bytes, and a
// training run or a build leaves hundreds of megabytes of it.
func skippable(b []byte) int {
	const pat = core.SentinelBoundary
	end := bytes.IndexByte(b, esc)
	text := b
	if end >= 0 {
		text = b[:end]
	}
	if i := bytes.Index(text, []byte(pat)); i >= 0 {
		return i
	}
	if end >= 0 {
		return end
	}
	// A boundary can begin in the last bytes and go on in the next chunk.
	return max(0, len(b)-(len(pat)-1))
}

// matchBoundary advances the match of core.SentinelBoundary by one ground-state
// byte and reports whether that byte completed it. The match lives in the
// Scanner, so a boundary split across Feed calls is still found. On a mismatch
// it falls back to the longest boundary prefix that ends the bytes seen, since
// a repeated character can restart a match inside a partial one.
func (s *Scanner) matchBoundary(b byte) bool {
	const pat = core.SentinelBoundary
	if pat[s.bnd] == b {
		s.bnd++
	} else if s.bnd > 0 {
		seen := pat[:s.bnd] + string([]byte{b})
		s.bnd = 0
		for n := len(seen) - 1; n > 0; n-- {
			if strings.HasPrefix(pat, seen[len(seen)-n:]) {
				s.bnd = n
				break
			}
		}
	}
	if s.bnd == len(pat) {
		s.bnd = 0
		return true
	}
	return false
}

// finish parses the collected payload into a Mark ending at absolute offset end
// (one past the terminator). ok is false for OSC sequences we do not recognize.
func (s *Scanner) finish(end int64) (Mark, bool) {
	fields := strings.Split(string(s.payload), ";")
	switch fields[0] {
	case "133":
		if len(fields) < 2 || len(fields[1]) != 1 {
			return Mark{}, false
		}
		var kind MarkKind
		switch fields[1] {
		case "A":
			kind = MarkA
		case "B":
			kind = MarkB
		case "C":
			kind = MarkC
		case "D":
			kind = MarkD
		default:
			return Mark{}, false
		}
		return Mark{Kind: kind, ExitCode: exitFrom(fields, 2), Start: s.markStart, End: end}, true

	case "7779":
		// pairmux sentinel: 7779;p;<exit>
		if len(fields) < 3 || fields[1] != "p" {
			return Mark{}, false
		}
		return Mark{Kind: MarkSentinel, ExitCode: exitFrom(fields, 2), Start: s.markStart, End: end}, true
	}
	return Mark{}, false
}

// exitFrom parses fields[idx] as an exit code, returning -1 when absent or
// non-numeric.
func exitFrom(fields []string, idx int) int {
	if idx >= len(fields) {
		return -1
	}
	v, err := strconv.Atoi(strings.TrimSpace(fields[idx]))
	if err != nil {
		return -1
	}
	return v
}
