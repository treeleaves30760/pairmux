//go:build !windows

package cli

import (
	"os"

	"github.com/treeleaves30760/pairmux/internal/muxd"
)

// isTerminal reports whether f is an interactive terminal.
func isTerminal(f *os.File) bool {
	return muxd.IsTerminal(f)
}
