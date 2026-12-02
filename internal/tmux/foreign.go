package tmux

import (
	"sort"
	"strconv"
	"strings"

	"github.com/treeleaves30760/pairmux/internal/core"
)

// foreignFormat is what UnmanagedWindows reads, one line per pane: the window
// id, the pane's @pairmux_name, whether the pane is in pairmux's session (1 or
// 0, so the session name needs no parsing), then a label for messages, which
// is free text and may contain the separator.
const foreignFormat = "#{window_id}|#{@pairmux_name}|#{==:#{session_name}," + core.SessionName + "}|#{session_name}:#{window_index} (#{window_name})"

// UnmanagedWindows lists the windows on this client's server that pairmux did
// not create: every window of another session, and every window of the
// pairmux session that holds no managed pane, except the one tmux created
// with the session (pairmux's placeholder, see EnsureSession). A human who
// attached and opened a window of their own (Ctrl-b c) makes one; so does
// anyone who used the socket with tmux directly. It is how
// `pairmux kill --all --server` declines to kill a server that holds work it
// does not own. No server running: the error tmux reports (IsNoServer).
func (c *Client) UnmanagedWindows() ([]string, error) {
	out, err := c.run("list-panes", "-a", "-F", foreignFormat)
	if err != nil {
		return nil, err
	}
	return unmanagedWindows(out), nil
}

// unmanagedWindows parses a list-panes -a -F foreignFormat answer and returns
// the labels of the unmanaged windows, sorted. The placeholder is told apart
// by its window id: tmux numbers windows @0, @1, ... in creation order for the
// server's lifetime, so the window created with the session has the lowest id
// in it. A placeholder someone has closed is not replaced: then every
// unmanaged window of the session counts, the lowest included.
func unmanagedWindows(out string) []string {
	type window struct {
		id      int
		ours    bool // in pairmux's session
		managed bool
		label   string
	}
	byID := map[string]*window{}
	var order []string
	for _, line := range strings.Split(out, "\n") {
		f := strings.SplitN(line, "|", 4)
		if len(f) != 4 || !strings.HasPrefix(f[0], "@") {
			continue
		}
		id, err := strconv.Atoi(f[0][1:])
		if err != nil {
			continue
		}
		w := byID[f[0]+"|"+f[2]] // a window linked into two sessions counts in each
		if w == nil {
			w = &window{id: id, ours: f[2] == "1", label: f[3]}
			byID[f[0]+"|"+f[2]] = w
			order = append(order, f[0]+"|"+f[2])
		}
		if f[1] != "" {
			w.managed = true
		}
	}
	first := -1 // lowest window id in pairmux's session
	for _, k := range order {
		if w := byID[k]; w.ours && (first < 0 || w.id < first) {
			first = w.id
		}
	}
	var labels []string
	for _, k := range order {
		w := byID[k]
		switch {
		case w.managed:
		case w.ours && w.id == first:
			// the placeholder tmux created with the session
		default:
			labels = append(labels, w.label)
		}
	}
	sort.Strings(labels)
	return labels
}
