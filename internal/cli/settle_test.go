package cli

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/detect"
	"github.com/treeleaves30760/pairmux/internal/journal"
)

func osc(payload string) string { return "\x1b]" + payload + "\x07" }

// TestSettledCompletionAgreesWithDeriveStatus: whenever DeriveStatus — what
// peek and ls show — calls a terminal with a pending command idle, settlement
// finds the completion to record, whatever prompt-shaped text the screen ends
// on and however long it has been quiet. Otherwise run refuses a terminal the
// caller has just been told is idle.
func TestSettledCompletionAgreesWithDeriveStatus(t *testing.T) {
	old := time.Now().Add(-time.Minute)
	for _, tc := range []struct {
		name    string
		mode    core.Mode
		bounded bool
		raw     string
		done    bool
		ec      int
	}{
		{"hooks, no C (bash 3.2), prompt-shaped tail", core.ModeHooks, false,
			"cmd\r\nlate\r\n" + osc("133;D;0") + osc("133;A") + "Continue? [y/N] ", true, 0},
		{"hooks, C then D", core.ModeHooks, false,
			osc("133;C") + "x\r\n" + osc("133;D;3") + osc("133;A") + "$ ", true, 3},
		{"hooks, still running at a prompt", core.ModeHooks, false,
			osc("133;C") + "Password: ", false, 0},
		{"sentinel", core.ModeSentinel, false,
			"x\r\n" + osc("7779;p;4") + "PS> ", true, 4},
		{"bounded sentinel", core.ModeSentinel, true,
			"x\r\n" + osc("7779;p;5") + core.SentinelBoundary + "C:\\> ", true, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			j, err := journal.Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			raw := "$ " + tc.raw
			if err := os.WriteFile(filepath.Join(dir, "raw.log"), []byte(raw), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(j.RawPath(), old, old); err != nil {
				t.Fatal(err)
			}
			if err := j.AppendEvent(core.Event{Type: core.EvCmdStart, CmdID: 1, Offset: 2}); err != nil {
				t.Fatal(err)
			}
			idle := detect.DeriveStatus(j, true, tc.mode) == core.StatusIdle
			res := settledCompletion(j, 2, tc.mode, tc.bounded)
			done := res.Outcome == detect.OutcomeDone
			if done != tc.done || idle != tc.done {
				t.Fatalf("settled=%v derive-idle=%v, want both %v (%+v)", done, idle, tc.done, res)
			}
			if done && res.ExitCode != tc.ec {
				t.Fatalf("exit code = %d, want %d", res.ExitCode, tc.ec)
			}
		})
	}
}
