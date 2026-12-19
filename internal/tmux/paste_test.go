package tmux

import (
	"reflect"
	"testing"
)

func TestSendPasteBracketsOnlyWhenTheProgramAsked(t *testing.T) {
	// The program asked for bracketed paste: one load-buffer/paste-buffer
	// line, with -p so tmux adds the markers.
	r := &recRunner{outs: []string{"%3|1\n"}}
	got, err := newClient(r).SendPaste("%3", "two\nlines")
	if err != nil || !got {
		t.Fatalf("SendPaste = %v, %v", got, err)
	}
	if len(r.calls) != 2 {
		t.Fatalf("calls = %q", r.calls)
	}
	name := pasteName(t, r.calls[1])
	want := []string{"tmux", "-L", "pairmux",
		"load-buffer", "-b", name, "-", ";",
		"paste-buffer", "-d", "-r", "-p", "-S", "-b", name, "-t", "%3"}
	if !reflect.DeepEqual(r.calls[1], want) {
		t.Errorf("argv = %q\nwant  %q", r.calls[1], want)
	}
	if string(r.stdins[1]) != "two\nlines" {
		t.Errorf("stdin = %q", r.stdins[1])
	}

	// It did not: the text is typed as SendLiteral types it.
	r = &recRunner{outs: []string{"%3|0\n"}}
	got, err = newClient(r).SendPaste("%3", "plain")
	if err != nil || got {
		t.Fatalf("flag 0: SendPaste = %v, %v", got, err)
	}
	want = []string{"tmux", "-L", "pairmux", "send-keys", "-t", "%3", "-l", "--", "plain"}
	if len(r.calls) != 2 || !reflect.DeepEqual(r.calls[1], want) {
		t.Errorf("flag 0: calls = %q", r.calls)
	}

	// A tmux before 3.7 cannot say (no bracket_paste_flag format: it expands
	// to nothing), but adds the markers itself for a program that asked. The
	// answer is "bracketed", so the caller checks the screen before Enter.
	r = &recRunner{outs: []string{"%3|\n"}}
	got, err = newClient(r).SendPaste("%3", "plain")
	if err != nil || !got {
		t.Fatalf("no flag: SendPaste = %v, %v", got, err)
	}
	if len(r.calls) != 2 || len(r.calls[1]) < 12 || r.calls[1][3] != "load-buffer" || r.calls[1][11] != "-p" {
		t.Errorf("no flag: calls = %q", r.calls)
	}

	// Nothing to paste is nothing to do, and a pane that is gone is an error.
	r = &recRunner{}
	if got, err := newClient(r).SendPaste("%3", ""); err != nil || got || len(r.calls) != 0 {
		t.Errorf("empty paste: %v, %v, %q", got, err, r.calls)
	}
	r = &recRunner{outs: []string{"\n"}}
	if _, err := newClient(r).SendPaste("%3", "x"); err == nil {
		t.Error("a paste into a missing pane succeeded")
	}
}
