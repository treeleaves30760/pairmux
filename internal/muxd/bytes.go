package muxd

import (
	"strings"

	"github.com/treeleaves30760/pairmux/internal/mux"
)

// opSendBytes types exact bytes into a pane (mux.ByteSender). It was added
// after protoVersion 1: an older server answers errUnknownOp, which SendBytes
// reports as mux.ErrSendBytesUnsupported.
const opSendBytes = "send-bytes"

var _ mux.ByteSender = (*Client)(nil)

// SendBytes types b into the pane unchanged: unlike SendLiteral there is no
// LF-to-CR translation on Windows. The bytes travel base64-encoded in the
// request's Data and are queued as one piece, so no other input interleaves
// with them.
func (c *Client) SendBytes(paneID string, b []byte) error {
	if len(b) == 0 {
		return nil
	}
	_, err := c.call(request{Op: opSendBytes, Pane: paneID, Data: b})
	if err != nil && strings.Contains(err.Error(), errUnknownOp) {
		return mux.ErrSendBytesUnsupported
	}
	return err
}

// sendBytes is the server side of opSendBytes.
func (p *pane) sendBytes(req request) response {
	if err := p.enqueue(req.Data); err != nil {
		return fail("%v", err)
	}
	return response{OK: true}
}
