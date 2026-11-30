//go:build integration

package conformance

import (
	"reflect"
	"regexp"
	"testing"
)

// same asserts a parity guarantee: both backends must produce want.
func same[T any](t *testing.T, e *endpoint, what string, got, want T) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s (%s): got %#v, want %#v (a parity guarantee: both backends must agree)", what, e.kind, got, want)
	}
}

// differ asserts a known deviation: each backend produces its own documented
// value. A backend that behaves like the other one fails too, so a deviation
// that has been closed is noticed and its table entry removed.
func differ[T any](t *testing.T, e *endpoint, id, what string, got, wantTmux, wantBuiltin T) {
	t.Helper()
	d, ok := deviationByID[id]
	if !ok {
		t.Fatalf("deviation %q is not in the deviation table", id)
	}
	want, other := wantTmux, wantBuiltin
	if e.builtin() {
		want, other = wantBuiltin, wantTmux
	}
	if reflect.DeepEqual(got, want) {
		return
	}
	label := "deviation"
	if d.Bug {
		label = "known bug"
	}
	if reflect.DeepEqual(got, other) {
		t.Errorf("%s (%s): %s %q is no longer observed — the backends now agree on %#v; remove it from the table and assert parity",
			what, e.kind, label, id, got)
		return
	}
	t.Errorf("%s (%s): got %#v, want %#v per %s %q (%s); this is a NEW difference",
		what, e.kind, got, want, label, id, d.Summary)
}

// osBug asserts a known bug that only one OS shows, on one backend: got must
// be buggy on that OS and fixed (!buggy) elsewhere. Seeing the fixed value
// where the bug is expected means it was fixed: remove the entry.
func osBug(t *testing.T, e *endpoint, id, what string, got, buggy bool) {
	t.Helper()
	if _, ok := deviationByID[id]; !ok {
		t.Fatalf("deviation %q is not in the deviation table", id)
	}
	if got == buggy {
		return
	}
	if buggy {
		t.Errorf("%s (%s): known bug %q is no longer observed; remove it from the table", what, e.kind, id)
	} else {
		t.Errorf("%s (%s): got %v; known bug %q now shows on this OS too (a NEW difference)", what, e.kind, got, id)
	}
}

// TestDeviationTable keeps the table honest: every entry names both
// behaviours and the file:line that causes it, and IDs are unique.
func TestDeviationTable(t *testing.T) {
	cause := regexp.MustCompile(`[\w/.-]+\.go:\d+`)
	seen := map[string]bool{}
	for _, d := range deviations {
		if seen[d.ID] {
			t.Errorf("duplicate deviation %q", d.ID)
		}
		seen[d.ID] = true
		if d.Tmux == "" || d.Builtin == "" || d.Summary == "" {
			t.Errorf("deviation %q must describe both backends and summarise", d.ID)
		}
		if !cause.MatchString(d.Cause) {
			t.Errorf("deviation %q: Cause %q names no file:line", d.ID, d.Cause)
		}
		label := "deviation"
		if d.Bug {
			label = "BUG"
		}
		t.Logf("%s %s: tmux: %s; builtin: %s [%s]", label, d.ID, d.Tmux, d.Builtin, d.Cause)
	}
}

var deviationByID = func() map[string]deviation {
	m := map[string]deviation{}
	for _, d := range deviations {
		m[d.ID] = d
	}
	return m
}()

// deviation is one known, documented difference between the backends.
type deviation struct {
	ID      string
	Summary string
	Tmux    string // what tmux does
	Builtin string // what the built-in multiplexer does
	Cause   string // file:line(s) responsible
	Bug     bool   // a defect to fix on its own branch, not a design difference
}
