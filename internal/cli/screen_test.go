package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/approval"
	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/journal"
	"github.com/treeleaves30760/pairmux/internal/mux"
	"github.com/treeleaves30760/pairmux/internal/screen"
	"github.com/treeleaves30760/pairmux/internal/state"
)

func TestWaitStableUsageErrors(t *testing.T) {
	for _, args := range [][]string{
		{"t", "--stable", "0"},
		{"t", "--stable", "soon"},
		{"t", "--stable"},
		{"t", "--stable", "500", "--ignore-rows", "0"},
		{"t", "--stable", "500", "--ignore-rows", "a..b"},
		{"t", "--ignore-rows", "-1"}, // a mask without --stable would do nothing
		{"t", "--ignore", "[0-9]+"},
	} {
		var buf bytes.Buffer
		c := newTestCtx(&buf, true)
		if rc := c.cmdWait(args); rc != 2 {
			t.Errorf("%v: rc = %d, want 2 (usage); output %s", args, rc, buf.String())
		}
	}
	var buf bytes.Buffer
	c := newTestCtx(&buf, true)
	if rc := c.cmdWait([]string{"t", "--stable", "500", "--ignore", "("}); rc != 1 || !strings.Contains(buf.String(), "bad --ignore") {
		t.Errorf("bad --ignore RE: rc = %d, output %s", rc, buf.String())
	}
}

func TestStableRetryFlags(t *testing.T) {
	if got := stableRetryFlags(map[string]bool{"idle": true}, "", "", ""); got != nil {
		t.Fatalf("not armed: %v", got)
	}
	seen := map[string]bool{"stable": true, "ignore-rows": true, "ignore": true}
	got := stableRetryFlags(seen, "1500", "-1", "[0-9]+ s")
	want := []string{"--stable", "1500", "--ignore-rows", "-1", "--ignore", "'[0-9]+ s'"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	// Reproduced into the same runnable hint as every other condition.
	hint := waitRetryHint([]string{"a", "b"}, append(retryFlags(map[string]bool{"stable": true}, "", "", false, false, false, false),
		stableRetryFlags(map[string]bool{"stable": true}, "800", "", "")...), 6*time.Second)
	if hint != "pairmux wait a,b --stable 800 --timeout 6s" {
		t.Fatalf("hint %q", hint)
	}
}

func TestWaitSleepFollowsDueSamples(t *testing.T) {
	now := time.Unix(1000, 0)
	plain := &waitTarget{}
	if got := waitSleep([]*waitTarget{plain}, now); got != waitPoll {
		t.Fatalf("no --stable: %v", got)
	}
	soon := &waitTarget{stable: &stableState{next: now.Add(70 * time.Millisecond)}}
	if got := waitSleep([]*waitTarget{plain, soon}, now); got != 70*time.Millisecond {
		t.Fatalf("due sample: %v", got)
	}
	overdue := &waitTarget{stable: &stableState{next: now.Add(-time.Second)}}
	if got := waitSleep([]*waitTarget{overdue}, now); got != 10*time.Millisecond {
		t.Fatalf("overdue sample must not spin: %v", got)
	}
}

func TestPeekCaller(t *testing.T) {
	t.Setenv(PeekAsEnv, "")
	t.Setenv(ScopeEnv, "")
	if got := peekCaller(""); got != "default" {
		t.Fatalf("bare: %q", got)
	}
	t.Setenv(ScopeEnv, "pmx-child-abc")
	if got := peekCaller(""); got != "scope:pmx-child-abc" {
		t.Fatalf("scoped: %q", got)
	}
	t.Setenv(PeekAsEnv, "mcp-1-2")
	if got := peekCaller(""); got != "mcp-1-2" {
		t.Fatalf("env: %q", got)
	}
	if got := peekCaller("reviewer"); got != "reviewer" {
		t.Fatalf("flag: %q", got)
	}
	t.Setenv(PeekAsEnv, "bad\x07id")
	if got := peekCaller(""); got != "scope:pmx-child-abc" {
		t.Fatalf("unprintable env id must be ignored: %q", got)
	}
}

func TestPeekDiffFlagErrors(t *testing.T) {
	for _, args := range [][]string{
		{"t", "--as", "x"},
		{"t", "--diff", "--tail", "5"},
	} {
		var buf bytes.Buffer
		c := newTestCtx(&buf, true)
		if rc := c.cmdPeek(args); rc != 2 {
			t.Errorf("%v: rc = %d, want 2; output %s", args, rc, buf.String())
		}
	}
}

// TestPeekDiffRender drives the render-and-record half of peek --diff with
// captured text, the way the multiplexer hands it over.
func TestPeekDiffRender(t *testing.T) {
	var buf bytes.Buffer
	c := newTestCtx(&buf, true)
	term := &state.Terminal{Name: "t", PaneID: "%1", Dir: t.TempDir()}
	screen1 := "header\nbody one\n\nfooter\n"
	out := c.peekDiff(term, screen1, "a")
	if want := "full screen, 4 rows (caller \"a\"): first --diff look; the next --diff shows only changes\n1|header\n2|body one\n3|\n4|footer"; out != want {
		t.Fatalf("first look\n got %q\nwant %q", out, want)
	}
	out = c.peekDiff(term, "header\nbody one\nbody two\nfooter\n", "a")
	if !strings.HasPrefix(out, `changes since caller "a" looked `) || !strings.HasSuffix(out, "4 rows: 1 row changed, 3 unchanged\n3|body two") {
		t.Fatalf("second look: %q", out)
	}
	// Caller b never looked: it gets the full screen, and a's baseline is untouched.
	if out = c.peekDiff(term, "header\nbody one\nbody two\nfooter\n", "b"); !strings.HasPrefix(out, "full screen") {
		t.Fatalf("other caller: %q", out)
	}
	if out = c.peekDiff(term, "header\nbody one\nbody two\nfooter\n", "a"); !strings.HasSuffix(out, "no change (4 rows unchanged)") {
		t.Fatalf("unchanged: %q", out)
	}
	// Resize, clear, and a new pane under the same name all fall back to full.
	if out = c.peekDiff(term, "header\nfooter\n", "a"); !strings.Contains(out, "screen size changed (2 rows, was 4)") {
		t.Fatalf("resize: %q", out)
	}
	if out = c.peekDiff(term, "\n\n", "a"); !strings.Contains(out, "screen was cleared") || !strings.Contains(out, "(rows 1-2 blank)") {
		t.Fatalf("clear: %q", out)
	}
	term2 := *term
	term2.PaneID = "%9"
	if out = c.peekDiff(&term2, "x\n", "a"); !strings.Contains(out, "earlier terminal of this name") {
		t.Fatalf("new pane: %q", out)
	}
}

func TestShortDuration(t *testing.T) {
	for d, want := range map[time.Duration]string{
		30 * time.Minute:        "30m",
		2 * time.Hour:           "2h",
		3100 * time.Millisecond: "3.1s",
		0:                       "0s",
	} {
		if got := shortDuration(d); got != want {
			t.Errorf("%v: %q, want %q", d, got, want)
		}
	}
}

// TestStableConfirmsLivenessBeforeReturning: a pane whose program has exited
// keeps a perfectly still screen, and a multiplexer that keeps dead panes still
// captures it. --stable must report the death, not a settled screen.
func TestStableConfirmsLivenessBeforeReturning(t *testing.T) {
	for _, dead := range []bool{false, true} {
		var buf bytes.Buffer
		f := &fakeBuiltin{panes: []mux.PaneInfo{{PaneID: "%1", Window: "t", Name: "t", Dead: dead}}}
		c := &Ctx{Mux: f, JSON: true, StateDir: t.TempDir(), Stdout: &buf}
		j, err := journal.Open(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		tg := &waitTarget{name: "t", term: &state.Terminal{Name: "t", PaneID: "%1"}, j: j, stable: &stableState{}}
		spec := &stableSpec{window: 500 * time.Millisecond}
		now := time.Unix(1000, 0)
		if _, done, _, failed := c.pollStable(tg, spec, now); done || failed {
			t.Fatalf("dead=%v: first sample ended the wait", dead)
		}
		env, done, _, failed := c.pollStable(tg, spec, now.Add(time.Second))
		want := "stable"
		if dead {
			want = "dead"
		}
		if !done || failed || env.Status != want {
			t.Fatalf("dead=%v: done=%v failed=%v status=%q, want %q", dead, done, failed, env.Status, want)
		}
	}
}

// countingMux counts screen captures.
type countingMux struct {
	fakeBuiltin
	captures int
}

func (f *countingMux) CapturePane(string, int) (string, error) { f.captures++; return "x\n", nil }

func TestPeekDiffNoLogUsesLiveScreen(t *testing.T) {
	var buf bytes.Buffer
	c := builtinCtx(t, &buf, "t")
	c.Mux = &countingMux{fakeBuiltin: *c.Mux.(*fakeBuiltin)}
	j, err := journal.Open(c.terminalDir("t"))
	if err != nil {
		t.Fatal(err)
	}
	if err := j.WriteMeta(core.Meta{Name: "t", PaneID: "%0", Socket: c.Mux.SocketName(), NoLog: true}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		buf.Reset()
		if rc := c.cmdPeek([]string{"t", "--diff", "--as", "agent"}); rc != 0 {
			t.Fatal(buf.String())
		}
		e := decode(t, &buf)
		if strings.TrimSpace(e.Output) != "x" || strings.Contains(strings.Join(e.Next, " "), "--diff") {
			t.Errorf("want a normal live screen: %s", buf.String())
		}
		if _, err := os.Stat(filepath.Join(j.Dir, screen.BaselineDir)); !os.IsNotExist(err) {
			t.Fatalf("no-log peek created a baseline directory: %v", err)
		}
	}
}

// TestStableHeldDuringApproval: --stable does not sample (and so cannot fire)
// while a command is pending approval on the terminal or while the wait is
// following an approved run; it samples again, from a fresh clock, after.
func TestStableHeldDuringApproval(t *testing.T) {
	dir := t.TempDir()
	f := &countingMux{fakeBuiltin: fakeBuiltin{panes: []mux.PaneInfo{{PaneID: "%1", Window: "t", Name: "t"}}}}
	c := &Ctx{Mux: f, JSON: true, StateDir: t.TempDir(), Stdout: &bytes.Buffer{}}
	j, err := journal.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	tg := &waitTarget{name: "t", term: &state.Terminal{Name: "t", PaneID: "%1", Dir: dir}, j: j, stable: &stableState{}}
	spec := waitPollSpec{stable: &stableSpec{window: time.Millisecond}, idleFor: time.Hour}

	if err := approval.Save(dir, &approval.Request{ID: "r1", Kind: "run", Command: "echo approve-me", Action: "ask"}); err != nil {
		t.Fatal(err)
	}
	tg.stable.tracker.Observe(1, time.Unix(0, 0)) // a clock that would long since have fired
	if _, done, _, failed := c.pollWaitTarget(tg, spec); done || failed || f.captures != 0 {
		t.Fatalf("pending approval: done=%v failed=%v captures=%d", done, failed, f.captures)
	}
	if tg.stable.tracker.Samples != 0 {
		t.Fatal("the stability clock was not restarted by the hold")
	}
	if err := approval.Clear(dir); err != nil {
		t.Fatal(err)
	}
	tg.approved = "approved by a person"
	if _, done, _, _ := c.pollWaitTarget(tg, spec); done || f.captures != 0 {
		t.Fatalf("following an approved run: done=%v captures=%d", done, f.captures)
	}
	tg.approved = ""
	if _, done, _, _ := c.pollWaitTarget(tg, spec); done || f.captures != 1 {
		t.Fatalf("after the hold: done=%v captures=%d, want one sample", done, f.captures)
	}
}

// TestWaitRetryHintAllConditions: the retry of a timed-out wait reproduces
// every condition flag, --stable's and the handoff's together.
func TestWaitRetryHintAllConditions(t *testing.T) {
	seen := map[string]bool{"idle": true, "pattern": true, "stable": true, "ignore-rows": true, "ignore": true}
	flags := append(retryFlags(seen, "900", "ready|done", true, true, true, true),
		stableRetryFlags(seen, "1500", "-1", "[0-9]+")...)
	got := waitRetryHint([]string{"a", "b"}, flags, retryTimeout(time.Minute, true))
	want := "pairmux wait a,b --idle 900 --pattern 'ready|done' --done --note --human --notify --stable 1500 --ignore-rows -1 --ignore '[0-9]+' --timeout 5m"
	if got != want {
		t.Fatalf("hint\n got %q\nwant %q", got, want)
	}
}
