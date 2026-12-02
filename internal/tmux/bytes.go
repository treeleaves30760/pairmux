package tmux

import (
	"encoding/hex"

	"github.com/treeleaves30760/pairmux/internal/mux"
)

// hexSendKeysMax is the most bytes one send-keys -H carries. Each byte is a
// separate argument of two hex digits, and tmux sends a whole command line to
// its server in one message of at most 16 KiB (see literalSendKeysMax) with
// about 16 bytes of overhead per argument: 900 arguments pass and 1000 fail
// with "command too long" (tmux 3.7b). 512 leaves a wide margin.
const hexSendKeysMax = 512

var _ mux.ByteSender = (*Client)(nil)

// SendBytes types b into the pane unchanged (pairmux send --hex). Up to
// hexSendKeysMax bytes go through send-keys -H, which tmux writes to the pane
// byte for byte (each is a literal key); more go through the same raw paste
// as a long SendLiteral, which is just as exact and is delivered in one
// piece.
func (c *Client) SendBytes(paneID string, b []byte) error {
	if len(b) == 0 {
		return nil
	}
	if len(b) > hexSendKeysMax {
		return c.pasteLiteral(paneID, string(b))
	}
	args := make([]string, 0, 4+len(b))
	args = append(args, "send-keys", "-H", "-t", paneID)
	for i := range b {
		args = append(args, hex.EncodeToString(b[i:i+1]))
	}
	_, err := c.run(args...)
	return err
}
