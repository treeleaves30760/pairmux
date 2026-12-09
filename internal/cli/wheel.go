package cli

import (
	"errors"
	"fmt"
	"unicode/utf8"

	"github.com/treeleaves30760/pairmux/internal/mux"
	"github.com/treeleaves30760/pairmux/internal/output"
)

// send --key WheelUp / WheelDown: one notch of a mouse wheel at the centre of
// the pane, which is how a full-screen program that keeps its own history —
// Claude Code, Codex and other agents' terminal UIs, on the alternate screen
// with no scrollback — is scrolled back. The event is encoded the way the
// program asked for mouse reports (ScreenInfo.MouseEncoding) and sent as
// exact bytes (send --hex's path). A program that asked for no mouse reports
// would read the bytes as typed text, so that is refused; PPage/NPage are
// what such programs scroll with.
//
// A built-in server from an older pairmux reports mouse tracking but not its
// encoding: SGR (1006) is assumed there, which every current full-screen
// program that enables mouse reports asks for.

const (
	keyWheelUp   = "WheelUp"
	keyWheelDown = "WheelDown"
)

func isWheelKey(k string) bool { return k == keyWheelUp || k == keyWheelDown }

// errNoMouse is wheelBytes' refusal for a program without mouse reports.
var errNoMouse = errors.New("the program has not enabled mouse reporting")

// x10Max is the largest coordinate the X10 encoding (one byte, offset 32)
// carries; utf8Max is the 1005 encoding's (a two-byte UTF-8 sequence).
const (
	x10Max  = 255 - 32
	utf8Max = 2047 - 32
)

// wheelBytes encodes one wheel notch (k is WheelUp or WheelDown) at the
// centre of a pane with screen s. Coordinates are 1-based; in the byte
// encodings they are clamped to what the encoding can carry, which is still
// inside the pane (its centre lies beyond that only on a screen more than
// twice as wide or tall).
func wheelBytes(k string, s mux.ScreenInfo) ([]byte, error) {
	if !s.Mouse {
		return nil, errNoMouse
	}
	button := 64 // wheel up
	if k == keyWheelDown {
		button = 65
	}
	x, y := max((s.Cols+1)/2, 1), max((s.Rows+1)/2, 1)
	switch s.MouseEncoding {
	case mux.MouseSGR, "":
		return fmt.Appendf(nil, "\x1b[<%d;%d;%dM", button, x, y), nil
	case mux.MouseURXVT:
		return fmt.Appendf(nil, "\x1b[%d;%d;%dM", 32+button, x, y), nil
	case mux.MouseUTF8:
		b := []byte{0x1b, '[', 'M', byte(32 + button)}
		b = utf8.AppendRune(b, rune(32+min(x, utf8Max)))
		return utf8.AppendRune(b, rune(32+min(y, utf8Max))), nil
	default: // X10
		return []byte{0x1b, '[', 'M', byte(32 + button), byte(32 + min(x, x10Max)), byte(32 + min(y, x10Max))}, nil
	}
}

// sendKeySeq sends keys in order: runs of named keys with SendKeys, each
// wheel notch as its precomputed bytes (wheel[i] for keys[i]).
func (c *Ctx) sendKeySeq(paneID string, keys []string, wheel map[int][]byte) (int, bool) {
	var run []string
	flush := func() (int, bool) {
		if len(run) == 0 {
			return 0, false
		}
		err := c.Mux.SendKeys(paneID, run...)
		run = nil
		if err != nil {
			return c.muxErr(err), true
		}
		return 0, false
	}
	for i, k := range keys {
		b, ok := wheel[i]
		if !ok {
			run = append(run, k)
			continue
		}
		if rc, failed := flush(); failed {
			return rc, true
		}
		if rc, failed := c.sendBytes(paneID, b); failed {
			return rc, true
		}
	}
	return flush()
}

// wheelPayloads encodes every wheel key in keys for the pane's program,
// indexed by position, or refuses (rc, true) when it cannot be done.
func (c *Ctx) wheelPayloads(name, paneID string, keys []string) (map[int][]byte, int, bool) {
	var wheel map[int][]byte
	var screen *mux.ScreenInfo
	for i, k := range keys {
		if !isWheelKey(k) {
			continue
		}
		if screen == nil {
			s, err := c.Mux.PaneScreen(paneID)
			if errors.Is(err, mux.ErrFitUnsupported) {
				return nil, c.fail(output.CodeTmux,
					"the running built-in multiplexer is from an older pairmux and cannot report the program's mouse mode (--key "+k+")",
					fmt.Sprintf("pairmux send %s --key PPage   # scroll with the keyboard instead, or restart the built-in multiplexer once its terminals are no longer needed (pairmux kill --all)", name)), true
			}
			if err != nil {
				return nil, c.muxErr(err), true
			}
			screen = &s
		}
		b, err := wheelBytes(k, *screen)
		if err != nil {
			return nil, c.fail(output.CodeBadArgs, fmt.Sprintf("--key %s: %v, so a wheel event would arrive as typed text", k, err),
				fmt.Sprintf("pairmux send %s --key PPage   # scroll with the keyboard instead (NPage goes back down)", name)), true
		}
		if wheel == nil {
			wheel = map[int][]byte{}
		}
		wheel[i] = b
	}
	return wheel, 0, false
}
