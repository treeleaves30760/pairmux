package tmux

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/treeleaves30760/pairmux/internal/core"
)

// A terminal with a size of its own (pairmux new --size, mux.NewWindowReq
// Cols/Rows) on tmux.
//
// The contract is the built-in backend's: the pane starts at that size and
// returns to it whenever nobody attached is sizing it. tmux sizes a window
// from the clients attached to its session ("window-size latest") and, with
// nobody attached, leaves it at whatever size it last had. So:
//
//   - At creation (before the start gate is released, so the program's first
//     look sees it) the window is resized with resize-window, and its
//     window-size option is unset again: resize-window switches it to
//     "manual", after which an attaching human would get a cropped window of
//     the pinned size instead of their own terminal's (verified on tmux
//     3.7b). The size is recorded in the window option @pairmux_size, which
//     UnfitPane prefers over the size before a TUI preview fit.
//   - While a human is attached the window follows their terminal, as every
//     other window does, and on their detach it would keep that size. A
//     client-detached hook on the session puts it back once the last client
//     is gone (#{session_attached} is 0 both for a detach and for a client
//     that was killed). Each pinned window has its own entry in the hook
//     array, at index sizeHookBase plus its numeric window id, so it never
//     collides with entry 0 (where a plain set-hook goes) or with another
//     window's; tmux never reuses a window id while the server lives.
//   - KillWindowOf removes the entry with the window. A window whose program
//     ended on its own leaves its entry behind, which can only fail quietly
//     (its target no longer exists, and nobody is attached to see the
//     error); sweepSizeHooks drops such entries the next time a sized
//     window is created.
const (
	optSize      = "@pairmux_size"
	sizeHookBase = 1000
	sizeHookName = "client-detached"
)

// sizeHook is the hook array entry of the window with id windowID ("@N").
func sizeHook(windowID string) (string, bool) {
	n, ok := windowNumber(windowID)
	if !ok {
		return "", false
	}
	return fmt.Sprintf("%s[%d]", sizeHookName, sizeHookBase+n), true
}

func windowNumber(windowID string) (int, bool) {
	if !strings.HasPrefix(windowID, "@") {
		return 0, false
	}
	n, err := strconv.Atoi(windowID[1:])
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}

// restoreSizeArgs resizes window target to cols x rows and lets it follow its
// clients again.
func restoreSizeArgs(target string, cols, rows int) []string {
	return []string{
		"resize-window", "-t", target, "-x", strconv.Itoa(cols), "-y", strconv.Itoa(rows), ";",
		"set-option", "-w", "-u", "-t", target, "window-size",
	}
}

// sizeHookCommand is the command the detach hook runs: the restore, only
// once no client is left on the session.
func sizeHookCommand(windowID string, cols, rows int) string {
	return fmt.Sprintf("if-shell -F '#{==:#{session_attached},0}' 'resize-window -t %s -x %d -y %d ; set-option -w -u -t %s window-size'",
		windowID, cols, rows, windowID)
}

// pinSizeArgs is the single tmux invocation that gives window windowID (pane
// paneID) its own size: the resize, the recorded size and the detach hook.
func pinSizeArgs(paneID, windowID string, cols, rows int) ([]string, error) {
	hook, ok := sizeHook(windowID)
	if !ok {
		return nil, fmt.Errorf("tmux: unexpected window id %q", windowID)
	}
	args := restoreSizeArgs(paneID, cols, rows)
	args = append(args, ";",
		"set-option", "-w", "-t", paneID, optSize, fmt.Sprintf("%dx%d", cols, rows), ";",
		"set-hook", "-t", core.SessionName, hook, sizeHookCommand(windowID, cols, rows))
	return args, nil
}

// pinSize gives a new window its own size (see above), then drops the hook
// entries of windows that no longer exist.
func (c *Client) pinSize(paneID, windowID string, cols, rows int) error {
	args, err := pinSizeArgs(paneID, windowID, cols, rows)
	if err != nil {
		return err
	}
	if _, err := c.run(args...); err != nil {
		return fmt.Errorf("tmux: size the new window: %w", err)
	}
	c.sweepSizeHooks()
	return nil
}

// sweepSizeHooks unsets the size hook entries whose window is gone. Best
// effort: a stale entry is harmless.
func (c *Client) sweepSizeHooks() {
	hooks, err := c.run("show-hooks", "-t", core.SessionName, sizeHookName)
	if err != nil {
		return
	}
	windows, err := c.run("list-windows", "-t", core.SessionName, "-F", "#{window_id}")
	if err != nil {
		return
	}
	var args []string
	for _, h := range staleSizeHooks(hooks, windows) {
		if len(args) > 0 {
			args = append(args, ";")
		}
		args = append(args, "set-hook", "-u", "-t", core.SessionName, h)
	}
	if len(args) > 0 {
		_, _ = c.run(args...)
	}
}

// staleSizeHooks returns the size hook entries in a show-hooks answer whose
// window is not among the list-windows ids.
func staleSizeHooks(hooks, windows string) []string {
	live := map[int]bool{}
	for _, w := range strings.Fields(windows) {
		if n, ok := windowNumber(w); ok {
			live[n] = true
		}
	}
	var stale []string
	for _, line := range strings.Split(hooks, "\n") {
		name, _, _ := strings.Cut(strings.TrimSpace(line), " ")
		idx, ok := strings.CutPrefix(name, sizeHookName+"[")
		if !ok {
			continue
		}
		n, err := strconv.Atoi(strings.TrimSuffix(idx, "]"))
		if err != nil || !strings.HasSuffix(idx, "]") || n < sizeHookBase {
			continue
		}
		if !live[n-sizeHookBase] {
			stale = append(stale, name)
		}
	}
	return stale
}
