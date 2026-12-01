//go:build integration

package integration

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestPowerShellRunsAcrossScreenScroll runs enough commands to scroll the
// pane. On the run where the screen first scrolls, ConPTY emits its
// cursor-show between the \r and \n that end the output line; shaping read
// that as a carriage-return overwrite and returned the run with no output.
func TestPowerShellRunsAcrossScreenScroll(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows PowerShell is Windows-only")
	}
	t.Setenv("PAIRMUX_SHELL", filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe"))
	e := newEnv(t, "")
	dumpJournalOnFailure(t, e, "ps")
	start := time.Now()
	created, code := pmx(t, e, "new", "--name", "ps")
	if code != 0 || !created.OK {
		t.Fatalf("new: code=%d env=%+v", code, created)
	}
	// A slow cold start degrades the terminal to sentinel mode; say so on
	// failure, since it changes what is typed.
	newInfo := fmt.Sprintf("new took %s, mode %s", time.Since(start).Round(time.Millisecond), created.Mode)
	for n := 1; n <= 60; n++ {
		want := fmt.Sprintf("iter-%d", n)
		env, code := pmx(t, e, "run", "ps", "echo "+want)
		if code != 0 || env.Status != "done" || env.ExitCode == nil || *env.ExitCode != 0 {
			t.Fatalf("run %d (%s): code=%d env=%+v", n, newInfo, code, env)
		}
		if got := strings.TrimSpace(env.Output); got != want {
			t.Fatalf("run %d (%s): output %q, want %q", n, newInfo, env.Output, want)
		}
	}
}

// TestPowerShellHistorySuggestionStaysOutOfRun: PSReadLine 2.1+ draws an
// inline suggestion from the saved history after each typed character. Typing
// "echo <tok>-1" in a new terminal after another one ran "echo <tok>-12345"
// left the suggestion's tail ("2345") in raw.log between the echo and the
// output, and the run returned "echo <tok>-12345" as output. pairmux's
// PowerShell integration turns inline prediction off. Run for pwsh 7
// (PSReadLine 2.4, prediction on by default) and for Windows PowerShell, whose
// PSReadLine depends on the inherited PSModulePath. The history file is the
// runner's own, shared by every PowerShell test.
func TestPowerShellHistorySuggestionStaysOutOfRun(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("PowerShell under ConPTY is Windows-only")
	}
	shells := map[string]string{
		"powershell": filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe"),
	}
	if p, err := exec.LookPath("pwsh.exe"); err == nil {
		shells["pwsh"] = p
	}
	for name, shell := range shells {
		t.Run(name, func(t *testing.T) {
			t.Setenv("PAIRMUX_SHELL", shell)
			e := newEnv(t, "")
			tok := fmt.Sprintf("pmx-hist-%d", time.Now().UnixNano())
			// The first terminal saves the longer command to the history; the
			// second loads it at start-up and types a prefix of it.
			for _, step := range []struct{ term, word string }{
				{"seed", tok + "-12345"},
				{"hist", tok + "-1"},
			} {
				dumpJournalOnFailure(t, e, step.term)
				if env, code := pmx(t, e, "new", "--name", step.term); code != 0 || !env.OK {
					t.Fatalf("new %s: code=%d env=%+v", step.term, code, env)
				}
				env, code := pmx(t, e, "run", step.term, "echo "+step.word)
				if code != 0 || env.Status != "done" {
					t.Fatalf("run %s: code=%d env=%+v", step.word, code, env)
				}
				if got := strings.TrimSpace(env.Output); got != step.word {
					t.Fatalf("run %s: output %q", step.word, env.Output)
				}
			}
			env, code := pmx(t, e, "run", "hist", "(Get-PSReadLineOption).PredictionSource")
			if code != 0 || env.Status != "done" {
				t.Fatalf("PredictionSource: code=%d env=%+v", code, env)
			}
			// Empty where PSReadLine predates predictions (2.0).
			if got := strings.TrimSpace(env.Output); got != "" && got != "None" {
				t.Fatalf("PredictionSource = %q, want None", got)
			}
		})
	}
}
