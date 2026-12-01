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

	// Without a D the same screen is a prompt — but only once the wait itself
	// has seen it hold still (TestCommandQuietCountsFromItsStart).
	j2 := mustOpen(t)
	writeRawFile(t, j2, []byte("$ read -p 'Continue? [y/N] ' a\r\nContinue? [y/N] "))
	if err := os.Chtimes(j2.RawPath(), old, old); err != nil {
		t.Fatal(err)
	}
	if res, _ := WaitCommandCorrelated(j2, 2, 3*time.Second, 20*time.Millisecond, true, ""); res.Outcome != OutcomeAwaitingInput {
		t.Fatalf("no completion: outcome = %v, want awaiting-input", res.Outcome)
	}
}

// TestCommandQuietCountsFromItsStart: a terminal that sat quiet before the
// command was typed has not been quiet *for the command*. The first poll of a
// run's wait used to see the earlier silence — before the shell had echoed
// anything — and call the screen a prompt; on bash 3.2 at its idle prompt that
// was "a program parked on a keystroke", and run answered awaiting-input for a
// command that had not started. The settle period now counts from the wait's
// start, so a prompt is reported refineQuiet after it at the earliest.
func TestCommandQuietCountsFromItsStart(t *testing.T) {
	old := time.Now().Add(-time.Minute)
	for _, tc := range []struct {
		name string
		wait func(j *journal.Journal) (RunResult, error)
	}{
		{"hooks correlated", func(j *journal.Journal) (RunResult, error) {
			return WaitCommandCorrelated(j, 2, 3*time.Second, 20*time.Millisecond, true, "")
		}},
		{"sentinel", func(j *journal.Journal) (RunResult, error) {
			return WaitCommand(j, 2, core.ModeSentinel, false, 3*time.Second, 20*time.Millisecond, "")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			j := mustOpen(t)
			writeRawFile(t, j, []byte("$ Continue? [y/N] "))
			if err := os.Chtimes(j.RawPath(), old, old); err != nil {
				t.Fatal(err)
			}
			start := time.Now()
			res, err := tc.wait(j)
			if err != nil {
				t.Fatal(err)
			}
			if res.Outcome != OutcomeAwaitingInput {
				t.Fatalf("outcome = %v, want awaiting-input", res.Outcome)
			}
			if took := time.Since(start); took < refineQuiet {
				t.Fatalf("prompt reported after %s, before the wait had seen %s of quiet", took, refineQuiet)
			}
		})
	}
}
