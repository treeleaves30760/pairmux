package cli

import (
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/treeleaves30760/pairmux/internal/mux"
	"github.com/treeleaves30760/pairmux/internal/output"
)

// send --hex delivers exact bytes: each argument after --hex (up to the next
// flag) is an even-length hex string, and their bytes are sent concatenated in
// order, with no key names, no newline translation and no UTF-8 requirement.
// Like --key, the bytes are keystrokes, not a command line, so the approval
// policy does not see them.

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
