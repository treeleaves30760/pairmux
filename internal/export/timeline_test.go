package export

import (
	"fmt"
	"io"
	"os"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/journal"
)

var t0 = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

func at(sec float64) time.Time { return t0.Add(time.Duration(sec * float64(time.Second))) }

func TestTimelineReconstructsBurstAtGapStart(t *testing.T) {
	ec := 0
	evs := []core.Event{
		{TS: at(0), Type: core.EvCreated},
		{TS: at(10), Type: core.EvCmdStart, CmdID: 1, Offset: 100},
		{TS: at(11), Type: core.EvCmdEnd, CmdID: 1, Offset: 300, ExitCode: &ec},
		{TS: at(600), Type: core.EvCmdStart, CmdID: 2, Offset: 400},
		{TS: at(700), Type: core.EvNote, Text: "no offset"},
	}
	tl := BuildTimeline(evs, nil, false, 1000, at(900), time.Time{})
	ms := func(off int64) int64 {
		v, ok := tl.At(off)
		if !ok {
			t.Fatal("no anchors")
		}
		return v - t0.UnixMilli()
	}
	// (0,100]: gap 10 s, spread over the first 2 s.
	if got := ms(50); got != 1000 {
		t.Errorf("At(50) = %d ms, want 1000", got)
	}
	// (100,300]: gap 1 s, spread over all of it.
	if got := ms(200); got != 10500 {
		t.Errorf("At(200) = %d, want 10500", got)
	}
	// (300,400]: gap 589 s; the output goes at its start (11 s to 13 s),
	// not trickled over ten minutes.
	if got := ms(400); got != 13000 {
		t.Errorf("At(400) = %d, want 13000", got)
	}
	if got := ms(350); got != 11000+1000 {
		t.Errorf("At(350) = %d, want 12000", got)
	}
	// (400,1000]: the gap to raw.log's mtime, same rule.
	if got := ms(1000); got != 602000 {
		t.Errorf("At(1000) = %d", got)
	}
	if k := tl.Kind(0, 1000); k != TimingReconstructed {
		t.Errorf("kind %s", k)
	}
}

func TestTimelineTightensUpperBounds(t *testing.T) {
	// A late cmd_end (settled lazily by the next run) must not push earlier
	// bytes later than a later, tighter anchor.
	evs := []core.Event{
		{TS: at(0), Type: core.EvCmdStart, CmdID: 1, Offset: 0},
		{TS: at(500), Type: core.EvCmdEnd, CmdID: 1, Offset: 200},
		{TS: at(100), Type: core.EvSent, Offset: 300},
	}
	tl := BuildTimeline(evs, nil, false, 300, time.Time{}, time.Time{})
	v, _ := tl.At(200)
	if v > at(100).UnixMilli() {
		t.Fatalf("At(200) = %v, beyond the tighter bound at offset 300", time.UnixMilli(v).UTC())
	}
	prev := int64(0)
	for off := int64(0); off <= 300; off += 7 {
		v, _ := tl.At(off)
		if v < prev {
			t.Fatalf("not monotone at %d", off)
		}
		prev = v
	}
}

func TestTimelineUsesRecordedTiming(t *testing.T) {
	recs := []journal.TimingRecord{
		{Offset: 0, UnixMS: at(0).UnixMilli(), Cols: 80, Rows: 24},
		{Offset: 10, UnixMS: at(1).UnixMilli()},
		{Offset: 20, UnixMS: at(5).UnixMilli()},
		{Offset: 20, UnixMS: at(5).UnixMilli(), Cols: 100, Rows: 30},
		{Offset: 30, UnixMS: at(9).UnixMilli()},
	}
	tl := BuildTimeline(nil, recs, false, 40, at(20), time.Time{})
	for off, want := range map[int64]float64{1: 1, 10: 1, 11: 5, 20: 5, 25: 9, 30: 9} {
		if v, _ := tl.At(off); v != at(want).UnixMilli() {
			t.Errorf("At(%d) = %v, want +%vs", off, time.UnixMilli(v).Sub(t0), want)
		}
	}
	if !tl.Exact(25) || tl.Exact(35) {
		t.Error("coverage")
	}
	if k := tl.Kind(0, 30); k != TimingRecorded {
		t.Errorf("kind %s", k)
	}
	if k := tl.Kind(0, 40); k != TimingMixed {
		t.Errorf("kind %s", k)
	}
	if c, r, ok := tl.SizeAt(5); !ok || c != 80 || r != 24 {
		t.Errorf("SizeAt(5) = %d %d %v", c, r, ok)
	}
	if c, r, _ := tl.SizeAt(25); c != 100 || r != 30 {
		t.Errorf("SizeAt(25) = %d %d", c, r)
	}
	if n := len(tl.ResizesIn(0, 40)); n != 1 {
		t.Errorf("resizes in (0,40] = %d", n)
	}
}

func TestTimelineEmpty(t *testing.T) {
	tl := BuildTimeline(nil, nil, false, 0, time.Time{}, time.Time{})
	if _, ok := tl.At(5); ok {
		t.Fatal("no anchors should report !ok")
	}
}

func TestStaleSidecarIgnored(t *testing.T) {
	// raw.timing describing 10 000 bytes next to a 20-byte raw.log.
	in := fixture{raw: []byte("fresh terminal out\r\n"), recs: []journal.TimingRecord{
		{Offset: 0, UnixMS: at(0).UnixMilli(), Cols: 80, Rows: 24},
		{Offset: 10000, UnixMS: at(5).UnixMilli()},
	}}.input(t)
	if k := in.Timeline.Kind(0, 20); k != TimingReconstructed {
		t.Fatalf("stale sidecar used: timing %s", k)
	}
}

// The recorder holds the last record for up to TimingWindow before flushing
// it, so a live export can see a raw.log a few bytes past the last record.
// That tail counts as recorded when raw.log's mtime says it was written
// within the window after the last record, and not when the sidecar was
// capped or the mtime is too late for the recorder to have held it.
func TestTimelineUnflushedTail(t *testing.T) {
	recs := []journal.TimingRecord{
		{Offset: 0, UnixMS: at(0).UnixMilli(), Cols: 80, Rows: 24},
		{Offset: 100, UnixMS: at(1).UnixMilli()},
	}
	cases := []struct {
		name   string
		capped bool
		mod    time.Time
		want   string
	}{
		{"held record", false, at(1.008), TimingRecorded},
		{"mtime a little before the record (clock granularity)", false, at(0.99), TimingRecorded},
		{"capped sidecar", true, at(1.008), TimingMixed},
		{"written long after the last record", false, at(4), TimingMixed},
		{"no mtime", false, time.Time{}, TimingMixed},
	}
	for _, c := range cases {
		tl := BuildTimeline(nil, recs, c.capped, 140, c.mod, time.Time{})
		if k := tl.Kind(0, 140); k != c.want {
			t.Errorf("%s: timing %s, want %s", c.name, k, c.want)
		}
		if c.want == TimingRecorded {
			if v, _ := tl.At(140); v < at(1).UnixMilli() || v > at(1.01).UnixMilli() {
				t.Errorf("%s: tail at %v", c.name, time.UnixMilli(v).Sub(t0))
			}
		}
	}
}

// Read from disk: a sidecar ending in "# capped" never extends to the tail;
// records written after the size snapshot only cover more.
func TestLoadInputSnapshotsAndCap(t *testing.T) {
	mk := func(sidecar string, raw []byte, mod time.Time) Input {
		t.Helper()
		dir := t.TempDir()
		j, _ := journal.Open(dir)
		_ = os.WriteFile(j.RawPath(), raw, 0o600)
		_ = os.WriteFile(journal.TimingPath(dir), []byte(sidecar), 0o600)
		_ = os.Chtimes(j.RawPath(), mod, mod)
		in, err := LoadInput(j)
		if err != nil {
			t.Fatal(err)
		}
		return in
	}
	raw := make([]byte, 140)
	base := fmt.Sprintf("# pairmux raw.timing v1\nr 0 %d 80 24\n100 %d\n", at(0).UnixMilli(), at(1).UnixMilli())
	if k := mk(base, raw, at(1.005)).Timeline.Kind(0, 140); k != TimingRecorded {
		t.Errorf("held tail: %s", k)
	}
	if k := mk(base+"# capped\n", raw, at(1.005)).Timeline.Kind(0, 140); k != TimingMixed {
		t.Errorf("capped: %s", k)
	}
	// A record beyond the snapshot (raw.log grew between stat and read).
	beyond := base + fmt.Sprintf("200 %d\n", at(2).UnixMilli())
	in := mk(beyond, raw, at(1.5)) // the snapshot predates the 200-byte record
	if k := in.Timeline.Kind(0, 140); k != TimingRecorded || in.RawSize != 140 {
		t.Errorf("growth after the snapshot: %s, size %d", k, in.RawSize)
	}
}

func TestLoadInputStaleRecordBeyondSnapshot(t *testing.T) {
	dir := t.TempDir()
	j, _ := journal.Open(dir)
	_ = os.WriteFile(j.RawPath(), make([]byte, 140), 0o600)
	// Records beyond raw.log's end, older than its mtime: another raw.log's.
	_ = os.WriteFile(journal.TimingPath(dir), []byte(fmt.Sprintf("r 0 %d 80 24\n9000 %d\n", at(0).UnixMilli(), at(1).UnixMilli())), 0o600)
	_ = os.Chtimes(j.RawPath(), at(50), at(50))
	in, _ := LoadInput(j)
	if k := in.Timeline.Kind(0, 140); k != TimingReconstructed {
		t.Fatalf("stale sidecar used: %s", k)
	}
}

// Bytes the server writes after LoadInput (the prompt drawn while the export
// runs) are not part of the export: it ends at the snapshot, which the
// sidecar covers, so the timing stays recorded.
func TestRunStopsAtLoadSnapshot(t *testing.T) {
	dir := t.TempDir()
	j, _ := journal.Open(dir)
	_ = os.WriteFile(j.RawPath(), make([]byte, 100), 0o600)
	_ = os.WriteFile(journal.TimingPath(dir), []byte(fmt.Sprintf("r 0 %d 80 24\n100 %d\n", at(0).UnixMilli(), at(1).UnixMilli())), 0o600)
	_ = os.Chtimes(j.RawPath(), at(1.002), at(1.002))
	in, err := LoadInput(j)
	if err != nil {
		t.Fatal(err)
	}
	f, _ := os.OpenFile(j.RawPath(), os.O_APPEND|os.O_WRONLY, 0)
	_, _ = f.Write([]byte("$ prompt drawn while the export runs"))
	_ = f.Close()
	st, err := Run(io.Discard, in, Options{Format: FormatCast, To: -1})
	if err != nil {
		t.Fatal(err)
	}
	if st.Timing != TimingRecorded || st.To != 100 {
		t.Fatalf("timing %s, to %d; want recorded, 100", st.Timing, st.To)
	}
}
