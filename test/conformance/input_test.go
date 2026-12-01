//go:build integration

package conformance

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

// inputOnWindows is why the byte-exact input tests do not run on Windows.
const inputOnWindows = "byte-exact input through ConPTY is not part of this suite (unverified)"

// keylog is a pane running the key-logger fixture: every byte the program
// reads is appended to file, so input is compared byte for byte.
type keylog struct {
	e    *endpoint
	p    *pane
	file string
	off  int
}

func newKeylog(t *testing.T, e *endpoint, app bool) *keylog {
	t.Helper()
	k := &keylog{e: e, file: filepath.Join(e.dir, fmt.Sprintf("keys-%d", e.seq.Add(1)))}
	args := []string{k.file}
	if app {
		args = append(args, "app")
	}
	k.p = e.create(t, "keylog", fixture("keylog", args...))
	e.waitScreen(t, k.p, "KEYLOG-READY")
	return k
}

// received sends with send and returns the bytes the program read since the
// previous call: at least n of them, plus whatever arrives shortly after
// (so extra bytes are caught too).
func (k *keylog) received(t *testing.T, n int, send func() error) []byte {
	t.Helper()
	if err := send(); err != nil {
		t.Fatalf("send: %v", err)
	}
	var data []byte
	if n > 0 {
		data = waitFile(t, k.file, k.off+n)
	}
	time.Sleep(150 * time.Millisecond)
	data, _ = os.ReadFile(k.file)
	got := data[k.off:]
	k.off = len(data)
	return got
}

// TestSendLiteral — SendLiteral.
//
// Contract: text reaches the program's input exactly as given, with no
// key-name interpretation: ASCII, a leading "-" or "--", UTF-8 (CJK, emoji,
// combining marks), control characters and escape sequences, tabs, CR, LF
// (multi-line text is not turned into Enter keys), an 8 KiB block, and large
// text: past tmux's ~16 KiB command limit up to 1 MiB, with multi-byte
// characters straddling every size boundary either backend could split at.
// An empty string sends nothing and is not an error.
func TestSendLiteral(t *testing.T) {
	unixOnly(t, inputOnWindows)
	eachBackend(t, func(t *testing.T, e *endpoint) {
		k := newKeylog(t, e, false)
		cases := []struct{ name, text string }{
			{"ascii", "hello world"},
			{"leading dash", "-n -- leading dash"},
			{"double dash only", "--"},
			{"key name is literal", "Enter"},
			{"utf8", "中文 カナ 한글 😀 é"},
			{"tab and cr", "a\tb\r"},
			{"control bytes", "\x03\x04\x1a"},
			{"escape sequence", "\x1b[A\x1bOP"},
			{"semicolon", "a;b \\; c"},
			{"8 KiB", strings.Repeat("0123456789abcdef", 512)},
		}
		for _, c := range cases {
			got := k.received(t, len(c.text), func() error { return e.m.SendLiteral(k.p.id, c.text) })
			same(t, e, "SendLiteral "+c.name, string(got), c.text)
		}
		got := k.received(t, 0, func() error { return e.m.SendLiteral(k.p.id, "") })
		same(t, e, "SendLiteral empty", string(got), "")

		for _, c := range largeLiterals() {
			var err error
			got = k.received(t, 0, func() error { err = e.m.SendLiteral(k.p.id, c.text); return nil })
			if err == nil && len(got) < len(c.text) {
				got = append(got, k.received(t, len(c.text)-len(got), func() error { return nil })...)
			}
			same(t, e, "SendLiteral "+c.name+": error class / bytes delivered",
				fmt.Sprint(errClass(err), " ", len(got)), fmt.Sprint("nil ", len(c.text)))
			if string(got) != c.text {
				t.Errorf("SendLiteral %s (%s): delivered bytes differ from the text sent", c.name, e.kind)
			}
		}

		multi := "line1\nline2\r\nline3\n"
		got = k.received(t, len(multi), func() error { return e.m.SendLiteral(k.p.id, multi) })
		same(t, e, "SendLiteral multi-line", string(got), multi)
	})
}

// largeLiterals are SendLiteral cases around and far beyond the sizes a
// backend could treat specially: tmux's client message limit (16341 bytes of
// text is the most one send-keys carries), the tmux backend's switch from
// send-keys to a paste buffer (8 KiB), and 64 KiB / 1 MiB. Content encodes
// its own offsets, so a reordered or repeated piece cannot pass for the
// original; multi-byte cases place a 2-, 3- or 4-byte character across each
// boundary at every split point.
func largeLiterals() []struct{ name, text string } {
	counted := func(n int) string {
		var b strings.Builder
		for i := 0; b.Len() < n; i++ {
			fmt.Fprintf(&b, "%07x|", i)
		}
		return b.String()[:n]
	}
	cases := []struct{ name, text string }{
		{"16341 bytes", counted(16341)},
		{"16342 bytes", counted(16342)},
		{"64 KiB", counted(64 << 10)},
		{"1 MiB", counted(1 << 20)},
		// LF stays LF and control bytes stay raw past the limit too.
		{"20 KiB of lines and control bytes", strings.Repeat(counted(60)+"\x03\x1b[A\t\r\n", 320)},
	}
	for _, at := range []int{8191, 8192, 8193, 16341, 16342, 16384} {
		for _, r := range []string{"é", "中", "😀"} {
			for k := 1; k < len(r); k++ {
				text := counted(at-k) + r + "中文 カナ 😀 é" + counted(100)
				cases = append(cases, struct{ name, text string }{
					fmt.Sprintf("%q across byte %d (+%d)", r, at, k), text})
			}
		}
	}
	return cases
}

// sendKeyBytes is what each key name in the CLI's send allowlist
// (internal/cli/commands.go validKey) must deliver, in normal cursor mode.
var sendKeyBytes = func() map[string]string {
	m := map[string]string{
		"Enter": "\r", "Escape": "\x1b", "Tab": "\t", "Space": " ", "BSpace": "\x7f",
		"Up": "\x1b[A", "Down": "\x1b[B", "Right": "\x1b[C", "Left": "\x1b[D",
		"PPage": "\x1b[5~", "NPage": "\x1b[6~", "DC": "\x1b[3~",
		"F1": "\x1bOP", "F2": "\x1bOQ", "F3": "\x1bOR", "F4": "\x1bOS",
		"F5": "\x1b[15~", "F6": "\x1b[17~", "F7": "\x1b[18~", "F8": "\x1b[19~",
		"F9": "\x1b[20~", "F10": "\x1b[21~", "F11": "\x1b[23~", "F12": "\x1b[24~",
	}
	for c := 'a'; c <= 'z'; c++ {
		m["C-"+string(c)] = string(rune(c - 'a' + 1))
		m["M-"+string(c)] = "\x1b" + string(c)
	}
	return m
}()

// TestSendKeys — SendKeys.
//
// Contract: every key name the CLI admits (validKey) delivers the bytes an
// xterm-compatible terminal sends for it, identically on both backends;
// several keys in one call arrive in order; cursor keys follow the program's
// DECCKM (application cursor) mode. Home/End (deviation home-end) and a name
// outside the allowlist (deviation unknown-key) differ.
func TestSendKeys(t *testing.T) {
	unixOnly(t, inputOnWindows)
	eachBackend(t, func(t *testing.T, e *endpoint) {
		k := newKeylog(t, e, false)
		// Raw mode: C-c, C-z, C-s and C-q are bytes here, not signals or flow control.
		for _, name := range sortedKeys(sendKeyBytes) {
			want := sendKeyBytes[name]
			got := k.received(t, len(want), func() error { return e.m.SendKeys(k.p.id, name) })
			same(t, e, "SendKeys "+name, string(got), want)
		}
		got := k.received(t, 3, func() error { return e.m.SendKeys(k.p.id, "Tab", "C-a", "Enter") })
		same(t, e, "SendKeys sequence", string(got), "\t\x01\r")

		got = k.received(t, 3, func() error { return e.m.SendKeys(k.p.id, "Home") })
		differ(t, e, "home-end", "SendKeys Home", string(got), "\x1b[1~", "\x1b[H")
		got = k.received(t, 3, func() error { return e.m.SendKeys(k.p.id, "End") })
		differ(t, e, "home-end", "SendKeys End", string(got), "\x1b[4~", "\x1b[F")

		var err error
		got = k.received(t, 0, func() error { err = e.m.SendKeys(k.p.id, "NotAKey"); return nil })
		differ(t, e, "unknown-key", "SendKeys(NotAKey) result", errClass(err)+"/"+string(got), "nil/NotAKey", "error/")

		app := newKeylog(t, e, true)
		for _, c := range []struct{ key, want string }{
			{"Up", "\x1bOA"}, {"Down", "\x1bOB"}, {"Right", "\x1bOC"}, {"Left", "\x1bOD"},
		} {
			got := app.received(t, len(c.want), func() error { return e.m.SendKeys(app.p.id, c.key) })
			same(t, e, "SendKeys "+c.key+" in application cursor mode", string(got), c.want)
		}
	})
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
