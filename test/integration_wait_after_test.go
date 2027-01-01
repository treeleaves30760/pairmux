//go:build integration

package integration

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestWaitCmdPattern: a wait on a command finds a line printed before it
// began, goes on after it without a gap, and ends with the command.
func TestWaitCmdPattern(t *testing.T) {
	for _, sh := range []struct{ name, path string }{{"bash", bashShell}, {"sh", "/bin/sh"}} {
		t.Run(sh.name, func(t *testing.T) {
			e := newEnv(t, sh.path)
			pmx(t, e, "new", "--name", "t1")
			pmx(t, e, "run", "t1", "echo ALERT from an earlier command", "--timeout", "30s")
			dir := t.TempDir()
			one, two := filepath.Join(dir, "one"), filepath.Join(dir, "two")
			wait := func(gate string) string { return "while [ ! -f " + gate + " ]; do sleep 0.1; done" }
			job := "echo 'ALERT 1'; echo fine; echo 'ALERT 2'; " + wait(one) + "; echo 'ALERT 3'; " + wait(two) + "; echo 'ALERT 4'; sh -c 'exit 5'"
			run, _ := pmx(t, e, "run", "t1", job, "--timeout", "1s")
			if run.Status != "running" || run.CmdID == 0 {
				t.Fatalf("run: %+v", run)
			}
			id := fmt.Sprint(run.CmdID)
			base := []string{"wait", "t1", "--done", "--cmd", id, "--pattern", `^ALERT \d`, "--timeout"}

			after := int64(0)
			next := func(want string) {
				t.Helper()
				args := append(append([]string{}, base...), "30s")
				if after > 0 {
					args = append(args, "--after", fmt.Sprint(after))
				}
				got, code := pmx(t, e, args...)
				lines := strings.Split(got.Output, "\n")
				if code != 0 || got.Status != "pattern-found" || lines[len(lines)-1] != want || got.CmdID != run.CmdID {
					t.Fatalf("code=%d env=%+v, want %q", code, got, want)
				}
				if got.After <= after || !nextContains(got.Next, fmt.Sprintf("--done --cmd %s --timeout 30s", id)) && !nextContains(got.Next, fmt.Sprintf("--after %d", got.After)) {
					t.Fatalf("after=%d next=%v", got.After, got.Next)
				}
				after = got.After
			}
			next("ALERT 1")
			next("ALERT 2")

			quiet, _ := pmx(t, e, append(append([]string{}, base...), "20s", "--after", fmt.Sprint(after), "--stable", "700")...)
			if quiet.Status != "stable" || quiet.After < after || quiet.CmdID != run.CmdID {
				t.Fatalf("with nothing new: %+v, want stable and after %d or more", quiet, after)
			}
			late, _ := pmx(t, e, append(append([]string{}, base...), "1s", "--after", fmt.Sprint(after))...)
			if late.Status != "timeout" || !nextContains(late.Next, fmt.Sprintf("--after %d", after)) {
				t.Fatalf("timeout: %+v, want a retry that keeps --after", late)
			}

			bare, _ := pmx(t, e, "wait", "t1", "--done", "--cmd", id, "--timeout", "300ms")
			if bare.Status != "timeout" || bare.After != 0 || nextContains(bare.Next, "--after") {
				t.Fatalf("without a pattern: %+v", bare)
			}

			// Printed while no wait runs, and still found.
			if err := os.WriteFile(one, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			next("ALERT 3")
			if err := os.WriteFile(two, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			for range 2 { // the last line may be seen before the end is
				got, _ := pmx(t, e, append(append([]string{}, base...), "30s", "--after", fmt.Sprint(after))...)
				if got.Status == "pattern-found" && strings.HasSuffix(got.Output, "ALERT 4") {
					after = got.After
					continue
				}
				if got.Status != "done" || got.ExitCode == nil || *got.ExitCode != 5 {
					t.Fatalf("end: %+v, want done with exit 5", got)
				}
				return
			}
			t.Fatal("the end of the command was never reported")
		})
	}
}

// TestRunLongCommandEcho: a shell without an output-start mark (bash before
// 4.4) redraws a command line wider than the terminal. Its end is not output.
func TestRunLongCommandEcho(t *testing.T) {
	for _, sh := range []string{bashShell, "/bin/sh", "/bin/zsh", "/opt/homebrew/bin/fish", "/usr/bin/fish", "/bin/dash"} {
		if _, err := os.Stat(sh); err != nil {
			continue
		}
		e := newEnv(t, sh)
		pmx(t, e, "new", "--name", "t1")
		for _, pad := range []int{150, 190, 230, 480} {
			cmd := "echo " + strings.Repeat("x", 3) + "; true " + strings.Repeat("a", pad) + "; echo 'the last words'"
			if env, _ := pmx(t, e, "run", "t1", cmd, "--timeout", "30s"); env.Output != "xxx\nthe last words" {
				t.Errorf("%s, %d wide: output %q", sh, len(cmd), env.Output)
			}
			// Output that reads like the end of the command line stays.
			cmd = "true " + strings.Repeat("a", pad) + "; echo hello"
			if env, _ := pmx(t, e, "run", "t1", cmd, "--timeout", "30s"); env.Output != "hello" {
				t.Errorf("%s, %d wide: output %q, want hello", sh, len(cmd), env.Output)
			}
		}
	}
}

func TestWaitAfterNeedsACommandAndAPattern(t *testing.T) {
	e := newEnv(t, bashShell)
	pmx(t, e, "new", "--name", "t1")
	for _, args := range [][]string{
		{"--after", "10"},
		{"--pattern", "x", "--after", "10"},
		{"--done", "--cmd", "1", "--after", "10"},
		{"--done", "--cmd", "1", "--pattern", "x", "--after", "0"},
		{"--done", "--cmd", "1", "--idle", "100"},
	} {
		if env, code := pmx(t, e, append([]string{"wait", "t1", "--timeout", "1s"}, args...)...); code != 2 {
			t.Errorf("%v: code=%d env=%+v, want a usage error", args, code, env)
		}
	}
}
