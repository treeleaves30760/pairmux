package screen

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/core"
)

func TestParse(t *testing.T) {
	cases := []struct {
		in   string
		want Frame
	}{
		{"", Frame{}},
		{"a\nb\n", Frame{"a", "b"}},
		{"a  \n\n  \n", Frame{"a", "", ""}},
		{"x\r\ny" + core.SentinelBoundary + "\n", Frame{"x", "y"}},
		{"tab\t\n", Frame{"tab"}},
	}
	for _, c := range cases {
		if got := Parse(c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("Parse(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestParseRows(t *testing.T) {
	good := []struct {
		spec string
		n    int
		want []int // selected rows, 1-based
	}{
		{"1", 5, []int{1}},
		{"-1", 5, []int{5}},
		{"1..2,-1", 5, []int{1, 2, 5}},
		{"-3..-1", 5, []int{3, 4, 5}},
		{"3..-1", 5, []int{3, 4, 5}},
		{"2..9", 4, []int{2, 3, 4}},
		{"-9..1", 4, []int{1}},
		{"4..2", 5, nil}, // wrong way round selects nothing
		{" 1 , 2 ", 3, []int{1, 2}},
		{"-1", 0, nil},
	}
	for _, g := range good {
		spec, err := ParseRows(g.spec)
		if err != nil {
			t.Fatalf("ParseRows(%q): %v", g.spec, err)
		}
		var got []int
		for i, on := range spec.Resolve(g.n) {
			if on {
				got = append(got, i+1)
			}
		}
		if !reflect.DeepEqual(got, g.want) {
			t.Errorf("%q on %d rows = %v, want %v", g.spec, g.n, got, g.want)
		}
	}
	for _, bad := range []string{"", "0", "a", "1..", "..2", "1..0", ",", "1.5"} {
		if _, err := ParseRows(bad); err == nil {
			t.Errorf("ParseRows(%q) accepted", bad)
		}
	}
}

func TestMaskAndHash(t *testing.T) {
	a := Frame{"title", "body", "⠋ working 12s"}
	b := Frame{"title", "body", "⠙ working 13s"}
	if Hash(a) == Hash(b) {
		t.Fatal("different frames hash equal")
	}
	if Hash(a) != Hash(append(Frame{}, a...)) {
		t.Fatal("equal frames hash differently")
	}
	// A height change is a change even when the extra rows are blank.
	if Hash(Frame{"x"}) == Hash(Frame{"x", ""}) {
		t.Fatal("height not part of the hash")
	}

	rows, _ := ParseRows("-1")
	m := Mask{Rows: rows}
	if Hash(m.Apply(a)) != Hash(m.Apply(b)) {
		t.Fatal("masked last row still differs")
	}
	if a[2] != "⠋ working 12s" {
		t.Fatal("Apply modified its input")
	}
	// The pattern route: delete digits and spinner glyphs, keep the words.
	p := Mask{Pattern: regexp.MustCompile(`[0-9]+|[⠋⠙]`)}
	if got := p.Apply(a)[2]; got != " working s" {
		t.Fatalf("pattern mask = %q", got)
	}
	if Hash(p.Apply(a)) != Hash(p.Apply(b)) {
		t.Fatal("pattern-masked frames differ")
	}
	// ...but a real change elsewhere still shows.
	c := Frame{"title", "BODY", "⠙ working 13s"}
	if Hash(p.Apply(a)) == Hash(p.Apply(c)) {
		t.Fatal("mask hid a real change")
	}
	if !(Mask{}).Empty() || m.Empty() {
		t.Fatal("Empty wrong")
	}
}

// fakeClock steps time by hand.
type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time                             { return c.t }
func (c *fakeClock) advance(d time.Duration)                    { c.t = c.t.Add(d) }
func newClock() *fakeClock                                      { return &fakeClock{t: time.Unix(1_700_000_000, 0)} }
func observe(tr *Tracker, c *fakeClock, h uint64) time.Duration { return tr.Observe(h, c.now()) }

func TestTrackerFakeClock(t *testing.T) {
	c := newClock()
	var tr Tracker
	// The first sample starts the clock even for a screen that never moves.
	if got := observe(&tr, c, 1); got != 0 {
		t.Fatalf("first sample = %v", got)
	}
	c.advance(300 * time.Millisecond)
	if got := observe(&tr, c, 1); got != 300*time.Millisecond {
		t.Fatalf("unchanged = %v", got)
	}
	// Identical redraws are just more samples of the same frame.
	for i := 0; i < 5; i++ {
		c.advance(300 * time.Millisecond)
		observe(&tr, c, 1)
	}
	if got := observe(&tr, c, 1); got != 1800*time.Millisecond {
		t.Fatalf("after redraws = %v", got)
	}
	// A change resets.
	c.advance(300 * time.Millisecond)
	if got := observe(&tr, c, 2); got != 0 {
		t.Fatalf("after change = %v", got)
	}
	since := tr.Since()
	c.advance(time.Second)
	if got := observe(&tr, c, 2); got != time.Second || !tr.Since().Equal(since) {
		t.Fatalf("after settle = %v since %v", got, tr.Since())
	}
	// A spinner never settles: every sample differs.
	var sp Tracker
	for i := 0; i < 50; i++ {
		c.advance(250 * time.Millisecond)
		if got := observe(&sp, c, uint64(i%4)); got != 0 {
			t.Fatalf("spinner sample %d stable for %v", i, got)
		}
	}
	if sp.Changes != 49 || sp.Samples != 50 {
		t.Fatalf("counts %d/%d", sp.Changes, sp.Samples)
	}
}

func TestSampleIntervalAndJitter(t *testing.T) {
	for _, c := range []struct{ d, want time.Duration }{
		{100 * time.Millisecond, 200 * time.Millisecond},
		{1500 * time.Millisecond, 300 * time.Millisecond},
		{10 * time.Second, 500 * time.Millisecond},
	} {
		if got := SampleInterval(c.d); got != c.want {
			t.Errorf("SampleInterval(%v) = %v, want %v", c.d, got, c.want)
		}
	}
	r := rand.New(rand.NewSource(1))
	seen := map[time.Duration]bool{}
	for i := 0; i < 200; i++ {
		j := Jitter(500*time.Millisecond, r)
		if j < 400*time.Millisecond || j > 600*time.Millisecond {
			t.Fatalf("jitter %v out of ±20%%", j)
		}
		seen[j] = true
	}
	if len(seen) < 50 {
		t.Fatalf("jitter barely varies: %d distinct values", len(seen))
	}
	if Jitter(time.Second, nil) != time.Second {
		t.Fatal("nil rand must not jitter")
	}
}

func lines(n int, f func(i int) string) Frame {
	out := make(Frame, n)
	for i := range out {
		out[i] = f(i)
	}
	return out
}

func TestCompareInPlace(t *testing.T) {
	old := lines(10, func(i int) string { return fmt.Sprintf("row %d", i) })
	nw := append(Frame{}, old...)
	nw[3] = "changed"
	nw[9] = ""
	d := Compare(old, nw)
	if d.Full || d.Shift != 0 {
		t.Fatalf("unexpected %+v", d)
	}
	ch, un := d.Counts()
	if ch != 2 || un != 8 {
		t.Fatalf("counts %d/%d", ch, un)
	}
	if d.Summary() != "2 rows changed, 8 unchanged" {
		t.Fatalf("summary %q", d.Summary())
	}
	if s := Compare(old, old).Summary(); s != "no change (10 rows unchanged)" {
		t.Fatalf("no-change summary %q", s)
	}
}

func TestCompareScrollUp(t *testing.T) {
	// A log 10 rows high that scrolled up 3: rows 1-7 are old rows 4-10 and
	// rows 8-10 are new.
	old := lines(10, func(i int) string { return fmt.Sprintf("log line %d", i) })
	nw := lines(10, func(i int) string { return fmt.Sprintf("log line %d", i+3) })
	d := Compare(old, nw)
	if d.Full || d.Shift != 3 {
		t.Fatalf("want scroll 3, got %+v", d)
	}
	ch, un := d.Counts()
	if ch != 3 || un != 7 {
		t.Fatalf("counts %d/%d", ch, un)
	}
	if want := "scrolled up 3 (rows 1-7 = previous rows 4-10), 3 rows changed, 7 unchanged"; d.Summary() != want {
		t.Fatalf("summary\n got %q\nwant %q", d.Summary(), want)
	}
}

func TestCompareRegionScrollUnderFixedChrome(t *testing.T) {
	// A TUI: a header row, a scrolling transcript, a footer box. The transcript
	// moved up 2; header and footer did not move.
	mk := func(off int) Frame {
		f := Frame{"╭ agent ─────╮"}
		for i := 0; i < 8; i++ {
			f = append(f, fmt.Sprintf("│ message %d", i+off))
		}
		return append(f, "│ > input", "╰─────────────╯")
	}
	old, nw := mk(0), mk(2)
	d := Compare(old, nw)
	if d.Full || d.Shift != 2 {
		t.Fatalf("want region scroll 2, got %+v", d)
	}
	want := []RowKind{Same, Shifted, Shifted, Shifted, Shifted, Shifted, Shifted, Changed, Changed, Same, Same}
	if !reflect.DeepEqual(d.Kinds, want) {
		t.Fatalf("kinds %v, want %v", d.Kinds, want)
	}
	if got := d.ShiftedRanges(); !reflect.DeepEqual(got, [][2]int{{2, 7}}) {
		t.Fatalf("ranges %v", got)
	}
}

func TestCompareScrollDown(t *testing.T) {
	old := lines(8, func(i int) string { return fmt.Sprintf("item %d", i+5) })
	nw := lines(8, func(i int) string { return fmt.Sprintf("item %d", i+3) })
	d := Compare(old, nw)
	if d.Shift != -2 {
		t.Fatalf("want scroll down 2, got %+v", d)
	}
	if !strings.HasPrefix(d.Summary(), "scrolled down 2 (rows 3-8 = previous rows 1-6)") {
		t.Fatalf("summary %q", d.Summary())
	}
}

func TestCompareNoFalseScrollOnSingleCoincidence(t *testing.T) {
	// One repeated separator is not a scroll.
	old := Frame{"a", "----", "b", "c"}
	nw := Frame{"----", "x", "b", "c"}
	d := Compare(old, nw)
	if d.Shift != 0 {
		t.Fatalf("one coincidental row reported as scroll: %+v", d)
	}
}

func TestCompareFallbacks(t *testing.T) {
	old := lines(6, func(i int) string { return fmt.Sprintf("r%d", i) })
	if d := Compare(old, old[:5]); !d.Full || !strings.Contains(d.Reason, "size changed") {
		t.Fatalf("resize: %+v", d)
	}
	if d := Compare(old, make(Frame, 6)); !d.Full || d.Reason != "screen was cleared" {
		t.Fatalf("clear: %+v", d)
	}
	other := lines(6, func(i int) string { return fmt.Sprintf("other %d", i) })
	if d := Compare(old, other); !d.Full || !strings.Contains(d.Reason, "6 of 6 rows changed") {
		t.Fatalf("redraw: %+v", d)
	}
	// Blank before, blank after is no change, not a "clear".
	if d := Compare(make(Frame, 3), make(Frame, 3)); d.Full {
		t.Fatalf("blank/blank: %+v", d)
	}
}

func TestRender(t *testing.T) {
	f := Frame{"one", "", "three"}
	for i := 0; i < 8; i++ {
		f = append(f, "")
	}
	var b strings.Builder
	RenderFull(&b, f)
	want := " 1|one\n 2|\n 3|three\n(rows 4-11 blank)\n"
	if b.String() != want {
		t.Fatalf("full\n got %q\nwant %q", b.String(), want)
	}
	b.Reset()
	RenderFull(&b, Frame{"a", ""})
	if b.String() != "1|a\n(row 2 blank)\n" {
		t.Fatalf("one blank: %q", b.String())
	}
}

func TestStoreRoundTripPermissionsAndStale(t *testing.T) {
	dir := t.TempDir()
	c := newClock()
	s := Store{Dir: dir, Now: c.now}
	if _, err := s.Load("a", "%1"); err != ErrNoBaseline {
		t.Fatalf("empty store: %v", err)
	}
	f := Frame{"x", "y"}
	if err := s.Save("a", "%1", f); err != nil {
		t.Fatal(err)
	}
	b, err := s.Load("a", "%1")
	if err != nil || !reflect.DeepEqual(Frame(b.Rows), f) {
		t.Fatalf("load: %v %+v", err, b)
	}
	// Callers are isolated: one agent's peek never eats another's diff.
	if _, err := s.Load("b", "%1"); err != ErrNoBaseline {
		t.Fatalf("other caller: %v", err)
	}
	if runtime.GOOS != "windows" {
		fi, _ := os.Stat(s.path("a"))
		if fi.Mode().Perm() != 0o600 {
			t.Fatalf("file mode %v", fi.Mode().Perm())
		}
		di, _ := os.Stat(filepath.Join(dir, BaselineDir))
		if di.Mode().Perm() != 0o700 {
			t.Fatalf("dir mode %v", di.Mode().Perm())
		}
	}
	// A new pane under the same name is not the screen the caller saw.
	if _, err := s.Load("a", "%2"); err != ErrStale {
		t.Fatalf("other pane: %v", err)
	}
	c.advance(BaselineTTL + time.Second)
	if _, err := s.Load("a", "%1"); err != ErrStale {
		t.Fatalf("expired: %v", err)
	}
	if err := RemoveBaselines(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Load("a", "%1"); err != ErrNoBaseline {
		t.Fatalf("after remove: %v", err)
	}
}

func TestStoreCorruption(t *testing.T) {
	dir := t.TempDir()
	s := Store{Dir: dir}
	if err := s.Save("a", "%1", Frame{"x"}); err != nil {
		t.Fatal(err)
	}
	for _, junk := range []string{"", "{", `{"v":99,"caller":"a","pane":"%1","rows":[]}`, `{"v":1,"caller":"someone else","pane":"%1","rows":[]}`, "\x00\x01"} {
		if err := os.WriteFile(s.path("a"), []byte(junk), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Load("a", "%1"); err != ErrCorrupt {
			t.Fatalf("junk %q: %v", junk, err)
		}
	}
	// Saving over a corrupt baseline repairs it.
	if err := s.Save("a", "%1", Frame{"y"}); err != nil {
		t.Fatal(err)
	}
	if b, err := s.Load("a", "%1"); err != nil || b.Rows[0] != "y" {
		t.Fatalf("repair: %v %+v", err, b)
	}
}

func TestStoreBounds(t *testing.T) {
	dir := t.TempDir()
	c := newClock()
	s := Store{Dir: dir, Now: c.now}
	// Too large: not kept, and the old baseline goes too.
	if err := s.Save("a", "%1", Frame{"small"}); err != nil {
		t.Fatal(err)
	}
	big := Frame{strings.Repeat("x", MaxBaselineBytes)}
	if err := s.Save("a", "%1", big); err != ErrTooLarge {
		t.Fatalf("big: %v", err)
	}
	if _, err := s.Load("a", "%1"); err != ErrNoBaseline {
		t.Fatalf("old baseline survived an oversized save: %v", err)
	}
	// Count: the least recently written callers are evicted.
	for i := 0; i < MaxBaselines+5; i++ {
		if err := s.Save(fmt.Sprintf("caller-%d", i), "%1", Frame{"x"}); err != nil {
			t.Fatal(err)
		}
		// mtimes need to differ for "least recent" to mean anything.
		old := time.Now().Add(-time.Duration(MaxBaselines+5-i) * time.Minute)
		_ = os.Chtimes(s.path(fmt.Sprintf("caller-%d", i)), old, old)
	}
	s.evict()
	entries, _ := os.ReadDir(filepath.Join(dir, BaselineDir))
	if len(entries) != MaxBaselines {
		t.Fatalf("%d baselines kept, want %d", len(entries), MaxBaselines)
	}
	if _, err := s.Load("caller-0", "%1"); err != ErrNoBaseline {
		t.Fatalf("oldest not evicted: %v", err)
	}
	if _, err := s.Load(fmt.Sprintf("caller-%d", MaxBaselines+4), "%1"); err != nil {
		t.Fatalf("newest evicted: %v", err)
	}
}

func TestStoreConcurrent(t *testing.T) {
	dir := t.TempDir()
	s := Store{Dir: dir}
	if err := s.Save("a", "%1", Frame{"seed"}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 1000)
	for w := 0; w < 8; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				rows := lines(40, func(r int) string { return fmt.Sprintf("writer %d iter %d row %d", w, i, r) })
				if err := s.Save("a", "%1", rows); err != nil && runtime.GOOS != "windows" {
					errs <- err
				}
				b, err := s.Load("a", "%1")
				if err != nil {
					// On Windows a read can lose a race with the replacing rename;
					// a failed load only costs the caller a full screen. Torn
					// content is what must never happen, anywhere.
					if runtime.GOOS != "windows" {
						errs <- fmt.Errorf("load: %w", err)
					}
					continue
				}
				// Never torn: every row of one baseline came from one writer pass.
				if len(b.Rows) == 40 {
					prefix := b.Rows[0][:strings.Index(b.Rows[0], " row ")]
					for _, r := range b.Rows {
						if !strings.HasPrefix(r, prefix+" row ") {
							errs <- fmt.Errorf("torn baseline: %q vs %q", r, prefix)
							break
						}
					}
				}
			}
		}(w)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	// No temporary files left behind.
	entries, _ := os.ReadDir(filepath.Join(dir, BaselineDir))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".tmp-") {
			t.Errorf("leftover %s", e.Name())
		}
	}
}

// TestCompareViSplashIsNotAScroll is the reviewer's vi -u NONE sequence: the
// splash text on rows 18-33 is replaced by "~" filler when typing starts. The
// new "~" rows equal old rows 34-49 ("~") at offset 16, but repeated filler is
// no evidence of motion: nothing scrolled, and the 16 splash rows changed.
func TestCompareViSplashIsNotAScroll(t *testing.T) {
	old := make(Frame, 50)
	nw := make(Frame, 50)
	for i := 1; i < 49; i++ {
		old[i], nw[i] = "~", "~"
	}
	for i := 17; i < 33; i++ {
		old[i] = fmt.Sprintf("~        splash line %d", i)
	}
	nw[0] = "hello from the reviewer"
	d := Compare(old, nw)
	if d.Full || d.Shift != 0 {
		t.Fatalf("false scroll: %+v %q", d, d.Summary())
	}
	if want := "17 rows changed, 33 unchanged"; d.Summary() != want {
		t.Fatalf("summary %q, want %q", d.Summary(), want)
	}
	for i := 17; i < 33; i++ {
		if d.Kinds[i] != Changed {
			t.Fatalf("splash row %d not reported changed", i+1)
		}
	}
}

// TestCompareBoxWithIdenticalSidesIsNotAScroll: a bordered box whose side rows
// are all "│            │". Content inside changes; the identical sides line
// up at many offsets but prove nothing.
func TestCompareBoxWithIdenticalSidesIsNotAScroll(t *testing.T) {
	side := "│                    │"
	mk := func(content map[int]string) Frame {
		f := Frame{"╭────────────────────╮"}
		for i := 1; i < 15; i++ {
			if c, ok := content[i]; ok {
				f = append(f, c)
			} else {
				f = append(f, side)
			}
		}
		return append(f, "╰────────────────────╯")
	}
	old := mk(map[int]string{3: "│ thinking...        │", 4: "│ step one           │", 5: "│ step two           │"})
	nw := mk(map[int]string{10: "│ done               │"})
	d := Compare(old, nw)
	if d.Full || d.Shift != 0 {
		t.Fatalf("false scroll on a box: %+v %q", d, d.Summary())
	}
	if c, _ := d.Counts(); c != 4 {
		t.Fatalf("changed = %d, want 4 (%q)", c, d.Summary())
	}
}

// TestCompareRepeatedNewRowsAreNoEvidence: text that appears twice on the
// new screen cannot say where it came from.
func TestCompareRepeatedNewRowsAreNoEvidence(t *testing.T) {
	old := Frame{"a", "b", "x", "y"}
	nw := Frame{"x", "y", "x", "y"}
	if d := Compare(old, nw); d.Shift != 0 {
		t.Fatalf("repeated rows reported as scroll: %+v", d)
	}
}

// TestCompareInvariants checks, over random screens built from a small
// alphabet (so repeats and coincidences are common), that every claim a Diff
// makes is true: Same rows equal their old row, Shifted rows equal old row
// i+Shift, and a reported scroll leaves strictly fewer rows Changed than the
// in-place comparison would (ties report in place).
func TestCompareInvariants(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	words := []string{"", "~", "│    │", "alpha", "beta", "gamma", "delta", "eps"}
	for iter := 0; iter < 5000; iter++ {
		n := 3 + r.Intn(12)
		old := make(Frame, n)
		for i := range old {
			old[i] = words[r.Intn(len(words))]
			if r.Intn(3) == 0 {
				old[i] = fmt.Sprintf("line %d", r.Intn(30))
			}
		}
		nw := make(Frame, n)
		k := r.Intn(5) - 2
		for i := range nw {
			if j := i + k; j >= 0 && j < n && r.Intn(4) != 0 {
				nw[i] = old[j]
			} else {
				nw[i] = words[r.Intn(len(words))]
			}
		}
		d := Compare(old, nw)
		if d.Full {
			continue
		}
		inPlaceChanged := 0
		for i := range nw {
			if nw[i] != old[i] {
				inPlaceChanged++
			}
			switch d.Kinds[i] {
			case Same:
				if nw[i] != old[i] {
					t.Fatalf("Same row %d differs: %q vs %q", i, old, nw)
				}
			case Shifted:
				if j := i + d.Shift; d.Shift == 0 || j < 0 || j >= n || nw[i] != old[j] {
					t.Fatalf("Shifted row %d false: %q vs %q (%+v)", i, old, nw, d)
				}
			}
		}
		if c, _ := d.Counts(); d.Shift != 0 && c >= inPlaceChanged {
			t.Fatalf("scroll not better than in place: %q vs %q (%+v)", old, nw, d)
		}
	}
}
