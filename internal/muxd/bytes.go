package muxd

import (
	"runtime"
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

// opSendPaste hands a pane text as one paste (mux.Paster): between the
// bracketed-paste markers when the pane's program has asked for them, typed
// as "send-text" types it otherwise. Added after protoVersion 1 like
// opSendBytes: an older server answers errUnknownOp, which SendPaste reports
// as mux.ErrPasteUnsupported.
const opSendPaste = "send-paste"

// SendPaste implements mux.Paster.
func (c *Client) SendPaste(paneID, text string) (bool, error) {
	if text == "" {
		return false, nil
	}
	resp, err := c.call(request{Op: opSendPaste, Pane: paneID, Text: text})
	if err != nil {
		if strings.Contains(err.Error(), errUnknownOp) {
			return false, mux.ErrPasteUnsupported
		}
		return false, err
	}
	return resp.Bracketed, nil
}

// sendPaste is the server side of opSendPaste. The mode is read and the
// input queued under the pane's lock order used by every other send, so the
// markers and the text reach the program as one write.
func (p *pane) sendPaste(req request) response {
	p.mu.Lock()
	bracketed := p.scr.Modes().BracketedPaste
	p.mu.Unlock()
	b := literalInput(req.Text, runtime.GOOS)
	if bracketed {
		out := make([]byte, 0, len(b)+len(mux.PasteStart)+len(mux.PasteEnd))
		out = append(out, mux.PasteStart...)
		out = append(out, b...)
		b = append(out, mux.PasteEnd...)
	}
	if err := p.enqueue(b); err != nil {
		return fail("%v", err)
	}
	return response{OK: true, Bracketed: bracketed}
}
