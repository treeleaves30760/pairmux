package state

import (
	"testing"

	"github.com/treeleaves30760/pairmux/internal/mux"
)

// TestKnownNeedsNoMultiplexer: Known reads state only, so it works where no
// tmux is installed (the unit jobs on macOS and Windows).
func TestKnownNeedsNoMultiplexer(t *testing.T) {
	root := t.TempDir()
	mkTerm(t, root, "top", "build")
	if !Known(root, mux.BackendTmux, "top", "build") {
		t.Fatal("existing terminal not known")
	}
	for _, c := range []struct{ socket, name string }{
		{"top", "ghost"}, {"other", "build"}, {"top", "Bad/Name"},
	} {
		if Known(root, mux.BackendTmux, c.socket, c.name) {
			t.Fatalf("Known(%q, %q) = true", c.socket, c.name)
		}
	}
	// The built-in backend keeps a separate namespace.
	if Known(root, mux.BackendBuiltin, "top", "build") {
		t.Fatal("a tmux terminal is known on the built-in backend")
	}
}
