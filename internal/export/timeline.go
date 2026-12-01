package export

import (
	"sort"
	"time"

	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/journal"
)

// Timing. raw.log is a bare byte stream: neither backend stamps its chunks.
// What a journal does have:
//
//   - index.jsonl events with wall-clock times. cmd_start carries raw.log's
//     size when the command was sent; cmd_end the offset of its completion
//     mark (stamped when pairmux noticed, which after a timed-out run can be
//     much later); sent (since this release) the size after the input was
//     delivered; created is offset 0. Notes carry no offset.
//   - raw.log's modification time: when its last byte was written.
//   - raw.timing, on the built-in backend since this release: per-chunk times
//     (see journal.TimingRecorder). tmux terminals never have it.
//
// Every one of these is an upper bound: "the first off bytes existed by t".
// Where raw.timing covers a byte its time is exact to the recorder's window.
// Elsewhere the time is reconstructed: the bytes between two anchors are
// placed at the start of the gap, spread evenly over at most burstSpread,
// which matches the common case (a command prints soon after it is sent and
// then the terminal is idle until the next one) and is wrong for slow
// long-running output, which is compressed into the start of its gap.

// tailSlack is the clock and file-system granularity allowed when matching
// raw.log's modification time against raw.timing's last record.
const tailSlack = 25 * time.Millisecond

// burstSpread is how long reconstructed output between two anchors is spread
// over at most.
const burstSpread = 2 * time.Second

type anchor struct {
	off int64
	ms  int64
}

// Timeline maps raw.log offsets to wall-clock milliseconds.
type Timeline struct {
	anchors []anchor // all upper bounds, sorted by offset, monotone in time
	recs    []anchor // raw.timing records, sorted, monotone
	covFrom int64    // raw.timing covers offsets in (covFrom, covTo]
	covTo   int64
	resizes []journal.TimingRecord
}

// TimingKind values describe where an export's times came from.
const (
	TimingRecorded      = "recorded"
	TimingReconstructed = "reconstructed"
	TimingMixed         = "mixed"
)

// BuildTimeline assembles the anchors of one journal. rawSize and rawMod are
// raw.log's size and modification time; created is meta.json's created_at
// (zero when unknown).
//
// capped says raw.timing stopped recording at its size cap. When it did not,
// the bytes after its last record are the recorder's held record, not yet
// flushed: the recorder holds chunks only while they come within
// TimingWindow of the last record it wrote, so those bytes were all written
// in that window. If raw.log's modification time agrees (it was last written
// no later than that window, plus tailSlack for clock and file-system
// granularity, after the last record), the tail counts as recorded at that
// time. Otherwise something stopped recording (a write error, a server that
// predates raw.timing, a crash long ago) and the tail stays reconstructed.
func BuildTimeline(events []core.Event, recs []journal.TimingRecord, capped bool, rawSize int64, rawMod, created time.Time) *Timeline {
	tl := &Timeline{covFrom: -1, covTo: -1}
	add := func(off int64, t time.Time) {
		if t.IsZero() || off < 0 {
			return
		}
		tl.anchors = append(tl.anchors, anchor{off: off, ms: t.UnixMilli()})
	}
	if !created.IsZero() {
		add(0, created)
	}
	for _, ev := range events {
		switch ev.Type {
		case core.EvCreated:
			add(0, ev.TS)
		case core.EvCmdStart:
			add(ev.Offset, ev.TS)
		case core.EvCmdEnd, core.EvSent:
			if ev.Offset > 0 {
				add(ev.Offset, ev.TS)
			}
		}
	}
	if !rawMod.IsZero() {
		add(rawSize, rawMod)
	}
	if n := len(recs); n > 0 && !capped && !rawMod.IsZero() {
		last := recs[n-1].UnixMS
		maxOff := int64(0)
		for _, r := range recs {
			if r.Offset > maxOff {
				maxOff = r.Offset
			}
		}
		mod := rawMod.UnixMilli()
		if rawSize > maxOff && mod >= last-tailSlack.Milliseconds() &&
			mod <= last+(journal.TimingWindow+tailSlack).Milliseconds() {
			if mod < last {
				mod = last
			}
			recs = append(recs[:n:n], journal.TimingRecord{Offset: rawSize, UnixMS: mod})
		}
	}
	for _, r := range recs {
		if r.IsResize() {
			tl.resizes = append(tl.resizes, r)
		}
		a := anchor{off: r.Offset, ms: r.UnixMS}
		tl.anchors = append(tl.anchors, a)
		tl.recs = append(tl.recs, a)
	}
	tl.anchors = monotone(tl.anchors)
	tl.recs = monotone(tl.recs)
	if len(tl.recs) > 0 {
		tl.covFrom = tl.recs[0].off
		tl.covTo = tl.recs[len(tl.recs)-1].off
	}
	sort.SliceStable(tl.resizes, func(i, j int) bool { return tl.resizes[i].Offset < tl.resizes[j].Offset })
	return tl
}

// monotone sorts upper bounds by offset and tightens them: if the first b
// bytes existed by t, so did every shorter prefix.
func monotone(a []anchor) []anchor {
	sort.SliceStable(a, func(i, j int) bool { return a[i].off < a[j].off })
	for i := len(a) - 2; i >= 0; i-- {
		if a[i+1].ms < a[i].ms {
			a[i].ms = a[i+1].ms
		}
	}
	// Collapse equal offsets (the first now holds the minimum).
	out := a[:0]
	for _, x := range a {
		if len(out) > 0 && out[len(out)-1].off == x.off {
			continue
		}
		out = append(out, x)
	}
	return out
}

// Exact reports whether raw.timing covers the byte ending at off.
func (tl *Timeline) Exact(off int64) bool {
	return tl.covFrom >= 0 && off > tl.covFrom && off <= tl.covTo
}

// At returns the time (Unix ms) by which the first off bytes had been
// written: exact where raw.timing covers it, reconstructed elsewhere. ok is
// false when the journal has no anchor at all.
func (tl *Timeline) At(off int64) (ms int64, ok bool) {
	if tl.Exact(off) {
		k := sort.Search(len(tl.recs), func(i int) bool { return tl.recs[i].off >= off })
		return tl.recs[k].ms, true
	}
	a := tl.anchors
	if len(a) == 0 {
		return 0, false
	}
	q := sort.Search(len(a), func(i int) bool { return a[i].off >= off })
	if q == 0 {
		return a[0].ms, true
	}
	p := a[q-1]
	if q == len(a) {
		return p.ms, true
	}
	b := a[q]
	gap := b.ms - p.ms
	if spread := burstSpread.Milliseconds(); gap > spread {
		gap = spread
	}
	return p.ms + gap*(off-p.off)/(b.off-p.off), true
}

// PieceTime is the time an output piece covering stream bytes (start, end]
// is shown at. Where raw.timing covers its end it is the recorded time of
// that end. Elsewhere it is the reconstructed time of the piece's first
// byte: output right after an anchor (a command's echo after its cmd_start)
// is then shown at the anchor's own time, together with the marker for it,
// and the tail of a segment (the prompt redrawn after a command) right after
// the output before it rather than at the end of the spread.
func (tl *Timeline) PieceTime(start, end int64) (ms int64, ok bool) {
	if tl.Exact(end) {
		return tl.At(end)
	}
	a := tl.anchors
	if len(a) == 0 {
		return 0, false
	}
	q := sort.Search(len(a), func(i int) bool { return a[i].off > start })
	if q == 0 {
		return a[0].ms, true
	}
	p := a[q-1]
	if q == len(a) {
		return p.ms, true
	}
	b := a[q]
	gap := b.ms - p.ms
	if spread := burstSpread.Milliseconds(); gap > spread {
		gap = spread
	}
	return p.ms + gap*(start-p.off)/(b.off-p.off), true
}

// Cuts returns the anchor offsets inside (from, to): points where the export
// must start a new event so each event's time is its own.
func (tl *Timeline) Cuts(from, to int64) []int64 {
	var out []int64
	for _, a := range tl.anchors {
		if a.off > from && (to < 0 || a.off < to) {
			out = append(out, a.off)
		}
	}
	return out
}

// SizeAt returns the pane size in effect at off from raw.timing's resize
// records, or ok false when none precedes it.
func (tl *Timeline) SizeAt(off int64) (cols, rows int, ok bool) {
	for _, r := range tl.resizes {
		if r.Offset > off {
			break
		}
		cols, rows, ok = r.Cols, r.Rows, true
	}
	return cols, rows, ok
}

// ResizesIn returns resize records with offsets in (from, to].
func (tl *Timeline) ResizesIn(from, to int64) []journal.TimingRecord {
	var out []journal.TimingRecord
	for _, r := range tl.resizes {
		if r.Offset > from && (to < 0 || r.Offset <= to) {
			out = append(out, r)
		}
	}
	return out
}

// Kind classifies the byte range [from, to) by where its times come from.
func (tl *Timeline) Kind(from, to int64) string {
	if from >= to {
		return TimingReconstructed
	}
	if tl.covFrom < 0 || tl.covTo <= from || tl.covFrom >= to {
		return TimingReconstructed
	}
	if tl.covFrom <= from && tl.covTo >= to {
		return TimingRecorded
	}
	return TimingMixed
}
