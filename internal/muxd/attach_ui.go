package muxd

import (
	"bytes"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/treeleaves30760/pairmux/internal/vt"
)

type attachLayer int

const (
	noLayer attachLayer = iota
	hintLayer
	prefixLayer
	helpLayer
	noteLayer
	messageLayer
)

const (
	// keyGap is the longest pause inside one key: an Escape followed by
	// nothing for this long was the Escape key, not the start of a sequence.
	// The same pause separates a note's Enter from keys meant for the
	// program, so the rest of a multi-line paste a terminal delivered as
	// typing (no bracketed paste) is dropped rather than run by the program.
	keyGap = 50 * time.Millisecond
	// pasteGap is how long a bracketed paste may stall before its end marker
	// is given up on. Without it a lost marker would leave Ctrl-b dead, and
	// the human with no way to detach.
	pasteGap = 5 * time.Second
)

// attachUI belongs to one interactive client. Its screen follows exactly
// what the server sends this terminal, including an ignore-size viewport.
// Nothing about the layers travels over the connection. The lock serializes
// output, keys, resize and timers with each other and with terminal restore.
type attachUI struct {
	mu              sync.Mutex
	term            terminal
	opt             AttachOptions
	screen          *vt.Screen
	entered, closed bool

	layer          attachLayer
	message        string
	key            attachKey
	note           noteEditor
	expiry, redraw *time.Timer
	lastDraw       time.Time
	pasteAt        time.Time // when bytes of an unfinished paste last arrived
	mute           time.Time // input before this instant is the tail of a note's paste
}

func newAttachUI(t terminal, cols, rows int, opt AttachOptions) *attachUI {
	screen := vt.New(cols, rows, 0)
	screen.SetForwarding(false)
	opt.Label = layerASCII(opt.Label)
	return &attachUI{term: t, screen: screen, opt: opt}
}

func (u *attachUI) enter() {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.entered = true
	u.term.write([]byte(enterSeq))
	if u.opt.Hint {
		u.layer = hintLayer
		u.hideAfter(4 * time.Second)
		u.paint()
	}
}

func (u *attachUI) restore() {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.closed {
		return
	}
	u.closed = true
	u.stopExpiry()
	if u.redraw != nil {
		u.redraw.Stop()
	}
	if u.entered {
		u.term.write([]byte(leaveSeq))
	}
	u.term.restore()
}

func (u *attachUI) output(p []byte) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.closed {
		return
	}
	u.screen.Feed(p)
	if u.layer == noLayer {
		u.term.write(p)
	} else {
		u.paint()
	}
}

func (u *attachUI) resize(cols, rows int) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if !u.closed {
		u.screen.Resize(cols, rows)
		if u.layer != noLayer {
			u.paint()
		}
	}
}

func (u *attachUI) stopExpiry() {
	if u.expiry != nil {
		u.expiry.Stop()
		u.expiry = nil
	}
}

// The timer may already be waiting for the lock when the next key arrives.
// Only the timer that still owns the layer is allowed to close it.
func (u *attachUI) hideAfter(d time.Duration) {
	u.stopExpiry()
	var timer *time.Timer
	timer = time.AfterFunc(d, func() {
		u.mu.Lock()
		defer u.mu.Unlock()
		if u.expiry == timer && !u.closed {
			u.expiry = nil
			// A lone Escape cancels a note. An incomplete longer key
			// expires without making the next keystroke part of it.
			esc := string(u.key.seq) == "\x1b"
			u.key = attachKey{}
			if u.layer == noteLayer && !esc {
				return
			}
			u.layer = noLayer
			u.paint()
		}
	})
	u.expiry = timer
}

// paint coalesces changes while a layer is visible. Closing one restores
// the latest screen immediately, before raw output can resume.
func (u *attachUI) paint() {
	if u.layer == noLayer {
		u.term.write(u.screen.Render())
		return
	}
	if u.redraw != nil {
		return
	}
	if delay := time.Second/30 - time.Since(u.lastDraw); delay > 0 {
		u.redraw = time.AfterFunc(delay, func() {
			u.mu.Lock()
			defer u.mu.Unlock()
			u.redraw = nil
			if !u.closed && u.layer != noLayer {
				u.paint()
			}
		})
		return
	}
	overlay, cursor := u.overlay()
	frame := append([]byte("\x1b[?2026h"), u.screen.RenderWith([]byte(overlay))...)
	// RenderWith restores the program's modes. Suspend mouse reports
	// for the layer only, leaving the screen copy ready for Render.
	frame = append(frame, "\x1b[?9;1000;1002;1003l"...)
	frame = append(frame, cursor...)
	u.term.write(append(frame, "\x1b[?2026l"...))
	u.lastDraw = time.Now()
}

// input compacts the bytes for the program in place. An interactive layer
// owns its next key until the last byte, even across terminal reads.
func (u *attachUI) input(p []byte) ([]byte, AttachResult) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.closed {
		// The server ended the attach while the input reader was blocked.
		// Let that reader stop instead of taking another key after restore.
		return nil, AttachResult{Message: "terminal input closed"}
	}
	now := time.Now()
	if now.Before(u.mute) {
		// Text right behind a note's Enter is the rest of its paste. Ctrl-b
		// is never part of one: a command given at once is still obeyed.
		at := bytes.IndexByte(p, PrefixKey)
		if at < 0 {
			return nil, AttachResult{}
		}
		p, u.mute = p[at:], time.Time{}
	}
	if len(p) == 0 {
		return nil, AttachResult{}
	}
	if u.key.paste && now.Sub(u.pasteAt) > pasteGap {
		u.key = attachKey{}
	}
	defer func() {
		if u.key.paste {
			u.pasteAt = now
		}
	}()
	if u.layer == noLayer && !u.key.pending() && bytes.IndexByte(p, PrefixKey) < 0 && bytes.IndexByte(p, '\x1b') < 0 {
		return p, AttachResult{}
	}
	repaint := u.layer != noLayer
	u.stopExpiry()
	if u.layer == hintLayer {
		u.layer = noLayer // the startup hint lets the first key through
	}
	out := p[:0]
	for len(p) > 0 {
		b := p[0]
		p = p[1:]
		if u.layer == noLayer {
			// Pass every byte through immediately. Observe escape sequences
			// only to keep a pasted Ctrl-b from starting a command.
			if b == PrefixKey && !u.key.paste {
				u.key = attachKey{}
				u.layer = prefixLayer
			} else {
				out = append(out, b)
				if b == '\x1b' || u.key.pending() {
					u.key.next(b)
				}
			}
			continue
		}
		r, complete := u.key.next(b)
		if !complete || (u.key.paste && u.layer != noteLayer) {
			continue
		}
		switch u.layer {
		case noteLayer:
			if r == PrefixKey && !u.key.paste {
				u.layer = prefixLayer
				continue
			}
			switch u.note.key(r, u.key.paste) {
			case noteCancel:
				u.layer = noLayer
				p, u.mute = nil, now.Add(keyGap)
			case noteSubmit:
				// The rest of an unbracketed multi-line paste belongs to
				// the editor, in this read and in the ones right behind it.
				u.submitNote()
				p, u.mute = nil, now.Add(keyGap)
			}
		case prefixLayer, helpLayer:
			help := u.layer == helpLayer
			if help {
				p = nil
			}
			u.layer = noLayer
			switch r {
			case 'd', 'D':
				if !help || r == 'd' {
					return out, AttachResult{Detached: true}
				}
			case 's':
				if u.opt.Manager {
					return out, AttachResult{Detached: true, Manager: true}
				}
			case 'n':
				if u.opt.Note != nil {
					u.layer, u.note = noteLayer, noteEditor{}
				}
			case '?':
				if !help {
					u.layer = helpLayer
				}
			case 'r':
				repaint = true
			case PrefixKey:
				if !help {
					out = append(out, PrefixKey)
				}
			}
		case messageLayer:
			u.layer = noLayer
			if r == PrefixKey {
				u.layer = prefixLayer
			}
		}
	}
	// Once the opening paste marker is complete, only its matching end
	// releases the layer. A pause mid-paste must not expose the rest.
	if u.layer != noLayer && u.key.pending() && !u.key.paste {
		u.hideAfter(keyGap)
	}
	if repaint || u.layer != noLayer {
		u.paint()
	}
	return out, AttachResult{}
}

func (u *attachUI) submitNote() {
	if len(u.note.text) == 0 {
		u.layer = noLayer
		return
	}
	u.layer = messageLayer
	u.message = " note left for the agent "
	if u.opt.Label != "" {
		u.message += "driving " + u.opt.Label + " "
	}
	if err := u.opt.Note(string(u.note.text)); err != nil {
		u.message = " note not saved: " + layerASCII(err.Error()) + " "
	}
	u.hideAfter(2 * time.Second)
}

// Keep frames and labels single-column even on CJK terminals. In particular
// an error from the note callback must not be able to write control codes.
func layerASCII(s string) string {
	return strings.Map(func(r rune) rune {
		if r < ' ' || r > '~' {
			return '?'
		}
		return r
	}, s)
}

// overlay draws in absolute coordinates. Only the note editor needs to move
// the cursor again after RenderWith restores the program's modes.
func (u *attachUI) overlay() (string, string) {
	cols, rows := u.screen.Size()
	line := u.message
	switch u.layer {
	case hintLayer:
		line = " pairmux"
		if u.opt.Label != "" {
			line += ": " + u.opt.Label
		}
		line += " | Ctrl-b ? help | Ctrl-b d detach "
	case prefixLayer:
		line = " Ctrl-b: d detach | ? help"
		if u.opt.Note != nil {
			line += " | n note"
		}
		if u.opt.Manager {
			if u.opt.BackToManager {
				line += " | s back to manager"
			} else {
				line += " | s manager"
			}
		}
		line += " | r redraw | Ctrl-b send Ctrl-b "
	case helpLayer:
		return u.helpBox(cols, rows), ""
	case noteLayer:
		text, col := u.note.row(cols)
		return fmt.Sprintf("\x1b[%d;1H\x1b[7m%s\x1b[0m", rows, text),
			fmt.Sprintf("\x1b[?6l\x1b[?2004h\x1b[%d;%dH\x1b[?25h", rows, col)
	}
	return fmt.Sprintf("\x1b[%d;1H\x1b[7m%s\x1b[0m", rows, line[:min(cols, len(line))]), ""
}

func (u *attachUI) helpBox(cols, rows int) string {
	title := " pairmux"
	if u.opt.Label != "" {
		title += " - attached to " + u.opt.Label
	}
	lines := []string{
		title + " ",
		"What you type goes to the program in this terminal.",
		"",
		"  Ctrl-b d        detach; the terminal keeps running",
	}
	if u.opt.Manager {
		action := "session manager: every terminal, notes, history"
		if u.opt.BackToManager {
			action = "back to the session manager"
		}
		lines = append(lines, "  Ctrl-b s        "+action)
	}
	if u.opt.Note != nil {
		lines = append(lines, "  Ctrl-b n        leave a note for the agent driving this terminal")
	}
	lines = append(lines,
		"  Ctrl-b r        redraw the screen",
		"  Ctrl-b ?        this help",
		"  Ctrl-b Ctrl-b   send Ctrl-b to the program",
		"",
		"Press one of these keys now, or any other key to close.",
		"")
	width := 0
	for _, line := range lines {
		width = max(width, len(line)+4)
	}
	width = min(width, cols)
	x, y := 1+(cols-width)/2, 1+max(0, rows-len(lines))/2
	var box strings.Builder
	for i, line := range lines[:min(rows, len(lines))] {
		fmt.Fprintf(&box, "\x1b[%d;%dH", y+i, x)
		if i == 0 || i == len(lines)-1 || width < 5 {
			fmt.Fprintf(&box, "\x1b[7m%-*.*s\x1b[0m", width, width, line)
		} else {
			fmt.Fprintf(&box, "\x1b[7m \x1b[0m %-*.*s \x1b[7m \x1b[0m", width-4, width-4, line)
		}
	}
	return box.String()
}

// attachKey recognizes one key across reads. A non-text key completes
// with rune zero. Only the note editor uses text inside a bracketed paste.
type attachKey struct {
	seq   []byte // incomplete UTF-8 rune or escape sequence
	mouse int    // remaining bytes of a legacy mouse report
	paste bool
}

func (k *attachKey) pending() bool { return len(k.seq) != 0 || k.mouse != 0 }

func (k *attachKey) next(b byte) (rune, bool) {
	if k.mouse != 0 {
		k.mouse--
		return 0, k.mouse == 0
	}
	if b == '\x1b' {
		k.seq = append(k.seq[:0], b)
		return 0, false
	}
	if len(k.seq) == 0 && b < utf8.RuneSelf {
		return rune(b), true
	}
	if len(k.seq) == 0 || k.seq[0] != '\x1b' {
		k.seq = append(k.seq, b)
		if !utf8.FullRune(k.seq) {
			return 0, false
		}
		r, _ := utf8.DecodeRune(k.seq)
		k.seq = k.seq[:0]
		return r, true
	}
	if len(k.seq) == 1 {
		if b != '[' && b != 'O' {
			// Escape and a byte in one breath is a Meta chord (Option-
			// Backspace sends ESC DEL): a key with no text, not the Escape
			// that cancels a note. Escape alone is told by the pause after it.
			k.seq = k.seq[:0]
			return 0, true
		}
		k.seq = append(k.seq, b)
		return 0, false
	}
	if b >= 0x20 && b < 0x40 {
		// CSI and SS3 parameter/intermediate bytes. Keep only enough
		// to distinguish the two paste markers and unmodified CSI M.
		if len(k.seq) < 6 {
			k.seq = append(k.seq, b)
		}
		return 0, false
	}
	switch string(k.seq) + string(b) {
	case "\x1b[M":
		if !k.paste { // pasted CSI M must not eat the closing paste marker
			k.mouse = 3
		}
	case "\x1b[200~":
		k.paste = true
	case "\x1b[201~":
		k.paste = false
	}
	k.seq = k.seq[:0]
	return 0, k.mouse == 0
}

type noteEditor struct {
	text []rune
	cr   bool
}

type noteAction int

const (
	noteContinue noteAction = iota
	noteSubmit
	noteCancel
)

func (n *noteEditor) key(r rune, paste bool) noteAction {
	if paste {
		prevCR := n.cr
		n.cr = r == '\r'
		if r == '\n' && prevCR {
			return noteContinue
		}
		if r == '\r' || r == '\n' {
			r = ' '
		}
	} else {
		switch r {
		case '\r', '\n':
			return noteSubmit
		case 3, 7, '\x1b': // Ctrl-c, Ctrl-g, Escape
			return noteCancel
		case 8, 127: // Ctrl-h, Backspace
			if len(n.text) > 0 {
				n.text = n.text[:len(n.text)-1]
			}
			return noteContinue
		case 21: // Ctrl-u
			n.text = nil
			return noteContinue
		}
	}
	if !unicode.IsControl(r) && len(n.text) < 1000 {
		n.text = append(n.text, r)
	}
	return noteContinue
}

// row reserves one cell for the cursor. Scroll by whole runes and leave
// the tail visible even if the terminal is narrower than the prompt.
func (n *noteEditor) row(cols int) (string, int) {
	prompt := " note for the agent: "
	if cols < len(prompt)+3 {
		prompt = " note: "
		if cols < len(prompt)+3 {
			prompt = ""
		}
	}
	start, used := len(n.text), len(prompt)
	for start > 0 {
		w := vt.RuneWidth(n.text[start-1])
		if used+w >= cols {
			break
		}
		start--
		used += w
	}
	return prompt + string(n.text[start:]) + strings.Repeat(" ", cols-used), used + 1
}
