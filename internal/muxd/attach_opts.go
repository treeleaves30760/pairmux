package muxd

import (
	"errors"
	"fmt"
	"strings"

	"github.com/treeleaves30760/pairmux/internal/mux"
)

// AttachOptions changes how AttachWith attaches.
type AttachOptions struct {
	// IgnoreSize attaches without a say in the pane's size: the pane keeps
	// the size it would have without this client, and the client is shown
	// the pane's screen clipped or padded to its own terminal (viewport.go).
	IgnoreSize bool
	// Stream attaches as a stream client (stream.go): the terminal is sent
	// the program's output and never a rendering of the screen in its place
	// (one synchronisation frame aside), with no alternate screen of the
	// attach's own and no prefix key — every key typed, Ctrl-b included, goes
	// to the program. It ends when the program exits or the process is
	// signalled. Mutually exclusive with IgnoreSize.
	Stream bool

	// The interactive client only. An empty Label omits the name from
	// the hint, help and messages. Nil Note disables the note shortcut.
	Label         string
	Hint          bool
	Note          func(text string) error
	Manager       bool // Ctrl-b s detaches into the session manager
	BackToManager bool // the manager is already waiting for this client
}

// ErrIgnoreSizeUnsupported reports a built-in server, started by an older
// pairmux, that cannot attach a client without letting it resize the pane.
var ErrIgnoreSizeUnsupported = errors.New("the running built-in multiplexer is from an older pairmux and cannot attach without resizing the terminal (--ignore-size)")

// attachRefusal turns the server's refusal of an attach request into an
// error. An unknown operation can only be an ignore-size or stream attach
// that an older server does not know: it is refused, never turned into a
// plain attach.
func attachRefusal(op, msg string) error {
	if op == opAttachIgnoreSize && strings.Contains(msg, errUnknownOp) {
		return fmt.Errorf("attach: %w", ErrIgnoreSizeUnsupported)
	}
	if op == opAttachStream && strings.Contains(msg, errUnknownOp) {
		return fmt.Errorf("attach: %w (%w)", ErrStreamUnsupported, mux.ErrStreamAttachUnsupported)
	}
	return errors.New("attach: " + msg)
}
