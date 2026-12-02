package tmux

import "github.com/treeleaves30760/pairmux/internal/core"

// AttachArgvIgnoreSize is AttachArgv for a client that never decides the
// window size (tmux 3.2+'s client flag ignore-size): tmux renders the window
// into it at whatever size it is, clipped when it is smaller.
func (c *Client) AttachArgvIgnoreSize() []string {
	return []string{"tmux", "-L", c.Socket, "attach", "-t", core.SessionName, "-f", "ignore-size"}
}
