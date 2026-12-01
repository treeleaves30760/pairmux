package tmux

import (
	"errors"
	"fmt"
	"strings"
)

// errPaneMissing is what displayPane's error wraps; ReleaseFits uses it to
// skip a pane that went away after it was listed.
var errPaneMissing = errors.New("can't find pane")

// displayPane runs `display -p -t paneID` with format and returns the
// expanded format, or an error when the pane does not exist.
//
// tmux's display-message resolves its target leniently: for a pane id that
// names no pane it succeeds, exits 0 and expands the format against no pane at
// all, so every field comes back empty (tmux 3.4 and 3.7b). Taken at face
// value that made PaneTTY return "", PaneAudience (0, false) and UnfitPane
// nothing to do, all without error, for a pane that does not exist. The
// expansion is therefore prefixed with #{pane_id}, and the answer is only
// accepted when that is the pane asked about: for a "%N" target exactly it
// (a lenient lookup must not answer for some other pane), for any other
// target a non-empty id. Otherwise the error says "can't find pane", as tmux
// itself and the built-in backend do — a plain error, which the CLI cannot
// mistake for "no server" or a fit sentinel.
func (c *Client) displayPane(paneID, format string) (string, error) {
	out, err := c.run("display", "-p", "-t", paneID, "-F", "#{pane_id}|"+format)
	if err != nil {
		return "", err
	}
	return checkDisplayed(paneID, out)
}

// checkDisplayed splits displayPane's output into the pane id and the rest,
// and refuses an answer that is not about paneID.
func checkDisplayed(paneID, out string) (string, error) {
	out = strings.TrimSuffix(out, "\n")
	id, rest, ok := strings.Cut(out, "|")
	if !ok || id == "" || (strings.HasPrefix(paneID, "%") && id != paneID) {
		return "", fmt.Errorf("tmux: %w: %s", errPaneMissing, paneID)
	}
	return rest, nil
}
