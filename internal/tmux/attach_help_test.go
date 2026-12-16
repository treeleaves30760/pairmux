package tmux

import (
	"errors"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// A whole prefix table, as tmux lists it: the key is found among the others.
const stockHelp = "bind-key    -T prefix \\;      last-pane\nbind-key -r -T prefix Up      select-pane -U\nbind-key    -T prefix ?       list-keys -N\nbind-key    -T prefix d       detach-client\n"
const installedHelp = "bind-key -T prefix ? display-menu -T \"pairmux#{?@pairmux_name,: #{@pairmux_name},}\" Detach d detach-client ...\n"

const noteItem = "#{?@pairmux_name,Leave a note for the agent,-Leave a note for the agent}"

func menuBinding(note string) []string {
	argv := []string{"bind-key", "-T", "prefix", "-N", "Show pairmux help", "?",
		"display-menu", "-T", "pairmux#{?@pairmux_name,: #{@pairmux_name},}",
		"Detach", "d", "detach-client", "Scroll back, q leaves", "[", "copy-mode",
		"Next terminal", "n", "next-window", "Previous terminal", "p", "previous-window",
		"Choose a terminal", "w", "choose-tree -Zw"}
	if note != "" {
		argv = append(argv, noteItem, "N", note)
	}
	return append(argv, "All tmux keys", "?", "list-keys -N")
}

func TestPrepareAttach(t *testing.T) {
	const hint = "Ctrl-a ? help | Ctrl-a d detach "
	const right = "  #{pane_title} %H:%M "
	width := strconv.Itoa(40 + len(hint))
	marker := width + " " + hint + right
	r := &recRunner{outs: []string{stockHelp, "tmux 3.7b\n", "", "", "C-a\n40\n" + right + "\n"}}
	c := newClient(r)
	c.Socket = "private"
	c.PrepareAttach(true, "/opt/pair mux", "/path/it's #1 $(x)")
	// Every word pairmux supplies is quoted for tmux's format and parser; the
	// terminal's name is pairmux's pane option, never the window's name.
	note := `display-popup -E -e 'PAIRMUX_STATE_DIR=/path/it'\''s ##1 $(x)' -e 'PAIRMUX_SOCKET=private' -e PAIRMUX_BACKEND=tmux -- '/opt/pair mux' note -- #{q:@pairmux_name}`
	want := [][]string{
		{"list-keys", "-T", "prefix"},
		{"-V"},
		menuBinding(note),
		{"show-options", "-qv", "-t", "pairmux", attachStatus},
		{"show-options", "-gv", "prefix", ";", "show-options", "-gv", "status-right-length", ";", "show-options", "-gv", "status-right"},
		{"set-option", "-t", "pairmux", "status-right", hint + right, ";", "set-option", "-t", "pairmux", "status-right-length", width, ";", "set-option", "-t", "pairmux", attachStatus, marker},
	}
	for i := range want {
		want[i] = append([]string{"tmux", "-L", "private"}, want[i]...)
	}
	if !reflect.DeepEqual(r.calls, want) {
		t.Fatalf("argv:\n%q\nwant:\n%q", r.calls, want)
	}
	if strings.Contains(note, "window_name") || strings.Contains(note, "sh -c") || strings.Contains(note, "eval") {
		t.Errorf("the note popup must not take the window's name or pass through a shell: %s", note)
	}

	// An existing menu is bound again, for the executable attaching now.
	r.calls = nil
	r.outs = []string{installedHelp, "tmux 3.7b\n", "", marker + "\n", "C-a\n40\n" + right + "\n"}
	c.PrepareAttach(true, "/new", "/state")
	if len(r.calls) != 5 || !strings.Contains(strings.Join(r.calls[2], " "), "-- '/new' note --") {
		t.Fatalf("second attach: %q", r.calls)
	}
	r.calls = nil
	r.outs[4] = "C-a\n21\nupdated;\n"
	c.PrepareAttach(true, "/new", "/state")
	if len(r.calls) != 6 || !slices.Contains(r.calls[5], hint+"updated\\;") || !slices.Contains(r.calls[5], strconv.Itoa(21+len(hint))) {
		t.Fatalf("changed global: %q", r.calls)
	}

	// A tmux whose popup takes one shell command gets the menu without the
	// note item, rather than an item that hands a shell anything.
	r.calls = nil
	r.outs = []string{stockHelp, "tmux 3.2a\n", "", marker + "\n", "C-a\n40\n" + right + "\n"}
	c.PrepareAttach(true, "/new", "/state")
	if len(r.calls) != 5 || !reflect.DeepEqual(r.calls[2][3:], menuBinding("")) {
		t.Fatalf("old tmux: %q", r.calls)
	}
}

func TestPopupTakesArgv(t *testing.T) {
	for version, want := range map[string]bool{"3.2": false, "3.2a": false, "3.3": true, "3.3a": true, "3.7b": true, "4.0": true, "2.9": false, "next-3.8": true, "master": true} {
		if got := popupTakesArgv(version); got != want {
			t.Errorf("popupTakesArgv(%q) = %v", version, got)
		}
	}
}

func TestTmuxWord(t *testing.T) {
	for in, want := range map[string]string{
		"plain":       `'plain'`,
		"two words":   `'two words'`,
		"it's":        `'it'\''s'`,
		"#{pane_id}":  `'##{pane_id}'`,
		"a#1 %H $(x)": `'a##1 %H $(x)'`,
		"":            `''`,
	} {
		if got := tmuxWord(in); got != want {
			t.Errorf("tmuxWord(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestPrepareAttachCustomHelp(t *testing.T) {
	for _, binding := range []string{"", "bind-key -T prefix ? display-message help\n", "bind-key -T prefix ? run-shell 'list-keys -N'\n", "bind-key -T prefix ? list-keys -N \\; next-window\n"} {
		r := &recRunner{outs: []string{binding, "", "C-b\n10\nright\n"}}
		newClient(r).PrepareAttach(true, "/exe", "/state")
		if len(r.calls) != 4 || !slices.Contains(r.calls[3], "Ctrl-b d detach right") {
			t.Errorf("custom ? %q: %q", binding, r.calls)
		}
	}
	r := &recRunner{outs: []string{stockHelp, "tmux 3.7b\n", "", "", "C-b\n10\nright\n"}, errs: []error{nil, nil, errors.New("bind failed")}}
	newClient(r).PrepareAttach(true, "/exe", "/state")
	if !slices.Contains(r.calls[len(r.calls)-1], "Ctrl-b d detach right") {
		t.Errorf("advertised a failed menu: %q", r.calls)
	}
}

func TestPrepareAttachOff(t *testing.T) {
	r := &recRunner{outs: []string{stockHelp, ""}}
	c := newClient(r)
	c.PrepareAttach(false, "", "")
	if len(r.calls) != 2 {
		t.Fatalf("opt-out changed stock server: %q", r.calls)
	}
	r.calls = nil
	r.outs = []string{installedHelp, "", "70 old right\n", "old right\n", "", "99\n"}
	c.PrepareAttach(false, "", "")
	if len(r.calls) != 7 || !slices.Equal(r.calls[1][3:], []string{"bind-key", "-T", "prefix", "-N", "List key bindings", "?", "list-keys", "-N"}) ||
		!slices.Equal(r.calls[4][3:], []string{"set-option", "-u", "-t", "pairmux", "status-right"}) ||
		!slices.Equal(r.calls[6][3:], []string{"set-option", "-u", "-t", "pairmux", attachStatus}) {
		t.Fatalf("opt-out must restore our binding and right, preserving the user's new length: %q", r.calls)
	}
}

func TestPrefixBinding(t *testing.T) {
	listing := "bind-key    -T prefix C-b     send-prefix\nbind-key -r -T prefix Up      select-pane -U\nbind-key    -T prefix \\?      list-keys -N\nbind-key    -T root   MouseDown1Pane select-pane -t =\n"
	if cmd, ok := prefixBinding(listing, "?"); !ok || cmd != "list-keys -N" {
		t.Errorf("? = %q, %v", cmd, ok)
	}
	if cmd, ok := prefixBinding(listing, "Up"); !ok || cmd != "select-pane -U" {
		t.Errorf("Up = %q, %v", cmd, ok)
	}
	if _, ok := prefixBinding(listing, "MouseDown1Pane"); ok {
		t.Error("a root-table key was read as a prefix key")
	}
	if _, ok := prefixBinding("", "?"); ok {
		t.Error("an empty table has no binding")
	}
}
