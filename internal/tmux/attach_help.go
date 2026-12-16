package tmux

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/vt"
)

// attachStatus is the session option remembering the status hint an attach
// installed, so a later one can tell its own text from a person's edit.
const attachStatus = "@pairmux_attach_hint"

// PrepareAttach sets up guidance on this socket only. The status options
// belong to the pairmux session, the prefix table to the server. All of it
// is best effort: even a server that understands none of it can attach.
func (c *Client) PrepareAttach(enabled bool, exe, stateDir string) {
	menu := c.attachMenu(enabled, exe, stateDir)
	old, err := c.run("show-options", "-qv", "-t", core.SessionName, attachStatus)
	if err != nil {
		return
	}
	old = strings.TrimSuffix(old, "\n")
	if !enabled {
		if old != "" {
			c.removeAttachStatus(old)
		}
		return
	}

	// Always start from the global values, including leading and trailing
	// spaces in status-right. Never prepend to a previous attach's hint.
	out, err := c.run("show-options", "-gv", "prefix", ";",
		"show-options", "-gv", "status-right-length", ";",
		"show-options", "-gv", "status-right")
	if err != nil {
		return
	}
	values := strings.SplitN(strings.TrimSuffix(out, "\n"), "\n", 3)
	if len(values) != 3 || values[0] == "" {
		return
	}
	if strings.EqualFold(values[0], "None") {
		c.removeAttachStatus(old)
		return
	}
	length, err := strconv.Atoi(values[1])
	if err != nil {
		return
	}
	prefix := values[0]
	if key, ok := strings.CutPrefix(prefix, "C-"); ok {
		prefix = "Ctrl-" + key
	}
	hint := prefix + " d detach "
	if menu {
		hint = prefix + " ? help | " + hint
	}
	for _, r := range hint {
		length += vt.RuneWidth(r)
	}
	// A literal prefix can itself be a format or time escape.
	right := strings.NewReplacer("#", "##", "%", "%%").Replace(hint) + values[2]
	width := strconv.Itoa(length)
	// The marker includes the source text and the resulting width, so
	// changes to the prefix, menu, global length or format all take effect.
	marker := width + " " + right
	if old == marker {
		return
	}
	_, _ = c.run("set-option", "-t", core.SessionName, "status-right", tmuxValue(right), ";",
		"set-option", "-t", core.SessionName, "status-right-length", width, ";",
		"set-option", "-t", core.SessionName, attachStatus, tmuxValue(marker))
}

// A final semicolon is a tmux command separator even in a separate argv word.
func tmuxValue(s string) string {
	if before, ok := strings.CutSuffix(s, ";"); ok {
		return before + "\\;"
	}
	return s
}

// On opt-out, revert only the local overrides we installed. A person may
// have edited either option since the last attach.
func (c *Client) removeAttachStatus(marker string) {
	width, right, ok := strings.Cut(marker, " ")
	if !ok {
		return
	}
	for _, opt := range []struct{ name, value string }{
		{"status-right", right}, {"status-right-length", width},
	} {
		out, err := c.run("show-options", "-qv", "-t", core.SessionName, opt.name)
		if err == nil && strings.TrimSuffix(out, "\n") == opt.value {
			_, _ = c.run("set-option", "-u", "-t", core.SessionName, opt.name)
		}
	}
	_, _ = c.run("set-option", "-u", "-t", core.SessionName, attachStatus)
}

func (c *Client) attachMenu(enabled bool, exe, stateDir string) bool {
	// The whole table is listed and searched: a tmux that prints nothing for
	// `list-keys -T prefix ?` (3.7 does, without -N) would otherwise read as
	// a key nobody bound.
	out, err := c.run("list-keys", "-T", "prefix")
	if err != nil {
		return false
	}
	command, bound := prefixBinding(out, "?")
	// Check the command, not the key's descriptive note (which can
	// survive rebinding). Do not claim an unbound or customized key.
	if !bound {
		return false
	}
	// Ours is the menu that asks for pairmux's pane option, in its title.
	ours := strings.HasPrefix(command, "display-menu ") && strings.Contains(command, core.PaneOptName)
	if !enabled {
		if ours {
			_, _ = c.run("bind-key", "-T", "prefix", "-N", "List key bindings", "?", "list-keys", "-N")
		}
		return false
	}
	if !ours && command != "list-keys -N" {
		return false
	}

	// Bound again on every attach: the menu names this pairmux binary and
	// state directory, and a different one may be attaching.
	name := "#{" + core.PaneOptName + "}"
	args := []string{"bind-key", "-T", "prefix", "-N", "Show pairmux help", "?",
		"display-menu", "-T", "pairmux#{?" + core.PaneOptName + ",: " + name + ",}",
		"Detach", "d", "detach-client",
		"Scroll back, q leaves", "[", "copy-mode",
		"Next terminal", "n", "next-window",
		"Previous terminal", "p", "previous-window",
		"Choose a terminal", "w", "choose-tree -Zw"}
	if version, err := c.Version(); err == nil && popupTakesArgv(version) {
		// Greyed out (a leading -) in a window that is not a pairmux terminal.
		const item = "Leave a note for the agent"
		args = append(args, "#{?"+core.PaneOptName+","+item+",-"+item+"}", "N", notePopup(exe, stateDir, c.Socket))
	}
	_, err = c.run(append(args, "All tmux keys", "?", "list-keys -N")...)
	return err == nil
}

// notePopup is the menu item's command: a popup running `pairmux note` for
// the terminal in the window, which then asks for the note on the popup's
// terminal, so the note's text is never part of any command.
//
// Nothing here reaches a shell. tmux expands the item once as a format when
// the menu opens, parses the result as a command, and display-popup given
// several words runs them as a program and its arguments. So the terminal's
// name comes from pairmux's own pane option, never from the window's name,
// which a program in the pane can set with an escape sequence, and every
// word pairmux supplies is quoted for exactly those two layers.
func notePopup(exe, stateDir, socket string) string {
	return strings.Join([]string{"display-popup", "-E",
		"-e", tmuxWord("PAIRMUX_STATE_DIR=" + stateDir),
		"-e", tmuxWord("PAIRMUX_SOCKET=" + socket),
		"-e", "PAIRMUX_BACKEND=tmux",
		"--", tmuxWord(exe), "note", "--", "#{q:" + core.PaneOptName + "}"}, " ")
}

// tmuxWord quotes s as one word of a command tmux first expands as a format
// and then parses: # is doubled for the format, and the word single-quoted
// for the parser, which like sh takes everything between single quotes
// literally and \' outside them as a quote.
func tmuxWord(s string) string {
	s = strings.ReplaceAll(s, "#", "##")
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// popupTakesArgv reports whether this tmux's display-popup runs several words
// as a program with arguments and takes -e (3.3 on). A version that cannot
// be read as a number (a development build) is taken to be newer.
func popupTakesArgv(version string) bool {
	var major, minor int
	if n, _ := fmt.Sscanf(version, "%d.%d", &major, &minor); n != 2 {
		return true
	}
	return major > 3 || major == 3 && minor >= 3
}

// prefixBinding finds key's binding in `list-keys -T prefix` output and
// returns the command bound to it. A line reads
// "bind-key [-r] -T prefix <key> <command...>", the key possibly quoted.
func prefixBinding(listing, key string) (command string, ok bool) {
	for _, line := range strings.Split(listing, "\n") {
		fields := strings.Fields(line)
		for i := 1; i+2 < len(fields); i++ {
			if fields[i] != "-T" || fields[i+1] != "prefix" {
				continue
			}
			if strings.Trim(fields[i+2], "\\\"'") == key {
				return strings.Join(fields[i+3:], " "), true
			}
			break
		}
	}
	return "", false
}
