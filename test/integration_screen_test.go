//go:build integration

package integration

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/tmux"
)

// fakeTUI is a stand-in for another agent's terminal UI: it switches to the
// alternate screen, hides the cursor, and repaints its whole frame every 100ms
// whether or not anything changed — the byte stream never goes quiet. The
// frame is a header (row 1), the last six lines of a transcript file (rows
// 2-7), a status row (row 8: "  ready", or a spinner while the control file
// says busy), a clock row (row 9, ticking only while the control file says
// clock) and a footer (row 10). Each repaint is one write, so a capture never
// sees half a frame. Rows end in a bare LF: the pane's tty is left cooked and
// adds the CR itself.
const fakeTUI = `#!/bin/bash
ctl=$1; transcript=$2
printf '\033[?1049h\033[?25l'
spin='|/-\'
i=0
while :; do
  mode=$(cat "$ctl" 2>/dev/null)
  status="  ready"
  case "$mode" in *busy*) status="${spin:$((i % 4)):1} working";; esac
  clock=""
  case "$mode" in *clock*) clock="tick $i";; esac
  frame=$'\033[H'"+-- fake agent --+"$'\033[K\n'
  n=0
  while IFS= read -r line; do frame+="| $line"$'\033[K\n'; n=$((n+1)); done < <(tail -n 6 "$transcript")
  while [ $n -lt 6 ]; do frame+="|"$'\033[K\n'; n=$((n+1)); done
  frame+="$status"$'\033[K\n'"$clock"$'\033[K\n'"+-- > input --+"$'\033[K'
  printf '%s' "$frame"
  i=$((i+1))
  sleep 0.1
done
`

type tui struct {
	name, ctl, transcript string
}

func (f tui) set(t *testing.T, mode string) {
	t.Helper()
	if err := os.WriteFile(f.ctl, []byte(mode+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (f tui) say(t *testing.T, lines ...string) {
	t.Helper()
	fh, err := os.OpenFile(f.transcript, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer fh.Close()
	for _, l := range lines {
		if _, err := fh.WriteString(l + "\n"); err != nil {
			t.Fatal(err)
		}
	}
}

// startFakeTUI starts the fixture as a program terminal and waits until its
// first frame is on screen and shows want.
func startFakeTUI(t *testing.T, e tenv, name string, transcript ...string) tui {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake TUI fixture is a bash script")
	}
	if !isExec(bashShell) {
		t.Skip("bash not available")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "faketui.sh")
	if err := os.WriteFile(script, []byte(fakeTUI), 0o700); err != nil {
		t.Fatal(err)
	}
	f := tui{name: name, ctl: filepath.Join(dir, "ctl"), transcript: filepath.Join(dir, "transcript")}
	f.set(t, "idle")
	if err := os.WriteFile(f.transcript, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	f.say(t, transcript...)
	if env, code := pmx(t, e, "new", "--name", name, "--cmd", bashShell+" "+script+" "+f.ctl+" "+f.transcript); code != 0 {
		t.Fatalf("new fake tui: %+v", env)
	}
	f.waitScreen(t, e, "fake agent")
	return f
}

func (f tui) waitScreen(t *testing.T, e tenv, want string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		env, _ := pmx(t, e, "peek", f.name, "--screen")
		if strings.Contains(env.Output, want) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("screen of %s never showed %q:\n%s", f.name, want, env.Output)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// TestWaitStableSettlesDespiteRedraws: the fixture repaints forever, so the
// byte-quiescence wait never fires — that is unchanged — while the screen wait
// does, because the repaints are identical.
func TestWaitStableSettlesDespiteRedraws(t *testing.T) {
	e := newEnv(t, bashShell)
	f := startFakeTUI(t, e, "tui", "hello")

	env, _ := pmx(t, e, "wait", f.name, "--idle", "500", "--timeout", "2s")
	if env.Status != "timeout" {
		t.Fatalf("--idle on a repainting screen: status %q, want timeout (idle semantics changed?)", env.Status)
	}

	start := time.Now()
	env, code := pmx(t, e, "wait", f.name, "--stable", "800", "--timeout", "15s")
	if code != 0 || env.Status != "stable" || env.Terminal != f.name {
		t.Fatalf("--stable: code=%d env=%+v", code, env)
	}
	if el := time.Since(start); el < 800*time.Millisecond {
		t.Fatalf("--stable returned after %v, before its own window", el)
	}
	if len(env.Next) == 0 || env.Next[0] != "pairmux peek tui --diff" {
		t.Fatalf("next = %v, want peek --diff first", env.Next)
	}
}

// TestWaitStableSpinnerAndMasks: a spinner is the program saying it is still
// working, so it keeps the screen unstable — unless the caller excludes that
// row (or the spinner text) explicitly. A clock is the opposite case, a row
// that changes while idle, excluded by pattern.
func TestWaitStableSpinnerAndMasks(t *testing.T) {
	e := newEnv(t, bashShell)
	f := startFakeTUI(t, e, "tui", "hello")
	f.set(t, "busy")
	f.waitScreen(t, e, "working")

	env, _ := pmx(t, e, "wait", f.name, "--stable", "800", "--timeout", "3s")
	if env.Status != "timeout" {
		t.Fatalf("spinner on screen: status %q, want timeout", env.Status)
	}
	retry := strings.Join(env.Next, "\n")
	if !strings.Contains(retry, "pairmux wait tui --stable 800 --timeout 6s") {
		t.Fatalf("retry hint does not reproduce --stable: %v", env.Next)
	}

	env, _ = pmx(t, e, "wait", f.name, "--stable", "800", "--ignore-rows", "8", "--timeout", "15s")
	if env.Status != "stable" {
		t.Fatalf("spinner row excluded: status %q, want stable", env.Status)
	}
	env, _ = pmx(t, e, "wait", f.name, "--stable", "800", "--ignore", `^[|/\\-] working$`, "--timeout", "15s")
	if env.Status != "stable" {
		t.Fatalf("spinner text excluded: status %q, want stable", env.Status)
	}

	// Masks are reproduced in the retry hint too.
	env, _ = pmx(t, e, "wait", f.name, "--stable", "800", "--ignore-rows", "-1", "--timeout", "1s")
	if env.Status != "timeout" || !strings.Contains(strings.Join(env.Next, "\n"), "--stable 800 --ignore-rows -1 --timeout 2s") {
		t.Fatalf("masked retry: %+v", env)
	}

	f.set(t, "clock")
	f.waitScreen(t, e, "tick")
	env, _ = pmx(t, e, "wait", f.name, "--stable", "800", "--timeout", "3s")
	if env.Status != "timeout" {
		t.Fatalf("ticking clock: status %q, want timeout", env.Status)
	}
	env, _ = pmx(t, e, "wait", f.name, "--stable", "800", "--ignore", "[0-9]+", "--timeout", "15s")
	if env.Status != "stable" {
		t.Fatalf("clock digits excluded: status %q, want stable", env.Status)
	}
}

// TestWaitStableComposes: --stable is one more condition, first wins, across
// several terminals, alongside --pattern.
func TestWaitStableComposes(t *testing.T) {
	e := newEnv(t, bashShell)
	busy := startFakeTUI(t, e, "busy", "hello")
	busy.set(t, "busy")
	busy.waitScreen(t, e, "working")
	startFakeTUI(t, e, "calm", "hello")

	env, _ := pmx(t, e, "wait", "busy,calm", "--stable", "800", "--timeout", "15s")
	if env.Status != "stable" || env.Terminal != "calm" {
		t.Fatalf("multi-name: %+v, want calm stable", env)
	}

	go func() {
		time.Sleep(700 * time.Millisecond)
		busy.say(t, "the answer is 42")
	}()
	env, _ = pmx(t, e, "wait", "busy", "--stable", "800", "--pattern", "answer is [0-9]+", "--timeout", "15s")
	if env.Status != "pattern-found" {
		t.Fatalf("pattern alongside an unstable screen: %+v", env)
	}

	// A shell terminal settles too.
	if env, code := pmx(t, e, "new", "--name", "sh"); code != 0 {
		t.Fatalf("new sh: %+v", env)
	}
	pmx(t, e, "run", "sh", "echo hi")
	env, _ = pmx(t, e, "wait", "sh", "--stable", "500", "--timeout", "15s")
	if env.Status != "stable" {
		t.Fatalf("shell terminal: %+v", env)
	}

	// Masks without --stable would silently do nothing.
	if env, code := pmx(t, e, "wait", "sh", "--ignore-rows", "1"); code != 2 || env.Error == nil {
		t.Fatalf("--ignore-rows without --stable: code=%d %+v", code, env)
	}
}

// TestPeekDiff: the first look is the full screen; later looks are only the
// rows that changed; a scroll is named as one; callers do not share a
// baseline; baselines are private and go away with kill.
func TestPeekDiff(t *testing.T) {
	e := newEnv(t, bashShell)
	f := startFakeTUI(t, e, "tui", "hello")

	env, code := pmx(t, e, "peek", f.name, "--diff")
	if code != 0 || !strings.HasPrefix(env.Output, "full screen, ") || !strings.Contains(env.Output, "first --diff look") ||
		!strings.Contains(env.Output, "|+-- fake agent --+") {
		t.Fatalf("first look:\n%s", env.Output)
	}
	t.Logf("first look:\n%s", env.Output)

	f.say(t, "line two")
	f.waitScreen(t, e, "line two")
	env, _ = pmx(t, e, "peek", f.name, "--diff")
	if !strings.HasPrefix(env.Output, `changes since caller "default" looked `) ||
		!strings.Contains(env.Output, "1 row changed") || !strings.Contains(env.Output, "|| line two") ||
		strings.Contains(env.Output, "fake agent") || strings.Contains(env.Output, "hello") {
		t.Fatalf("second look should hold only the new row:\n%s", env.Output)
	}
	t.Logf("second look:\n%s", env.Output)

	env, _ = pmx(t, e, "peek", f.name, "--diff")
	if !strings.Contains(env.Output, "no change") {
		t.Fatalf("unchanged look:\n%s", env.Output)
	}

	// Another caller has its own baseline: its first look is full, and it did
	// not consume ours.
	env, _ = pmx(t, e, "peek", f.name, "--diff", "--as", "other")
	if !strings.Contains(env.Output, `full screen, `) || !strings.Contains(env.Output, `caller "other"`) {
		t.Fatalf("second caller:\n%s", env.Output)
	}
	f.say(t, "line three", "line four", "line five", "line six")
	f.waitScreen(t, e, "line six")
	pmx(t, e, "peek", f.name, "--diff") // baseline: hello .. line six
	f.say(t, "line seven", "line eight", "line nine")
	f.waitScreen(t, e, "line nine")
	env, _ = pmx(t, e, "peek", f.name, "--diff")
	if !strings.Contains(env.Output, "scrolled up 3 (rows 2-4 = previous rows 5-7)") ||
		!strings.Contains(env.Output, "3 rows changed") || !strings.Contains(env.Output, "|| line nine") ||
		strings.Contains(env.Output, "line four") {
		t.Fatalf("scroll:\n%s", env.Output)
	}
	t.Logf("after a scroll:\n%s", env.Output)

	// Flag misuse is refused rather than ignored.
	if env, code := pmx(t, e, "peek", f.name, "--as", "x"); code != 2 || env.Error == nil {
		t.Fatalf("--as without --diff: %d %+v", code, env)
	}
	if env, code := pmx(t, e, "peek", f.name, "--diff", "--tail", "5"); code != 2 || env.Error == nil {
		t.Fatalf("--diff with --tail: %d %+v", code, env)
	}

	peekDir := filepath.Join(terminalStatePath(e, f.name), "peek")
	files, _ := filepath.Glob(filepath.Join(peekDir, "*.json"))
	if len(files) != 2 {
		t.Fatalf("%d baselines, want 2 (default, other): %v", len(files), files)
	}
	for _, p := range files {
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		// Owner-only is a Unix mode; Windows has no equivalent permission bits.
		if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
			t.Fatalf("%s: mode %v, want 0600", p, fi.Mode())
		}
	}
	pmx(t, e, "kill", f.name)
	if _, err := os.Stat(peekDir); !os.IsNotExist(err) {
		t.Fatalf("kill left the baselines behind: %v", err)
	}
}

// TestScreenSampleCost measures what one --stable sample costs on this
// backend: one capture of a 10-row frame repainted every 100ms. It reports
// rather than asserts (machines differ), with a generous ceiling to catch a
// regression to something absurd.
func TestScreenSampleCost(t *testing.T) {
	e := newEnv(t, bashShell)
	f := startFakeTUI(t, e, "tui", "hello")
	const n = 100
	var capture func() error
	if builtinIT() {
		restore := withRuntimeRoot(e)
		defer restore()
		c := builtinClient(e)
		pane := builtinPaneID(t, c, f.name)
		capture = func() error { _, err := c.CapturePane(pane, 0); return err }
	} else {
		c := tmux.New(e.socket)
		pane := paneID(t, e, f.name)
		capture = func() error { _, err := c.CapturePane(pane, 0); return err }
	}
	start := time.Now()
	for i := 0; i < n; i++ {
		if err := capture(); err != nil {
			t.Fatalf("capture: %v", err)
		}
	}
	wall := time.Since(start) / n
	t.Logf("backend %s: %v wall per screen sample over %d samples", itBackend, wall, n)
	if wall > 200*time.Millisecond {
		t.Fatalf("a screen sample took %v", wall)
	}
}

// TestPeekDiffViNoFalseScroll is the reviewer's sequence: typing into vi
// replaces its splash text with "~" filler. Rows of identical "~" line up at
// any offset; that must not be reported as a scroll.
func TestPeekDiffViNoFalseScroll(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("vi through PowerShell is not the program this reproduces")
	}
	if _, err := exec.LookPath("vi"); err != nil {
		t.Skip("vi not installed")
	}
	e := newEnv(t, bashShell)
	if env, code := pmx(t, e, "new", "--name", "v", "--cmd", "vi -u NONE -n"); code != 0 {
		t.Fatalf("new vi: %+v", env)
	}
	if env, _ := pmx(t, e, "wait", "v", "--stable", "800", "--timeout", "15s"); env.Status != "stable" {
		t.Fatalf("vi never settled: %+v", env)
	}
	// Escape first: one run on a loaded Linux runner showed the typed text on
	// the screen with its leading "i", so vi was no longer in normal mode when
	// the text arrived. Nothing here had typed into it; the likeliest cause is
	// one of vi's own start-up terminal queries being read as keys, which was
	// not confirmed. Escape puts vi back in normal mode either way, and the
	// diff this test is about is taken after it.
	pmx(t, e, "send", "v", "--key", "Escape")
	if env, _ := pmx(t, e, "wait", "v", "--stable", "800", "--timeout", "15s"); env.Status != "stable" {
		t.Fatalf("vi never settled after Escape: %+v", env)
	}
	pmx(t, e, "peek", "v", "--diff")
	pmx(t, e, "send", "v", "--text", "ihello from the reviewer")
	if env, _ := pmx(t, e, "wait", "v", "--stable", "800", "--timeout", "15s"); env.Status != "stable" {
		t.Fatalf("vi never settled after typing: %+v", env)
	}
	env, _ := pmx(t, e, "peek", "v", "--diff")
	if strings.Contains(env.Output, "scrolled") || !strings.Contains(env.Output, "|hello from the reviewer") {
		t.Fatalf("vi diff:\n%s", env.Output)
	}
	t.Logf("vi diff:\n%s", env.Output)
	pmx(t, e, "send", "v", "--key", "Escape")
	pmx(t, e, "send", "v", "--text", ":q!", "--enter")
}
