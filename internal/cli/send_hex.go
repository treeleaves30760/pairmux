package cli

import (
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/treeleaves30760/pairmux/internal/mux"
	"github.com/treeleaves30760/pairmux/internal/output"
	"github.com/treeleaves30760/pairmux/internal/policy"
)

// send --hex delivers exact bytes: each argument after --hex (up to the next
// flag) is an even-length hex string, and their bytes are sent concatenated in
// order, with no key names, no newline translation and no UTF-8 requirement.
// Only the policy uses a text view. Delivery always uses the original bytes.

// splitHexArgs takes send's --hex arguments out of args, in order: "--hex"
// (or "--hex=H") and every argument after it up to the next one that starts
// with "-". It returns the remaining arguments for the ordinary flag parser.
// A "--" ends the scan; whatever follows it is left alone.
func splitHexArgs(args []string) (rest, hexArgs []string, seen bool, err error) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			rest = append(rest, args[i:]...)
			break
		}
		name, val, hasVal := "", "", false
		if len(a) > 1 && a[0] == '-' {
			name, val, hasVal = splitFlag(a)
		}
		if name != "hex" {
			rest = append(rest, a)
			continue
		}
		seen = true
		n := len(hexArgs)
		if hasVal {
			hexArgs = append(hexArgs, val)
		}
		for i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
			i++
			hexArgs = append(hexArgs, args[i])
		}
		if len(hexArgs) == n {
			return nil, nil, true, errors.New("flag --hex needs a value")
		}
	}
	return rest, hexArgs, seen, nil
}

// decodeHexArgs concatenates the bytes of each hex argument, naming the first
// one that is not an even-length hex string.
func decodeHexArgs(args []string) ([]byte, error) {
	var out []byte
	for _, a := range args {
		b, err := hex.DecodeString(a)
		if err != nil {
			why := "not hex"
			if errors.Is(err, hex.ErrLength) {
				why = "odd number of hex digits"
			}
			return nil, fmt.Errorf("invalid --hex argument %q: %s", a, why)
		}
		out = append(out, b...)
	}
	if len(out) == 0 {
		return nil, errors.New("--hex has no bytes to send")
	}
	return out, nil
}

// Complete CSI, SS3 and OSC (terminated by BEL or ST), and the two-byte
// save/restore cursor controls. A bare ESC must not swallow a command letter.
var hexEscape = regexp.MustCompile(`(?:\x1b[\[O]|[\x8f\x9b])[0-?]*[ -/]*[@-~]|\x1b[78]|(?:\x1b\]|\x9d)[^\x07\x1b\x9c]*(?:\x07|\x1b\\|\x9c)`)

// Decode standalone 8-bit C1 controls as their Unicode equivalents. Never
// interpret a continuation byte inside a valid UTF-8 character as a control.
func hexText(raw []byte) string {
	s := string(raw)
	if utf8.ValidString(s) {
		return s
	}
	var b strings.Builder
	for len(s) > 0 {
		r, size := utf8.DecodeRuneInString(s)
		if r == utf8.RuneError && size == 1 {
			if s[0] >= 0x80 && s[0] <= 0x9f {
				b.WriteRune(rune(s[0]))
			}
		} else {
			b.WriteRune(r)
		}
		s = s[size:]
	}
	return b.String()
}

func hexLineView(s string, edit bool) string {
	line := make([]rune, 0, len(s))
	for _, r := range s {
		switch {
		case r == '\r' || r == '\n' || edit && (r == '\x15' || r == '\x03'):
			line = append(line, '\n')
		case edit && (r == '\b' || r == '\x7f'):
			if n := len(line); n > 0 && line[n-1] != '\n' {
				line = line[:n-1]
			}
		case edit && r == '\x17': // Ctrl-W erases trailing spaces, then a word.
			for len(line) > 0 && line[len(line)-1] != '\n' && unicode.IsSpace(line[len(line)-1]) {
				line = line[:len(line)-1]
			}
			for len(line) > 0 && !unicode.IsSpace(line[len(line)-1]) {
				line = line[:len(line)-1]
			}
		case r == '\t' || unicode.IsPrint(r):
			line = append(line, r)
		}
	}
	return string(line)
}

// A program may ignore controls, consume whole escape sequences or edit
// input. Check all three readings, without changing the bytes for replay.
func hexViews(raw []byte) []string {
	s := hexText(raw)
	views := []string{hexLineView(s, false)}
	if hexEscape.MatchString(s) {
		s = hexEscape.ReplaceAllString(s, "")
		views = append(views, hexLineView(s, false))
	}
	if strings.ContainsAny(s, "\b\x7f\x15\x03\x17") {
		views = append(views, hexLineView(s, true))
	}
	return views
}

// Each nonempty line in each view gets its own first match. The call
// is indivisible: any denial beats an ask, even in another view.
func matchHex(pol *policy.Policy, raw []byte) (string, policy.Rule, bool) {
	views := hexViews(raw)
	var held policy.Rule
match:
	for _, view := range views {
		for line := range strings.SplitSeq(view, "\n") {
			if line == "" {
				continue
			}
			rule, ok := pol.Match(line)
			if !ok || rule.Action == policy.Allow {
				continue
			}
			if rule.Action == policy.Deny {
				held = rule
				break match
			}
			if held.Action == "" {
				held = rule
			}
		}
	}
	if held.Action == "" {
		return "", policy.Rule{}, false
	}
	// Show a simple command as for --text. Quote the entire byte string
	// when control bytes or additional lines would otherwise be hidden.
	command := strings.TrimRight(views[0], "\n")
	line := strings.TrimSuffix(strings.TrimSuffix(string(raw), "\n"), "\r")
	if command != line || strings.ContainsAny(command, "\n\t") {
		command = fmt.Sprintf("%q", raw)
	}
	return command, held, true
}

// sendBytes sends b to the pane, explaining a multiplexer that cannot.
func (c *Ctx) sendBytes(paneID string, b []byte) (int, bool) {
	err := mux.SendBytes(c.Mux, paneID, b)
	switch {
	case err == nil:
		return 0, false
	case errors.Is(err, mux.ErrSendBytesUnsupported):
		return c.fail(output.CodeTmux,
			"the running built-in multiplexer is from an older pairmux and cannot send raw bytes (--hex)",
			"restart it once its terminals are no longer needed: pairmux kill --all"), true
	}
	return c.muxErr(err), true
}
