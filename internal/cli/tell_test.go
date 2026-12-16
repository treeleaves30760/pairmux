package cli

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/journal"
)

func TestPasteShown(t *testing.T) {
	const idle = "╭──────────────╮\n│ >            │\n╰──────────────╯\n  ? for shortcuts\n"
	for _, tc := range []struct {
		name                string
		before, after, text string
		want                bool
	}{
		{"short text in the box", idle, strings.Replace(idle, ">            ", "> run tests  ", 1), "run tests", true},
		{"nothing changed", idle, idle, "run the tests and fix what fails", false},
		{"a dialog ate it", idle + "Trust this folder?\n❯ 1. Yes\n", idle + "Trust this folder?\n❯ 1. Yes\n", "run the tests", false},
		{"Claude Code's placeholder", "❯ \n", "❯ [Pasted text #1 +14 lines]\n", strings.Repeat("line\n", 15), true},
		{"Codex's placeholder", "› \n", "› [Pasted Content 2899 chars]\n", strings.Repeat("x", 2899), true},
		{"a second placeholder beside an old one", "❯ [Pasted text #1 +3 lines]\n", "❯ [Pasted text #1 +3 lines][Pasted text #2 +9 lines]\n", strings.Repeat("y\n", 10), true},
		{"an old placeholder alone proves nothing", "❯ [Pasted text #1 +3 lines]\n", "❯ [Pasted text #1 +3 lines]\n", strings.Repeat("y\n", 10), false},
		{"wrapped across the box's lines", "│ >                    │\n",
			"│ > please run every one │\n│   of the tests and say │\n│   which ones fail      │\n", "please run every one of the tests and say which ones fail", true},
		{"the same words were already on screen", "● please run the tests\n❯ \n", "● please run the tests\n❯ \n", "please run the tests", false},
		{"the same message sent again", "● please run the tests\n❯ \n", "● please run the tests\n❯ please run the tests\n", "please run the tests", true},
		{"wide characters", "> \n", "> 請執行所有測試並回報結果\n", "請執行所有測試並回報結果", true},
		{"only the end still fits a scrolling box", "> \n", "  …more lines above…\n  and finish with the word FINISHED-cc\n", "Count from 1 to 30.\nThen say why.\nand finish with the word FINISHED-cc", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := pasteShown(tc.before, tc.after, tc.text); got != tc.want {
				t.Errorf("pasteShown = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestPasteNeedles(t *testing.T) {
	if got := pasteNeedles("  \n\t "); got != nil {
		t.Errorf("blank text has needles: %q", got)
	}
	if got := pasteNeedles("hi  there"); len(got) != 1 || got[0] != "hithere" {
		t.Errorf("short text: %q", got)
	}
	got := pasteNeedles("alpha beta gamma delta epsilon zeta eta theta")
	if len(got) != 3 || got[0] != "zetaetatheta" || got[1] != "alphabetagam" {
		t.Errorf("long text: %q", got)
	}
	for _, n := range got {
		if len([]rune(n)) != pasteNeedle {
			t.Errorf("needle %q is not %d characters", n, pasteNeedle)
		}
	}
}

func TestToldBeforeAndBrief(t *testing.T) {
	if toldBefore(evs(core.EvCreated, core.EvSent)) { // an ordinary send
		t.Error("a plain send counted as a tell")
	}
	told := evs(core.EvCreated, core.EvSent)
	told[1].Text = "tell+brief"
	if !toldBefore(told) {
		t.Error("an earlier tell was not seen")
	}
	brief := tellBrief("worker/lint")
	for _, want := range []string{`"worker/lint"`, "DONE", "BLOCKED", "QUESTION"} {
		if !strings.Contains(brief, want) {
			t.Errorf("the brief does not mention %s", want)
		}
	}
	if !strings.HasSuffix(brief, "\n\n") || strings.Count(strings.TrimSpace(brief), "\n") != 0 {
		t.Errorf("the brief is one paragraph followed by a blank line: %q", brief)
	}
}

func TestTurnInProgress(t *testing.T) {
	dir := t.TempDir()
	j, err := journal.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	const (
		sent, start, end, blocked = core.EvSent, core.EvTurnStart, core.EvTurnEnd, core.EvTurnBlocked
	)
	// With no output history there is only the CLI's word to go by.
	for _, tc := range []struct {
		name   string
		events []core.Event
		want   bool
	}{
		{"nothing", evs(core.EvCreated), false},
		{"started", evs(sent, start), true},
		{"ended", evs(sent, start, end), false},
		{"interrupted by the driver", evs(sent, start, sent), false},
		{"blocked is its own refusal", evs(sent, start, blocked), false},
		{"resumed", evs(sent, start, blocked, start), true},
	} {
		if got := turnInProgress(tc.events, j); got != tc.want {
			t.Errorf("%s: turnInProgress = %v", tc.name, got)
		}
	}
	// A terminal that has printed nothing for a while is not mid-turn,
	// whatever was last reported: an interrupted turn ends without a word.
	raw := j.RawPath()
	if err := writeFileAt(raw, "output", time.Now().Add(-2*busyQuiet)); err != nil {
		t.Fatal(err)
	}
	if turnInProgress(evs(sent, start), j) {
		t.Error("a long-quiet terminal counted as mid-turn")
	}
	if err := writeFileAt(raw, "output", time.Now()); err != nil {
		t.Fatal(err)
	}
	if !turnInProgress(evs(sent, start), j) {
		t.Error("a terminal still printing did not count as mid-turn")
	}
}

func writeFileAt(path, body string, mod time.Time) error {
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		return err
	}
	return os.Chtimes(path, mod, mod)
}
