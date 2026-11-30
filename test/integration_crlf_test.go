//go:build integration

package integration

import (
	"strings"
	"testing"
)

// TestProgramCRLFOutputSurvives covers a program that writes "\r\n" itself on a
// cooked tty: ONLCR turns its "\n" into "\r\n", so each line reaches the
// journal as "line\r\r\n". That trailing run of \r is a line ending, not an
// overwrite: every shaped view (run output, log --cmd, log --grep, wait
// --pattern) must keep the lines.
func TestProgramCRLFOutputSurvives(t *testing.T) {
	e := newEnv(t, bashShell)
	pmx(t, e, "new", "--name", "t1")

	// The format string keeps the words out of the echoed command line, so only
	// the command's output can contain "crlf-alpha".
	env, _ := pmx(t, e, "run", "t1", `printf 'crlf-%s\r\n' alpha beta gamma`)
	if env.Status != "done" {
		t.Fatalf("run: %+v", env)
	}
	want := []string{"crlf-alpha", "crlf-beta", "crlf-gamma"}
	for _, w := range want {
		if !containsLine(strings.Split(env.Output, "\n"), w) {
			t.Errorf("run output = %q, missing line %q", env.Output, w)
		}
	}

	full, _ := pmx(t, e, "log", "t1", "--cmd", "1")
	for _, w := range want {
		if !containsLine(strings.Split(full.Output, "\n"), w) {
			t.Errorf("log --cmd 1 output = %q, missing line %q", full.Output, w)
		}
	}

	g, code := pmx(t, e, "log", "t1", "--grep", "^crlf-beta$")
	if code != 0 || !strings.Contains(g.Output, ":crlf-beta") {
		t.Errorf("log --grep: code=%d output=%q, want a crlf-beta match", code, g.Output)
	}

	pmx(t, e, "send", "t1", "--text", `sleep 1; printf 'CRWAIT%s\r\n' 42`, "--enter")
	w, code := pmx(t, e, "wait", "t1", "--pattern", "^CRWAIT42$", "--timeout", "20s")
	if code != 0 || w.Status != "pattern-found" || !strings.Contains(w.Output, "CRWAIT42") {
		t.Errorf("wait --pattern: code=%d env=%+v", code, w)
	}
}
