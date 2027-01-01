package cli

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/agents"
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
		// A message of a few letters is on any screen already; it counts only
		// at the end of a line that is new, as an input box shows it.
		{"a short answer in the box", idle, strings.Replace(idle, ">            ", "> ok         ", 1), "ok", true},
		{"a short answer after a prompt sign", "› Ask Codex to do anything\n", "› 1\n", "1", true},
		{"two short words", "> \n", ">  go   on\n", "go on", true},
		{"a clock that moved behind a dialog", "Trust this folder?\n❯ 1. Yes\n  Working (0:09)\n", "Trust this folder?\n❯ 1. Yes\n  Working (0:11)\n", "1", false},
		{"a counter that moved behind a dialog", "Allow?\n❯ Yes\n ⚠ 0 warnings\n", "Allow?\n❯ Yes\n ⚠ 1 warning · f2 to view\n", "1", false},
		{"a short word inside a longer new line", "> \n", "● ok, running the tests now\n> \n", "ok", false},
		{"the same short line was there before", "> ok\n> \n", "> ok\n> \n", "ok", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := pasteShown(tc.before, tc.after, tc.text); got != tc.want {
				t.Errorf("pasteShown = %v, want %v", got, tc.want)
			}
		})
	}
}

// The own words of a message are no placeholder: a shell that got
// "(The pasted text is my message…)" after its command would fail on it.
func TestPasteFolded(t *testing.T) {
	for _, tc := range []struct {
		name, before, after, text string
		want                      bool
	}{
		{"folded", "> \n", "> [Pasted text #1 +14 lines]\n", "a long\nbrief", true},
		{"the message quotes one", "$ \n", "$ echo \"[pasted from docs]\"\n", `echo "[pasted from docs]"`, false},
		{"folded, and the message quotes one", "> \n", "> [Pasted text #2 +14 lines]\n", "see [Pasted text #1 +3 lines]\nabove", true},
		{"one was there before", "[Pasted text #1 +3 lines]\n> \n", "[Pasted text #1 +3 lines]\n> hello\n", "hello", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := pasteFolded(tc.before, tc.after, tc.text); got != tc.want {
				t.Errorf("pasteFolded = %v, want %v", got, tc.want)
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
	claude := core.Meta{Agent: agents.Claude}
	native := core.Meta{Agent: agents.Codex, AgentStarts: true}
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
		for _, meta := range []core.Meta{claude, native} {
			if got := turnInProgress(tc.events, j, meta); got != tc.want {
				t.Errorf("%s %s: turnInProgress = %v", meta.Agent, tc.name, got)
			}
		}
	}
	// A terminal that has printed nothing for a while is not mid-turn,
	// whatever was last reported: an interrupted turn ends without a word.
	raw := j.RawPath()
	if err := writeFileAt(raw, "output", time.Now().Add(-2*busyQuiet)); err != nil {
		t.Fatal(err)
	}
	// With only notify, Codex is working on the last message it was told
	// until it reports that turn's end.
	told := func(text string, then ...core.EventType) []core.Event {
		out := append(evs(core.EvCreated, end, sent), evs(then...)...)
		out[2].Text = text
		return out
	}
	codex := []struct {
		name   string
		events []core.Event
		tool   string
		quiet  bool
		want   bool
	}{
		{"told, no end yet", told("tell"), agents.Codex, false, true},
		{"told with the brief", told("tell+brief"), agents.Codex, false, true},
		{"answered", told("tell", end), agents.Codex, false, false},
		{"pasted, never submitted", told("tell+unsubmitted"), agents.Codex, false, false},
		{"a key, not a message", told("C-c"), agents.Codex, false, false},
		{"told, and gone quiet", told("tell"), agents.Codex, true, false},
		{"a CLI that reports its starts has not started", told("tell"), agents.Claude, false, false},
		{"no known agent", told("tell"), "", false, false},
	}
	if turnInProgress(evs(sent, start), j, claude) {
		t.Error("a long-quiet terminal counted as mid-turn")
	}
	for _, tc := range codex {
		if tc.quiet {
			if got := turnInProgress(tc.events, j, core.Meta{Agent: tc.tool}); got != tc.want {
				t.Errorf("%s: turnInProgress = %v", tc.name, got)
			}
		}
	}
	if err := writeFileAt(raw, "output", time.Now()); err != nil {
		t.Fatal(err)
	}
	if !turnInProgress(evs(sent, start), j, claude) {
		t.Error("a terminal still printing did not count as mid-turn")
	}
	if turnInProgress(told("tell"), j, native) {
		t.Error("Codex with native hooks has not reported a start yet")
	}
	for _, tc := range codex {
		if !tc.quiet {
			if got := turnInProgress(tc.events, j, core.Meta{Agent: tc.tool}); got != tc.want {
				t.Errorf("%s: turnInProgress = %v", tc.name, got)
			}
		}
	}
}

func writeFileAt(path, body string, mod time.Time) error {
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		return err
	}
	return os.Chtimes(path, mod, mod)
}
