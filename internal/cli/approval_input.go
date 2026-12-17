package cli

import (
	"fmt"
	"strings"

	"github.com/treeleaves30760/pairmux/internal/output"
)

// submitKeys includes the keypad spelling even though validKey does not
// currently admit it. A pending request takes precedence over a key error.
func submitKeys(keys []string, enter bool) bool {
	if enter {
		return true
	}
	for _, k := range keys {
		switch k {
		case "Enter", "KPEnter", "C-m", "C-j":
			return true
		}
	}
	return false
}

// describeSend renders the actual replay, never the edited policy view.
// Quoting makes controls, embedded newlines and trailing whitespace visible.
func describeSend(a *output.Approval, raw []byte, keys []string, enter bool) {
	var b strings.Builder
	if len(raw) > 0 {
		fmt.Fprintf(&b, "hex %q", raw)
		a.Submits = strings.ContainsAny(string(raw), "\r\n")
	} else {
		fmt.Fprintf(&b, "text %q", a.Command)
		for _, key := range keys {
			b.WriteString(" --key " + key)
		}
		if enter {
			b.WriteString(" --enter")
		}
		a.Keys, a.Enter = keys, enter
		a.Submits = submitKeys(keys, enter) || strings.ContainsAny(a.Command, "\r\n")
	}
	if a.Submits {
		b.WriteString(" (submits)")
	} else {
		b.WriteString(" (no submit)")
	}
	a.Input = b.String()
}
