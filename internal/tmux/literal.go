package tmux

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
)

// Typing text into a pane (mux.Mux.SendLiteral) on tmux.
//
// send-keys -l carries the text on tmux's command line, and tmux sends a
// whole command line to its server in one message of at most 16 KiB: 16341
// bytes of text is the most one send-keys can carry (tmux 3.7b), and more
// fails with "command too long" before anything is typed.
//
// Text over literalSendKeysMax therefore goes through a paste buffer instead,
// in one tmux invocation:
//
//	load-buffer -b <unique> - ; paste-buffer -d -r -S -b <unique> -t <pane>
//
// load-buffer reads the text from tmux's standard input, which has no size
// limit, and paste-buffer writes the whole buffer to the pane in one write of
// the server's single-threaded event loop. That makes a large send atomic
// with respect to every other send to the pane, from this process or any
// other (no other tmux command can run in the middle of it), and all or
// nothing: there is no prefix delivered before a failure. Chunking send-keys
// on rune boundaries would have had neither property — two concurrent large
// sends could interleave chunk by chunk, and a failure part way through would
// leave a prefix typed — and would cost one tmux exec per 16 KiB.
//
// The flags make the paste type the bytes exactly as given, as send-keys -l
// does: -r keeps LF as LF (by default paste-buffer turns it into CR), -S stops
// tmux from rewriting control characters with vis(3) (tmux releases that
// sanitise pastes; older ones have no -S and do not sanitise), and there is no
// -p, so the text is never wrapped in bracketed-paste markers whatever the
// program asked for. -d deletes the buffer once pasted; a paste that fails
// (the pane is gone) deletes it explicitly.
//
// What still differs from send-keys: a paste is written to the pane directly,
// while send-keys goes through the pane's mode (a human in copy mode on that
// pane would have send-keys text land in copy mode) and tmux's key encoding
// (extended keys). Short text, the common case, keeps send-keys unchanged.
const literalSendKeysMax = 8 << 10

// pasteSeq makes buffer names unique within the process; the pid and a random
// suffix make them unique across processes sharing a server.
var pasteSeq atomic.Uint64

// SendLiteral sends text verbatim (no key-name interpretation). See
// literalSendKeysMax for how text too long for one tmux command is sent.
func (c *Client) SendLiteral(paneID, text string) error {
	if len(text) <= literalSendKeysMax {
		_, err := c.run("send-keys", "-t", paneID, "-l", "--", text)
		return err
	}
	return c.pasteLiteral(paneID, text)
}

func (c *Client) pasteLiteral(paneID, text string) error {
	return c.pasteBuffer(paneID, text, false)
}

// pasteBuffer pastes text into the pane in one write; bracket adds
// paste-buffer's -p, which wraps it in the bracketed-paste markers when the
// pane's program has asked for them.
func (c *Client) pasteBuffer(paneID, text string, bracket bool) error {
	name := pasteBufferName()
	sanitizeOff := !c.noPasteS.Load()
	_, err := c.runInput([]byte(text), pasteArgs(name, paneID, sanitizeOff, bracket)...)
	if err != nil && sanitizeOff && unknownPasteFlagS(err) {
		// A tmux older than paste sanitising: the whole command line failed to
		// parse, so nothing was loaded or typed. It does not sanitise either.
		c.noPasteS.Store(true)
		_, err = c.runInput([]byte(text), pasteArgs(name, paneID, false, bracket)...)
	}
	if err != nil {
		// paste-buffer failed after load-buffer ran (a missing pane): do not
		// leave the text in a buffer a human could paste or list.
		_, _ = c.run("delete-buffer", "-b", name)
	}
	return err
}

// pasteArgs is the single tmux command line that loads stdin into buffer name
// and pastes it into paneID raw; see literalSendKeysMax.
func pasteArgs(name, paneID string, sanitizeOff, bracket bool) []string {
	paste := []string{"paste-buffer", "-d", "-r"}
	if bracket {
		paste = append(paste, "-p")
	}
	if sanitizeOff {
		paste = append(paste, "-S")
	}
	paste = append(paste, "-b", name, "-t", paneID)
	return append([]string{"load-buffer", "-b", name, "-", ";"}, paste...)
}

func pasteBufferName() string {
	var r [4]byte
	_, _ = rand.Read(r[:])
	return fmt.Sprintf("pairmux-send-%d-%d-%s", os.Getpid(), pasteSeq.Add(1), hex.EncodeToString(r[:]))
}

// unknownPasteFlagS reports a tmux that rejects paste-buffer's -S: one that
// predates paste sanitising.
func unknownPasteFlagS(err error) bool {
	return strings.Contains(err.Error(), "unknown flag -S")
}

// SendPaste implements mux.Paster. tmux knows whether the pane's program
// asked for bracketed paste, and from 3.7 says so in bracket_paste_flag: 1
// pastes the text with the markers, 0 types it as SendLiteral types it.
//
// An older tmux expands the format to nothing. It still knows: paste-buffer
// -p adds the markers only for a program that asked. So the text is pasted
// that way and reported as bracketed, which is the safe answer of the two —
// a caller told "bracketed" looks for the text on the screen before it
// presses Enter, and one told "typed" presses it unseen.
func (c *Client) SendPaste(paneID, text string) (bool, error) {
	if text == "" {
		return false, nil
	}
	flag, err := c.displayPane(paneID, "#{bracket_paste_flag}")
	if err != nil {
		return false, err
	}
	if strings.TrimSpace(flag) == "0" {
		return false, c.SendLiteral(paneID, text)
	}
	return true, c.pasteBuffer(paneID, text, true)
}
