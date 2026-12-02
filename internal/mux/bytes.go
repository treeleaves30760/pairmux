package mux

import "errors"

// ByteSender is implemented by multiplexers that can deliver exact bytes to a
// pane's program: no key names, no newline translation, no UTF-8 requirement
// (pairmux send --hex). Both tmux and the built-in multiplexer implement it;
// it is a separate interface so test doubles of Mux need not.
type ByteSender interface {
	// SendBytes writes b to the pane's program as typed input, unchanged.
	// ErrSendBytesUnsupported means this multiplexer cannot (a built-in
	// server started by an older pairmux).
	SendBytes(paneID string, b []byte) error
}

// ErrSendBytesUnsupported reports a multiplexer that cannot send exact bytes.
var ErrSendBytesUnsupported = errors.New("sending raw bytes is not supported by this multiplexer")

// SendBytes sends b through m if it implements ByteSender, and returns
// ErrSendBytesUnsupported otherwise.
func SendBytes(m Mux, paneID string, b []byte) error {
	if bs, ok := m.(ByteSender); ok {
		return bs.SendBytes(paneID, b)
	}
	return ErrSendBytesUnsupported
}
