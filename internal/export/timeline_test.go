package export

import (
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
	tl := BuildTimeline(evs, nil, 1000, at(900), time.Time{})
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
	tl := BuildTimeline(evs, nil, 300, time.Time{}, time.Time{})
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
	tl := BuildTimeline(nil, recs, 40, at(20), time.Time{})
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
	tl := BuildTimeline(nil, nil, 0, time.Time{}, time.Time{})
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
