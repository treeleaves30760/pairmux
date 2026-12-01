package detect

import (
	"os"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/journal"
)

// TestCorrelatedHeldDBeatsAPrompt: a C-less completion (bash 3.2, which emits
// D but no C) is held for graceNoC. The prompt check must not fire in that
// window: the shell has printed D, so whatever prompt-shaped line is on screen
// is not the finished command asking a question. A single scan (timeout 0, the
// shape lazy settlement had) used to report awaiting-input here, and a caller
// that took "not done" for "still running" refused the terminal for as long
// as it stayed quiet.
func TestCorrelatedHeldDBeatsAPrompt(t *testing.T) {
	j := mustOpen(t)
	from := int64(len("$ "))
	raw := []byte("$ sleep 0.3; echo late\r\nlate\r\n")
	raw = append(raw, buildOSC("133;D;0", "bel")...)
	raw = append(raw, buildOSC("133;A", "bel")...)
	raw = append(raw, []byte("Continue? [y/N] ")...) // a recognised prompt line
	writeRawFile(t, j, raw)
	old := time.Now().Add(-5 * time.Second) // quiet past every settle gate
	if err := os.Chtimes(j.RawPath(), old, old); err != nil {
		t.Fatal(err)
	}

	for _, timeout := range []time.Duration{0, 400 * time.Millisecond} {
		res, err := WaitCommandCorrelated(j, from, timeout, 10*time.Millisecond, true, "")
		if err != nil {
			t.Fatal(err)
		}
		if res.Outcome != OutcomeDone || res.ExitCode != 0 {
			t.Fatalf("timeout %s: outcome = %v (%+v), want the held D accepted as done", timeout, res.Outcome, res)
		}
	}

	// Without a D the same screen, past the typed offset, is a prompt.
	j2 := mustOpen(t)
	writeRawFile(t, j2, []byte("$ read -p 'Continue? [y/N] ' a\r\nContinue? [y/N] "))
	if err := os.Chtimes(j2.RawPath(), old, old); err != nil {
		t.Fatal(err)
	}
	if res, _ := WaitCommandCorrelated(j2, 2, 0, 0, true, ""); res.Outcome != OutcomeAwaitingInput {
		t.Fatalf("no completion: outcome = %v, want awaiting-input", res.Outcome)
	}
}

// TestPromptNeedsOutputPastTheTypedOffset distinguishes the rule kept in
// promptCheckDue (something arrived after the command was typed) from the one
// it replaced (quiet counted from the wait's start). Here the journal ends
// exactly where the command was typed, on a line that is a recognised prompt
// and has been quiet for a minute — a shell that has not reacted yet, frozen
// or slow. Counting quiet from the wait's start would report it once the
// settle period had passed inside the wait; the shell has shown nothing for
// this command, so the wait must keep waiting.
func TestPromptNeedsOutputPastTheTypedOffset(t *testing.T) {
	old := time.Now().Add(-time.Minute)
	for _, tc := range []struct {
		name string
		wait func(j *journal.Journal, from int64) (RunResult, error)
	}{
		{"hooks correlated", func(j *journal.Journal, from int64) (RunResult, error) {
			return WaitCommandCorrelated(j, from, 1500*time.Millisecond, 20*time.Millisecond, true, "")
		}},
		{"sentinel", func(j *journal.Journal, from int64) (RunResult, error) {
			return WaitCommand(j, from, core.ModeSentinel, false, 1500*time.Millisecond, 20*time.Millisecond, "")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			j := mustOpen(t)
			writeRawFile(t, j, []byte("Continue? [y/N] "))
			if err := os.Chtimes(j.RawPath(), old, old); err != nil {
				t.Fatal(err)
			}
			res, err := tc.wait(j, j.Size())
			if err != nil {
				t.Fatal(err)
			}
			if res.Outcome != OutcomeTimeout {
				t.Fatalf("outcome = %v, want timeout: nothing arrived after the command was typed", res.Outcome)
			}
		})
	}
}
