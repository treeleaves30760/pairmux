package core

import "testing"

func TestCutEnv(t *testing.T) {
	for _, tt := range []struct {
		in, k, v string
		ok       bool
	}{
		{"A=1", "A", "1", true},
		{"A=", "A", "", true},
		{"A=x=y", "A", "x=y", true},
		// Windows' hidden per-drive variables: the leading '=' is part of
		// the name, which runs to the next '='.
		{`=C:=C:\Users\x`, "=C:", `C:\Users\x`, true},
		{"=ExitCode=00000000", "=ExitCode", "00000000", true},
		{"=C:=", "=C:", "", true},
		{"NOEQUALS", "", "", false},
		{"", "", "", false},
		{"=", "", "", false},
		{"=v", "", "", false},
		{"==v", "", "", false},
	} {
		k, v, ok := CutEnv(tt.in)
		if k != tt.k || v != tt.v || ok != tt.ok {
			t.Errorf("CutEnv(%q) = %q, %q, %v; want %q, %q, %v", tt.in, k, v, ok, tt.k, tt.v, tt.ok)
		}
	}
}
