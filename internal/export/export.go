// Package export turns a terminal's journal into a replay: an asciicast v2
// recording or a single self-contained HTML page. It streams raw.log once,
// redacting as it goes (see redact.go), timing what it can (timeline.go), and
// writes one of the two formats (cast.go, html.go).
package export

import (
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"sort"
	"time"

	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/journal"
)

// Formats.
const (
	FormatCast = "cast"
	FormatHTML = "html"
)

// DefaultIdleLimit caps every pause of the replay.
const DefaultIdleLimit = 2 * time.Second

// Default pane size: both backends create terminals at 220x50, and neither
// records later resizes except the built-in server's raw.timing.
const (
	DefaultCols = 220
	DefaultRows = 50
)

// DefaultMaxHTML bounds the HTML page.
const DefaultMaxHTML int64 = 64 << 20

// ErrTooLarge reports an HTML page that outgrew Options.MaxBytes.
var ErrTooLarge = errors.New("export: output larger than the size limit")

// Options describe one export.
type Options struct {
	Format    string
	Title     string // terminal name or path; redacted before use
	From, To  int64  // raw.log byte range; To < 0 means EOF
	IdleLimit time.Duration
	// Cols and Rows are the starting size when raw.timing does not say;
	// SizeForced makes them win over raw.timing.
	Cols, Rows int
	SizeForced bool
	MaxBytes   int64 // HTML only; 0 means DefaultMaxHTML
	Redactor   *Redactor
	Now        time.Time // export time (tests pin it)
}

// Input is the journal content an export reads.
type Input struct {
	RawPath string
	// RawSize is raw.log's size when the input was loaded: the export ends
	// there even if the file has grown since.
	RawSize  int64
	Events   []core.Event
	Timeline *Timeline
}

// LoadInput reads everything but raw.log's bytes from a journal directory.
//
// A live terminal's server keeps writing while this runs, so the order
// matters: raw.log's size and modification time are taken first, in one
// stat, and the export covers exactly that many bytes; raw.timing is read
// after, so it can only know more than that snapshot, never less.
func LoadInput(j *journal.Journal) (Input, error) {
	var size int64
	var mod time.Time
	if fi, err := os.Stat(j.RawPath()); err == nil {
		size, mod = fi.Size(), fi.ModTime()
	}
	events, err := j.Events()
	if err != nil {
		return Input{}, err
	}
	recs, capped, err := journal.ReadTimingSidecar(j.Dir)
	if err != nil {
		return Input{}, err
	}
	// Records beyond the snapshot are bytes written since it was taken, and
	// only cover more; they were necessarily written after raw.log's
	// snapshot mtime. One beyond it but older than that does not belong to
	// this raw.log (raw.log was replaced underneath the sidecar): its times
	// would be wrong, so the sidecar is ignored and timing is reconstructed.
	for _, r := range recs {
		if r.Offset > size && (mod.IsZero() || r.UnixMS < mod.Add(-tailSlack).UnixMilli()) {
			recs, capped = nil, false
			break
		}
	}
	var created time.Time
	if m, err := j.ReadMeta(); err == nil {
		created = m.CreatedAt
	}
	return Input{
		RawPath:  j.RawPath(),
		RawSize:  size,
		Events:   events,
		Timeline: BuildTimeline(events, recs, capped, size, mod, created),
	}, nil
}

// Marker is a point of interest on the replay's timeline.
type Marker struct {
	PlayMS int64  `json:"t"`
	Kind   string `json:"k"` // cmd, note, input, approval, authorization, decision
	Label  string `json:"label"`
	CmdID  int    `json:"cmd,omitempty"`
	Exit   *int   `json:"exit,omitempty"`
	DurMS  *int64 `json:"dur_ms,omitempty"`

	off int64 // stream position (offset markers), or -1
	ms  int64 // wall-clock time (time markers)
}

// Stats describe a finished export.
type Stats struct {
	Bytes      int64
	Timing     string
	DurationMS int64
	Events     int // cast events
	Frames     int // HTML frames
	Redacted   bool
	Masked     map[string]int
	Dropped    int
	From, To   int64
	StartUnix  int64
	Markers    int
}

// sink is an output format.
type sink interface {
	begin(h header) error
	output(playMS int64, data []byte) error
	resize(playMS int64, cols, rows int) error
	marker(m Marker) error
	end(s *Stats, markers []Marker) error
}

type header struct {
	cols, rows int
	title      string
	startUnix  int64
	timing     string
	idleLimit  time.Duration
	now        time.Time
}

// countingWriter counts what passes through it and enforces a size limit.
type countingWriter struct {
	w     io.Writer
	n     int64
	limit int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	if c.limit > 0 && c.n+int64(len(p)) > c.limit {
		return 0, ErrTooLarge
	}
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

// Run writes one export of in to w.
func Run(w io.Writer, in Input, opts Options) (*Stats, error) {
	if opts.Redactor == nil {
		opts.Redactor = NewRedactor(RedactOptions{})
	}
	red := opts.Redactor
	tl := in.Timeline
	f, err := os.Open(in.RawPath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("export: open raw.log: %w", err)
	}
	var size int64
	if f != nil {
		defer f.Close()
		if fi, err := f.Stat(); err == nil {
			size = fi.Size()
		}
		if in.RawSize < size {
			size = in.RawSize
		}
	}
	from, to := opts.From, opts.To
	if from < 0 {
		from = 0
	}
	if to < 0 || to > size {
		to = size
	}
	if from > to {
		from = to
	}

	cw := &countingWriter{w: w}
	var s sink
	switch opts.Format {
	case FormatCast:
		s = newCastSink(cw)
	case FormatHTML:
		cw.limit = opts.MaxBytes
		if cw.limit == 0 {
			cw.limit = DefaultMaxHTML
		}
		s = newHTMLSink(cw)
	default:
		return nil, fmt.Errorf("export: unknown format %q", opts.Format)
	}

	cols, rows := opts.Cols, opts.Rows
	if cols <= 0 || rows <= 0 {
		cols, rows = DefaultCols, DefaultRows
	}
	if c, r, ok := tl.SizeAt(from); ok && !opts.SizeForced {
		cols, rows = c, r
	}
	startMS, _ := tl.At(from)
	st := &Stats{Redacted: red.Enabled(), Masked: red.Counts, From: from, To: to, Timing: tl.Kind(from, to), StartUnix: startMS / 1000}

	eof := opts.To < 0 || opts.To >= size
	markers := buildMarkers(in.Events, red, from, to, eof)
	resizes := tl.ResizesIn(from, to)
	if opts.SizeForced {
		resizes = nil
	}

	if err := s.begin(header{
		cols: cols, rows: rows, title: red.RedactText(opts.Title), startUnix: startMS / 1000,
		timing: st.Timing, idleLimit: opts.IdleLimit, now: opts.Now,
	}); err != nil {
		return nil, err
	}

	// Playback clock: wall-clock milliseconds in, replay milliseconds out,
	// every gap capped at the idle limit. Output, markers and resizes all go
	// through it in wall-clock order, so capping moves them together.
	var (
		play, prevMS int64
		started      bool
		sinkErr      error
	)
	idle := opts.IdleLimit.Milliseconds()
	advance := func(ms int64) int64 {
		if !started {
			started, prevMS = true, ms
			return play
		}
		dt := ms - prevMS
		if dt < 0 {
			dt = 0
		}
		if idle > 0 && dt > idle {
			dt = idle
		}
		if ms > prevMS {
			prevMS = ms
		}
		play += dt
		return play
	}

	// Markers and resizes wait in two queues: those anchored to a stream
	// offset (commands, sends, resizes), in offset order, and those known
	// only by time (notes, older sends), in time order. See placeEvents.
	type pending struct {
		m   *Marker
		rz  *journal.TimingRecord
		off int64
		ms  int64
		mt  int64 // the wall-clock time it is placed at
	}
	var byOff, byTime []pending
	for i := range markers {
		m := &markers[i]
		if m.off >= 0 {
			byOff = append(byOff, pending{m: m, off: m.off, ms: m.ms})
		} else {
			byTime = append(byTime, pending{m: m, off: -1, ms: m.ms})
		}
	}
	for i := range resizes {
		r := &resizes[i]
		byOff = append(byOff, pending{rz: r, off: r.Offset, ms: r.UnixMS})
	}
	sort.SliceStable(byOff, func(i, j int) bool { return byOff[i].off < byOff[j].off })
	sort.SliceStable(byTime, func(i, j int) bool { return byTime[i].ms < byTime[j].ms })

	// placeEvents emits what is due before an output piece that starts at
	// stream offset off and was written at wall time ms (final: everything
	// left, after the last output). An event is placed at its own time,
	// clamped so it never precedes output already emitted (output before its
	// anchor) nor follows the piece it precedes (output after its anchor).
	placeEvents := func(off, ms int64, final bool) {
		var due []pending
		for len(byOff) > 0 && (final || byOff[0].off <= off) {
			due = append(due, byOff[0])
			byOff = byOff[1:]
		}
		for len(byTime) > 0 && (final || byTime[0].ms <= ms) {
			due = append(due, byTime[0])
			byTime = byTime[1:]
		}
		for i := range due {
			mt := due[i].ms
			if started && mt < prevMS {
				mt = prevMS
			}
			if !final && mt > ms {
				mt = ms
			}
			due[i].mt = mt
		}
		sort.SliceStable(due, func(i, j int) bool { return due[i].mt < due[j].mt })
		for _, d := range due {
			if sinkErr != nil {
				return
			}
			p := advance(d.mt)
			if d.rz != nil {
				sinkErr = s.resize(p, d.rz.Cols, d.rz.Rows)
				continue
			}
			d.m.PlayMS = p
			sinkErr = s.marker(*d.m)
		}
	}

	cuts := tl.Cuts(from, to)
	for _, r := range resizes {
		cuts = append(cuts, r.Offset)
	}
	for _, m := range markers {
		if m.off > from {
			cuts = append(cuts, m.off)
		}
	}
	sort.Slice(cuts, func(i, j int) bool { return cuts[i] < cuts[j] })
	ci := 0

	var (
		cur      []byte
		curStart int64 = -1
		curEnd   int64
	)
	flush := func() {
		if sinkErr != nil || curStart < 0 {
			return
		}
		ms, _ := tl.PieceTime(curStart, curEnd)
		// Events due before this piece's first byte come first.
		placeEvents(curStart, ms, false)
		p := advance(ms)
		if len(cur) > 0 && sinkErr == nil {
			sinkErr = s.output(p, cur)
		}
		cur, curStart = cur[:0], -1
	}
	stream := newStreamSized(red, from, cols, rows, func(t token, data []byte) {
		for ci < len(cuts) && cuts[ci] <= t.off {
			if curStart >= 0 {
				flush()
			}
			ci++
		}
		if curStart < 0 {
			curStart = t.off
		}
		cur = append(cur, data...)
		curEnd = t.end()
		if t.kind == tkNewline || len(cur) >= 8<<10 {
			flush()
		}
	})

	if f != nil && to > from {
		if _, err := f.Seek(from, io.SeekStart); err != nil {
			return nil, fmt.Errorf("export: seek raw.log: %w", err)
		}
		buf := make([]byte, 64<<10)
		left := to - from
		for left > 0 && sinkErr == nil {
			n := len(buf)
			if int64(n) > left {
				n = int(left)
			}
			k, rerr := io.ReadFull(f, buf[:n])
			if k > 0 {
				stream.write(buf[:k])
				left -= int64(k)
			}
			if rerr != nil {
				break // the file shrank: export what was there
			}
		}
	}
	stream.close()
	flush()
	if sinkErr == nil {
		// Events after the last output byte (a closing note, the kill)
		// extend the replay, gaps capped like any other.
		placeEvents(to, 0, true)
	}
	if sinkErr != nil {
		return nil, sinkErr
	}
	st.DurationMS = play
	st.Dropped = red.Dropped
	st.Markers = len(markers)
	sort.SliceStable(markers, func(i, j int) bool { return markers[i].PlayMS < markers[j].PlayMS })
	if err := s.end(st, markers); err != nil {
		return nil, err
	}
	st.Bytes = cw.n
	return st, nil
}

// buildMarkers turns the event log into replay markers: commands (with exit
// code and the recorded duration), notes, input sends, approval requests and
// the decisions on them. Event types it does not know (a newer pairmux's
// journal) are skipped: their text could be anything. Command lines and
// notes are content too, and pass through the redactor.
//
// What belongs to the byte range [from, to): an event with a stream offset
// (a command start, a send) when its offset is in the range; a command that
// starts exactly at to belongs to the next range unless the range runs to
// the end. An event known only by its time (a note, a send recorded before
// sends had offsets) when it happened at or after the start of the range's
// first command (from the start of the journal when from is 0) and before the
// start of the command after the range (with no limit when the range runs to
// the end, or no command follows). So a note left after a command finished,
// before the next one was sent, travels with that command.
func buildMarkers(events []core.Event, red *Redactor, from, to int64, eof bool) []Marker {
	inRange := func(off int64) bool { return off >= from && (off < to || eof && off == to) }
	var lowMS, highMS int64 = math.MinInt64, math.MaxInt64
	for _, ev := range events {
		if ev.Type != core.EvCmdStart {
			continue
		}
		ms := ev.TS.UnixMilli()
		if from > 0 && ev.Offset == from && lowMS == math.MinInt64 {
			lowMS = ms
		}
		if !eof && ev.Offset >= to && ev.Offset > from && ms < highMS {
			highMS = ms
		}
	}
	inTime := func(ms int64) bool { return ms >= lowMS && ms < highMS }
	type end struct {
		exit *int
		ts   time.Time
	}
	ends := map[int]end{}
	for _, ev := range events {
		if ev.Type == core.EvCmdEnd {
			if _, seen := ends[ev.CmdID]; !seen {
				ends[ev.CmdID] = end{exit: ev.ExitCode, ts: ev.TS}
			}
		}
	}
	var out []Marker
	for _, ev := range events {
		ms := ev.TS.UnixMilli()
		switch ev.Type {
		case core.EvCmdStart:
			if !inRange(ev.Offset) {
				continue
			}
			m := Marker{Kind: "cmd", CmdID: ev.CmdID, Label: red.RedactText(ev.Text), off: ev.Offset, ms: ms}
			if e, ok := ends[ev.CmdID]; ok {
				m.Exit = e.exit
				if d := e.ts.Sub(ev.TS).Milliseconds(); d >= 0 {
					m.DurMS = &d
				}
			}
			out = append(out, m)
		case core.EvNote:
			if !inTime(ms) {
				continue
			}
			kind := "note"
			if ev.Decision != "" {
				// A human's (or an agent's) answer to an approval request:
				// "approved by a human: …", "denied: … — reason", "withdrawn
				// by an agent …". The text names the command, so it is
				// redacted like one.
				kind = "decision"
			}
			out = append(out, Marker{Kind: kind, Label: red.RedactText(ev.Text), off: -1, ms: ms})
		case core.EvAuthorization:
			if inTime(ms) {
				out = append(out, Marker{Kind: "authorization", Label: "authorization: " + red.RedactText(ev.Text), off: -1, ms: ms})
			}
		case core.EvApproval:
			// "requested run: <command> (rule …)": the command is content
			// and goes through the same rules as a command line.
			if !inTime(ms) {
				continue
			}
			out = append(out, Marker{Kind: "approval", Label: "held for approval: " + red.RedactText(ev.Text), off: -1, ms: ms})
		case core.EvSent:
			m := Marker{Kind: "input", Label: "input sent (" + red.RedactText(ev.Text) + ")", off: -1, ms: ms}
			if ev.Offset > 0 {
				if !inRange(ev.Offset) {
					continue
				}
				m.off = ev.Offset
			} else if !inTime(ms) {
				continue
			}
			out = append(out, m)
		}
	}
	return out
}
