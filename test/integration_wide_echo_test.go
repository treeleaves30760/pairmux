//go:build integration

package integration

import (
	"strings"
	"testing"
)

// A command line with wide characters, longer than the terminal is wide, is no
// part of the output, whatever the line editor does to wrap it.
func TestRunWideCommandLine(t *testing.T) {
	for _, shell := range []string{"/bin/zsh", "/bin/bash", "/bin/sh"} {
		t.Run(shell, func(t *testing.T) {
			e := newEnv(t, shell)
			pmx1(t, e, "new", "--name", "wide", "--size", "61x20")
			for n := 18; n < 34; n++ {
				command := "true " + strings.Repeat("訓", n) + "; echo 輸出 "
				if got := pmx1(t, e, "run", "wide", command).Output; got != "輸出" {
					t.Errorf("%d wide characters: output %q", n, got)
				}
			}
		})
	}
}
