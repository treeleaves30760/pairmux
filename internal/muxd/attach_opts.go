package muxd

import (
	"errors"
	"fmt"
	"strings"
)

// AttachOptions changes how AttachWith attaches.
type AttachOptions struct {
	// IgnoreSize attaches without a say in the pane's size: the pane keeps
	// the size it would have without this client, and the client is shown
	// the pane's screen clipped or padded to its own terminal (viewport.go).
	IgnoreSize bool
}

// ErrIgnoreSizeUnsupported reports a built-in server, started by an older
// pairmux, that cannot attach a client without letting it resize the pane.
var ErrIgnoreSizeUnsupported = errors.New("the running built-in multiplexer is from an older pairmux and cannot attach without resizing the terminal (--ignore-size)")

// attachRefusal turns the server's refusal of an attach request into an
// error. An unknown operation can only be an ignore-size attach that an older
// server does not know: it is refused, never turned into a sizing attach.
func attachRefusal(op, msg string) error {
	if op == opAttachIgnoreSize && strings.Contains(msg, errUnknownOp) {
		return fmt.Errorf("attach: %w", ErrIgnoreSizeUnsupported)
	}
	return errors.New("attach: " + msg)
}
