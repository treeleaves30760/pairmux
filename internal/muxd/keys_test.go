package muxd

import (
	"fmt"
	"strings"
	"testing"
)

func TestKeyBytes(t *testing.T) {
	cases := []struct {
		name string
		app  bool
		want string
	}{
		{"Enter", false, "\r"},
		{"C-c", false, "\x03"},
		{"C-a", false, "\x01"},
		{"C-z", false, "\x1a"},
		{"M-x", false, "\x1bx"},
		{"Up", false, "\x1b[A"},
		{"Up", true, "\x1bOA"},
		{"Home", true, "\x1bOH"},
		{"End", false, "\x1b[F"},
		{"PPage", false, "\x1b[5~"},
		{"DC", false, "\x1b[3~"},
		{"BSpace", false, "\x7f"},
		{"F1", false, "\x1bOP"},
		{"F12", false, "\x1b[24~"},
		{"Escape", false, "\x1b"},
		{"Space", false, " "},
		{"Tab", false, "\t"},
		{"BTab", false, "\x1b[Z"},
		{"C-Space", false, "\x00"},
		{`C-\`, false, "\x1c"},
		{"C-]", false, "\x1d"},
		{"C-^", false, "\x1e"},
		{"C-_", false, "\x1f"},
	}
	for _, c := range cases {
		got, err := keyBytes(c.name, c.app)
		if err != nil || string(got) != c.want {
			t.Errorf("keyBytes(%q, %v) = %q, %v; want %q", c.name, c.app, got, err, c.want)
		}
	}
	if _, err := keyBytes("Nope", false); err == nil {
		t.Error("unknown key accepted")
	}
}

func TestLiteralInputEndsLinesWithCROnWindows(t *testing.T) {
	for _, tt := range []struct{ goos, in, want string }{
		{"linux", "a\nb\r\nc", "a\nb\r\nc"},
		{"darwin", "a\nb", "a\nb"},
		{"windows", "left=1\nright=2\nprint(left)", "left=1\rright=2\rprint(left)"},
		{"windows", "a\r\nb\n", "a\rb\r"},
		{"windows", "a\rb", "a\rb"},
		{"windows", "no newline", "no newline"},
	} {
		if got := string(literalInput(tt.in, tt.goos)); got != tt.want {
			t.Errorf("literalInput(%q, %s) = %q, want %q", tt.in, tt.goos, got, tt.want)
		}
	}
}

// A server from before a key had a name refuses the whole request. The client
// then sends that key as bytes and the rest by name, in order, and nothing
// when it cannot.
func TestLaterKeysReachAnOlderServer(t *testing.T) {
	var got []string
	bytesKnown := true
	c := fakeServer(t, func(req request) response {
		switch {
		case req.Op == "send-keys":
			for _, k := range req.Keys {
				if _, later := laterKeys[k]; later || k == "Nope" {
					return response{Proto: 1, Error: fmt.Sprintf(errUnknownKey+" %q", k)}
				}
			}
			got = append(got, strings.Join(req.Keys, " "))
		case req.Op == opSendBytes && bytesKnown:
			got = append(got, fmt.Sprintf("%q", req.Data))
		default:
			return response{Proto: 1, Error: fmt.Sprintf("%s %q", errUnknownOp, req.Op)}
		}
		return response{Proto: 1, OK: true}
	})
	send := func(keys ...string) string {
		t.Helper()
		got = nil
		if err := c.SendKeys("%1", keys...); err != nil {
			got = append(got, "error: "+err.Error())
		}
		return strings.Join(got, "|")
	}
	for _, tc := range []struct{ keys, want string }{
		{"Up Enter", "Up Enter"},
		{"BTab", `"\x1b[Z"`},
		{"Up Down BTab BTab C-Space Enter", `Up Down|"\x1b[Z"|"\x1b[Z"|"\x00"|Enter`},
	} {
		if g := send(strings.Fields(tc.keys)...); g != tc.want {
			t.Errorf("%s: got %s, want %s", tc.keys, g, tc.want)
		}
	}
	if g := send("Nope"); !strings.HasPrefix(g, "error: ") || !strings.Contains(g, `unknown key "Nope"`) {
		t.Errorf("an unknown key: got %s", g)
	}
	bytesKnown = false
	if g := send("BTab", "Enter"); !strings.HasPrefix(g, "error: ") || !strings.Contains(g, `unknown key "BTab"`) {
		t.Errorf("a server that takes no bytes: got %s", g)
	}
}
