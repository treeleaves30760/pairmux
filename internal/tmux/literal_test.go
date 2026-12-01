package tmux

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestSendLiteralShortUsesSendKeys(t *testing.T) {
	r := &recRunner{}
	text := strings.Repeat("x", literalSendKeysMax)
	if err := newClient(r).SendLiteral("%3", text); err != nil {
		t.Fatal(err)
	}
	want := []string{"tmux", "-L", "pairmux", "send-keys", "-t", "%3", "-l", "--", text}
	if len(r.calls) != 1 || !reflect.DeepEqual(r.calls[0], want) {
		t.Fatalf("calls = %q, want one send-keys", r.calls)
	}
	if len(r.stdins) != 0 {
		t.Errorf("send-keys was given standard input")
	}
}

// pasteName returns the buffer name a paste command line uses, checking that
// load-buffer and paste-buffer agree on it.
func pasteName(t *testing.T, argv []string) string {
	t.Helper()
	if len(argv) < 7 || argv[3] != "load-buffer" || argv[4] != "-b" {
		t.Fatalf("argv %q is not a load-buffer/paste-buffer line", argv)
	}
	name := argv[5]
	if !strings.HasPrefix(name, "pairmux-send-") {
		t.Fatalf("buffer name %q", name)
	}
	return name
}

func TestSendLiteralLargeUsesOnePaste(t *testing.T) {
	r := &recRunner{}
	// A multi-byte character across the size boundary: nothing is split, the
	// text travels whole on standard input.
	text := strings.Repeat("a", literalSendKeysMax-1) + "😀\n\x03\x1b[A"
	if err := newClient(r).SendLiteral("%7", text); err != nil {
		t.Fatal(err)
	}
	if len(r.calls) != 1 {
		t.Fatalf("calls = %d, want exactly one tmux invocation", len(r.calls))
	}
	name := pasteName(t, r.calls[0])
	want := []string{"tmux", "-L", "pairmux",
		"load-buffer", "-b", name, "-", ";",
		"paste-buffer", "-d", "-r", "-S", "-b", name, "-t", "%7"}
	if !reflect.DeepEqual(r.calls[0], want) {
		t.Errorf("argv = %q\nwant  %q", r.calls[0], want)
	}
	if string(r.stdins[0]) != text {
		t.Errorf("stdin differs from the text (%d bytes, want %d)", len(r.stdins[0]), len(text))
	}
	for _, a := range r.calls[0] {
		if a == "-p" {
			t.Error("paste must not request bracketed paste (-p)")
		}
	}
}

func TestSendLiteralPasteNamesAreUnique(t *testing.T) {
	r := &recRunner{}
	c := newClient(r)
	text := strings.Repeat("b", literalSendKeysMax+1)
	for i := 0; i < 3; i++ {
		if err := c.SendLiteral("%1", text); err != nil {
			t.Fatal(err)
		}
	}
	seen := map[string]bool{}
	for _, argv := range r.calls {
		seen[pasteName(t, argv)] = true
	}
	if len(seen) != 3 {
		t.Errorf("buffer names %v, want 3 distinct", seen)
	}
}

func TestSendLiteralOldTmuxWithoutPasteS(t *testing.T) {
	r := &recRunner{errs: []error{errors.New("exit status 1: command paste-buffer: unknown flag -S")}}
	c := newClient(r)
	text := strings.Repeat("c", literalSendKeysMax+1)
	if err := c.SendLiteral("%2", text); err != nil {
		t.Fatalf("SendLiteral on an old tmux: %v", err)
	}
	if len(r.calls) != 2 {
		t.Fatalf("calls = %q, want a retry without -S", r.calls)
	}
	for _, a := range r.calls[1] {
		if a == "-S" {
			t.Fatalf("retry still passes -S: %q", r.calls[1])
		}
	}
	if string(r.stdins[1]) != text {
		t.Error("retry lost the text")
	}
	// Remembered: the next large send goes straight to the form without -S.
	if err := c.SendLiteral("%2", text); err != nil {
		t.Fatal(err)
	}
	if len(r.calls) != 3 || strings.Contains(strings.Join(r.calls[2], " "), " -S ") {
		t.Errorf("third call %q, want one call without -S", r.calls[len(r.calls)-1])
	}
}

func TestSendLiteralPasteFailureDeletesBuffer(t *testing.T) {
	r := &recRunner{errs: []error{errors.New("exit status 1: can't find pane: %9")}}
	err := newClient(r).SendLiteral("%9", strings.Repeat("d", literalSendKeysMax+1))
	if err == nil || !strings.Contains(err.Error(), "can't find pane") {
		t.Fatalf("err = %v, want the paste error", err)
	}
	if len(r.calls) != 2 {
		t.Fatalf("calls = %q, want the paste then delete-buffer", r.calls)
	}
	want := []string{"tmux", "-L", "pairmux", "delete-buffer", "-b", pasteName(t, r.calls[0])}
	if !reflect.DeepEqual(r.calls[1], want) {
		t.Errorf("cleanup = %q, want %q", r.calls[1], want)
	}
}
