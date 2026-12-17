package mux

import (
	"errors"
	"strings"
)

// Paster is implemented by multiplexers that can hand a pane text as one
// paste. An agent's terminal UI reads typed text key by key: a line break is
// Enter, and a burst of keys followed at once by Enter is read as part of a
// paste, so the Enter that was meant to submit it is kept as text. A paste
// the program asked to have marked (bracketed paste, DECSET 2004) has
// neither problem: the program is told where it starts and ends.
type Paster interface {
	// SendPaste delivers text to the pane's program in one write. When the
	// program has asked for bracketed paste the text goes between the paste
	// markers and bracketed is true; otherwise, or when the multiplexer
	// cannot tell (a tmux that predates the bracket_paste_flag format), it
	// is typed as SendLiteral types it and bracketed is false.
	// ErrPasteUnsupported means this multiplexer cannot paste at all (a
	// built-in server started by an older pairmux).
	SendPaste(paneID, text string) (bracketed bool, err error)
}

// ErrPasteUnsupported reports a multiplexer that cannot paste.
var ErrPasteUnsupported = errors.New("pasting is not supported by this multiplexer")

// Bracketed-paste markers (xterm's DECSET 2004 protocol).
const (
	PasteStart = "\x1b[200~"
	PasteEnd   = "\x1b[201~"
)

// SendPaste pastes text through m, falling back to typing it literally when
// m cannot paste.
func SendPaste(m Mux, paneID, text string) (bracketed bool, err error) {
	if p, ok := m.(Paster); ok {
		bracketed, err = p.SendPaste(paneID, text)
		if !errors.Is(err, ErrPasteUnsupported) {
			return bracketed, err
		}
	}
	return false, m.SendLiteral(paneID, text)
}

// PasteText makes text safe to deliver as a paste: line breaks become LF,
// and every other control character but a tab is dropped. An ESC in
// particular must not survive: ESC [ 2 0 1 ~ inside the text would end the
// paste early and turn the rest of it into keystrokes.
func PasteText(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	clean := true
	for i := 0; i < len(text); i++ {
		if c := text[i]; (c < 0x20 && c != '\n' && c != '\t') || c == 0x7f {
			clean = false
			break
		}
	}
	if clean {
		return text
	}
	var b strings.Builder
	b.Grow(len(text))
	for i := 0; i < len(text); i++ {
		switch c := text[i]; {
		case c == '\r':
			b.WriteByte('\n')
		case (c < 0x20 && c != '\n' && c != '\t') || c == 0x7f:
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}
