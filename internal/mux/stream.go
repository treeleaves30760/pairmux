package mux

import (
	"errors"
	"io"
)

// StreamAttacher is implemented by multiplexers that can attach a stream
// client to a pane (pairmux attach --stream): one that receives the program's
// output as a stream and is never sent a rendering of the screen in place of
// it — not when the pane is resized, not when the program switches to or from
// the alternate screen or resets the terminal, not when the client falls
// behind (the pane stops reading its program's output instead). The only
// rendering it is ever sent is one synchronisation frame when it attaches to
// a pane that has already printed something. It sizes the pane like a plain
// attach and counts as attached (PaneAudience).
//
// Only the built-in multiplexer implements it: tmux redraws its clients from
// its own screen, so it has no such stream (AttachStream returns
// ErrStreamAttachUnsupported there).
type StreamAttacher interface {
	// AttachStream attaches to paneID as a stream client whose terminal is
	// cols x rows.
	AttachStream(paneID string, cols, rows int) (Stream, error)
}

// Stream is an attached stream client. Read returns the pane's output (one
// reader at a time) and io.EOF once the pane is gone; Write types input,
// unchanged; Resize resizes the pane as a terminal resize would; Close
// detaches.
type Stream interface {
	io.ReadWriteCloser
	Resize(cols, rows int) error
}

// ErrStreamAttachUnsupported reports a multiplexer that cannot attach a
// stream client.
var ErrStreamAttachUnsupported = errors.New("attaching a stream client (attach --stream) is not supported by this multiplexer")

// AttachStream attaches through m if it implements StreamAttacher, and
// returns ErrStreamAttachUnsupported otherwise.
func AttachStream(m Mux, paneID string, cols, rows int) (Stream, error) {
	if sa, ok := m.(StreamAttacher); ok {
		return sa.AttachStream(paneID, cols, rows)
	}
	return nil, ErrStreamAttachUnsupported
}
