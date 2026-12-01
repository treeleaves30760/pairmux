package export

import (
	"unicode/utf8"

	"github.com/treeleaves30760/pairmux/internal/vt"
)

// The tokenizer splits a terminal byte stream into units that are never cut:
// one printable character, one control, or one whole escape sequence. Every
// later stage (redaction, timing, cast events, the HTML renderer) works in
// whole tokens, so an export can never split a multi-byte UTF-8 character or
// an escape sequence across two events.

type tokKind uint8

const (
	tkText    tokKind = iota // a printable character (invalid UTF-8 becomes U+FFFD)
	tkTab                    // '\t': text, but never masked (it is layout, not content)
	tkNewline                // '\n'
	tkCtl                    // any other C0 control or DEL: kept, not text
	tkSeq                    // a complete ESC/CSI sequence: kept, not text
	tkDrop                   // removed from the export: OSC/DCS/SOS/PM/APC strings,
	// device queries, aborted sequences
)

// token is one unit of the stream. off is the absolute raw.log offset of its
// first byte and n its length in raw bytes.
type token struct {
	off  int64
	n    int32
	kind tokKind
	w    int8 // display width of a tkText
	view byte // for a tkSeq: a byte it stands for in the text view (' '), or 0
	r    rune // for a tkText
	bad  bool // a tkText made of bytes that are not UTF-8 (shown as U+FFFD)
	// brk marks a control or sequence that moves the cursor to another row
	// (or far along this one), or clears the screen: it ends a line of the
	// text view just as a newline does. Set by the redaction stream, which
	// tracks the cursor (see stream.place).
	brk bool
	// row and col are the cursor position before the token, and gen the
	// screen generation (bumped by a clear, a reset or an alternate-screen
	// switch); set by the redaction stream.
	row, col int32
	gen      uint32
}

func (t token) end() int64 { return t.off + int64(t.n) }

type tstate uint8

const (
	stGround tstate = iota
	stUTF8
	stEsc
	stEscInter
	stCSI
	stStr
	stStrEsc
)

const (
	maxStr = 64 << 10 // an OSC/DCS/... longer than this is dropped in pieces
	maxCSI = 256      // a longer CSI is dropped as garbage
)

// tokenizer is a streaming state machine. Feed it consecutive slices of the
// stream; it calls emit once per completed token, in order. A sequence or
// character still incomplete at the end of a slice is carried over.
type tokenizer struct {
	st       tstate
	start    int64 // absolute offset of the token in progress
	pos      int64 // absolute offset of the next byte
	need     int   // UTF-8: total bytes of the character in progress
	ubuf     [utf8.UTFMax]byte
	un       int
	csiPriv  byte // first parameter byte when it is one of "<=>?"
	csiInter byte // last intermediate byte of a CSI
	strLen   int
	emit     func(token)
}

func newTokenizer(base int64, emit func(token)) *tokenizer {
	return &tokenizer{start: base, pos: base, emit: emit}
}

func (z *tokenizer) tok(kind tokKind) {
	z.emit(token{off: z.start, n: int32(z.pos - z.start), kind: kind})
	z.start = z.pos
}

func (z *tokenizer) text(r rune) {
	w := vt.RuneWidth(r)
	z.emit(token{off: z.start, n: int32(z.pos - z.start), kind: tkText, w: int8(w), r: r})
	z.start = z.pos
}

// bad emits the bytes since the token start as one U+FFFD.
func (z *tokenizer) bad() {
	z.emit(token{off: z.start, n: int32(z.pos - z.start), kind: tkText, w: 1, r: utf8.RuneError, bad: true})
	z.start = z.pos
}

// feed consumes p, the bytes at the tokenizer's current position.
func (z *tokenizer) feed(p []byte) {
	for i := 0; i < len(p); {
		b := p[i]
		switch z.st {
		case stGround:
			z.pos++
			i++
			switch {
			case b == 0x1b:
				z.st = stEsc
			case b == '\n':
				z.tok(tkNewline)
			case b == '\t':
				z.tok(tkTab)
			case b < 0x20 || b == 0x7f:
				z.tok(tkCtl)
			case b < 0x80:
				z.emit(token{off: z.start, n: 1, kind: tkText, w: 1, r: rune(b)})
				z.start = z.pos
			default:
				n := utf8Len(b)
				if n == 0 {
					z.bad() // stray continuation byte or C1/8-bit byte
					continue
				}
				z.ubuf[0], z.un, z.need = b, 1, n
				z.st = stUTF8
			}
		case stUTF8:
			if b&0xc0 != 0x80 {
				// Truncated character: what we have is one U+FFFD, and b
				// starts afresh.
				z.st = stGround
				z.bad()
				continue
			}
			z.pos++
			i++
			z.ubuf[z.un] = b
			z.un++
			if z.un == z.need {
				z.st = stGround
				r, size := utf8.DecodeRune(z.ubuf[:z.un])
				if size != z.un || r == utf8.RuneError {
					z.bad()
				} else {
					z.text(r)
				}
			}
		case stEsc:
			z.pos++
			i++
			switch {
			case b == '[':
				z.st, z.csiPriv, z.csiInter = stCSI, 0, 0
			case b == ']' || b == 'P' || b == 'X' || b == '^' || b == '_':
				z.st, z.strLen = stStr, 0
			case b == 0x1b:
				// ESC ESC: the first is dropped, the second starts over.
				z.pos--
				z.tok(tkDrop)
				z.pos++
			case b == 0x18 || b == 0x1a:
				z.st = stGround
				z.tok(tkDrop)
			case b >= 0x20 && b <= 0x2f:
				z.st = stEscInter
			case b >= 0x30 && b <= 0x7e:
				z.st = stGround
				z.tok(tkSeq)
			default:
				// A C0 control or DEL right after ESC: the escape is dropped
				// and the control is kept as itself.
				z.st = stGround
				z.pos--
				i--
				z.tok(tkDrop)
			}
		case stEscInter:
			z.pos++
			i++
			switch {
			case b >= 0x20 && b <= 0x2f:
				if z.pos-z.start > 16 {
					z.st = stGround
					z.tok(tkDrop)
				}
			case b >= 0x30 && b <= 0x7e:
				z.st = stGround
				z.tok(tkSeq)
			default:
				z.st = stGround
				z.pos--
				i--
				z.tok(tkDrop)
			}
		case stCSI:
			switch {
			case b >= 0x40 && b <= 0x7e:
				z.pos++
				i++
				z.st = stGround
				kind, view := csiKind(z.csiPriv, z.csiInter, b)
				z.emit(token{off: z.start, n: int32(z.pos - z.start), kind: kind, view: view})
				z.start = z.pos
			case b >= 0x20 && b <= 0x3f:
				z.pos++
				i++
				if b >= 0x3c && b <= 0x3f && z.pos-z.start == 3 {
					z.csiPriv = b
				}
				if b <= 0x2f {
					z.csiInter = b
				}
				if z.pos-z.start > maxCSI {
					z.st = stGround
					z.tok(tkDrop)
				}
			default:
				// ESC, CAN, SUB, other controls, or 8-bit bytes: the sequence
				// is aborted and dropped, and the byte is handled afresh.
				z.st = stGround
				z.tok(tkDrop)
			}
		case stStr:
			switch {
			case b == 0x07:
				z.pos++
				i++
				z.st = stGround
				z.tok(tkDrop)
			case b == 0x1b:
				z.pos++
				i++
				z.st = stStrEsc
			case b == 0x18 || b == 0x1a:
				z.pos++
				i++
				z.st = stGround
				z.tok(tkDrop)
			default:
				z.pos++
				i++
				z.strLen++
				if z.strLen >= maxStr {
					// Drop what we have; the rest of the string keeps being
					// dropped as it arrives.
					z.tok(tkDrop)
					z.strLen = 0
				}
			}
		case stStrEsc:
			if b == '\\' {
				z.pos++
				i++
				z.st = stGround
				z.tok(tkDrop)
				continue
			}
			// Any other byte ends the string; the ESC starts a new sequence.
			z.pos--
			z.tok(tkDrop)
			z.pos++
			z.st = stEsc
		}
	}
}

// flush ends the stream: an incomplete token is dropped (an incomplete
// character becomes U+FFFD).
func (z *tokenizer) flush() {
	if z.pos == z.start {
		return
	}
	if z.st == stUTF8 {
		z.bad()
	} else {
		z.tok(tkDrop)
	}
	z.st = stGround
}

// utf8Len is the length of the UTF-8 sequence a lead byte starts, or 0 for a
// byte that cannot start one.
func utf8Len(b byte) int {
	switch {
	case b >= 0xc2 && b <= 0xdf:
		return 2
	case b >= 0xe0 && b <= 0xef:
		return 3
	case b >= 0xf0 && b <= 0xf4:
		return 4
	}
	return 0
}

// csiKind decides what happens to a complete CSI sequence. Queries and
// reports that ask the viewer's terminal to answer or change its window are
// dropped: they draw nothing, and in a cast replayed with `asciinema play` the
// viewer's own terminal would act on them. Cursor motion stands for a space in
// the text view, so text a program positions with cursor moves (ConPTY does
// this instead of writing spaces) still reads as separate words to the rules.
func csiKind(priv, inter, final byte) (tokKind, byte) {
	switch final {
	case 'n', 'c', 't':
		return tkDrop, 0 // DSR/CPR, DA, XTWINOPS
	case 'p':
		if inter == '$' {
			return tkDrop, 0 // DECRQM
		}
	case 'q':
		if priv == '>' {
			return tkDrop, 0 // XTVERSION
		}
	case 'u':
		if priv != 0 {
			return tkDrop, 0 // kitty keyboard protocol
		}
	}
	if priv == 0 && inter == 0 {
		switch final {
		case 'A', 'B', 'C', 'D', 'E', 'F', 'G', 'H', 'f', '`', 'd', 'a', 'e':
			return tkSeq, ' '
		}
	}
	return tkSeq, 0
}
