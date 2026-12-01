package journal

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// raw.timing is an optional sidecar to raw.log that says when its bytes were
// written. raw.log itself is a bare byte stream, and index.jsonl only stamps
// the moments pairmux acted (a command sent, a note left), so without it the
// timing of a replay can only be reconstructed between those moments.
//
// Only a writer that owns raw.log's write path can keep it: the built-in
// server writes every chunk itself and records here as it does. tmux appends
// raw.log through `pipe-pane 'cat >> raw.log'`, which pairmux never sees, so
// tmux terminals have no sidecar.
//
// The format is line-oriented text, one record per line:
//
//	# pairmux raw.timing v1
//	<end_offset> <unix_ms>
//	r <end_offset> <unix_ms> <cols> <rows>
//
// A plain record says that raw.log held end_offset bytes at unix_ms, all of
// them written after the previous record's time. Records are coalesced to
// about one per TimingWindow, stamped with the time of the last chunk they
// cover, so a byte may appear up to one window later than it was written. An "r" record
// is a resize of the pane at that point of the stream. Unparseable lines are
// skipped by readers.
const (
	timingName   = "raw.timing"
	timingHeader = "# pairmux raw.timing v1\n"
	// TimingWindow is the coalescing window of TimingRecorder.
	TimingWindow = 10 * time.Millisecond
	// maxTimingRecords bounds what ReadTiming loads.
	maxTimingRecords = 4 << 20
	timingCapLine    = "# capped\n"
)

// TimingMaxBytes caps raw.timing. The sidecar is kept for every built-in
// terminal whether or not anyone exports it, so it must not grow without
// bound. A record is at most about 27 bytes ("<12-digit offset> <13-digit
// ms>\n") and the recorder writes at most two per TimingWindow, about 200 a
// second, so the worst case is about 5.4 KB/s (470 MB a day); a spinner
// redrawing at 100 Hz costs about 2.7 KB/s (230 MB a day). 32 MiB holds about
// 1.2 million records: some 1.7 hours of that worst case, and months of an
// ordinary shell, which writes a handful of records per command. Past the
// cap the recorder writes "# capped" and stops; exports of the rest of the
// journal fall back to reconstructed timing (timing "mixed"). A var so the
// cap test does not have to write 32 MiB.
var TimingMaxBytes int64 = 32 << 20

// TimingPath is the raw.timing sidecar of a journal directory.
func TimingPath(dir string) string { return filepath.Join(dir, timingName) }

// TimingRecord is one line of raw.timing.
type TimingRecord struct {
	Offset int64 // raw.log size after the write(s) this record covers
	UnixMS int64
	// Cols and Rows are set on a resize record only.
	Cols, Rows int
}

// IsResize reports a resize record.
func (r TimingRecord) IsResize() bool { return r.Cols > 0 && r.Rows > 0 }

// TimingRecorder appends raw.timing records for a writer of raw.log. It is not
// safe for concurrent use; the built-in server calls it under the pane lock it
// already holds for the raw.log write. Every method is best effort: a failed
// sidecar write disables the recorder and never affects raw.log.
//
// A chunk is recorded at once unless a record was written less than
// TimingWindow ago; then it is held, and later chunks in the window update
// it. Wrote reports when something is held, and the caller must call Flush
// about TimingWindow later, so the last output before a quiet spell is
// recorded at its own time and not at the next chunk's.
type TimingRecorder struct {
	f    *os.File
	off  int64 // raw.log size as far as this writer knows
	size int64 // raw.timing's size

	pending         bool
	pendOff, pendMS int64
	written         bool  // a plain record has been written
	lastMS          int64 // time of the last plain record written
}

// OpenTimingRecorder opens dir's raw.timing for appending. rawSize is raw.log's
// size at the moment the writer opened it, the offset its first write lands
// at. It returns nil when the sidecar cannot be opened.
func OpenTimingRecorder(dir string, rawSize int64) *TimingRecorder {
	f, err := os.OpenFile(TimingPath(dir), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return nil
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return nil
	}
	t := &TimingRecorder{f: f, off: rawSize, size: fi.Size()}
	if t.size == 0 {
		t.write(timingHeader)
	}
	if t.f == nil {
		return nil
	}
	return t
}

// Wrote records that n bytes were appended to raw.log at now. It returns
// true when the record is held and the caller owes a Flush.
func (t *TimingRecorder) Wrote(n int, now time.Time) (flushLater bool) {
	if t == nil || t.f == nil || n <= 0 {
		return false
	}
	t.off += int64(n)
	ms := now.UnixMilli()
	if t.written && ms-t.lastMS < TimingWindow.Milliseconds() {
		t.pending, t.pendOff, t.pendMS = true, t.off, ms
		return true
	}
	t.flush()
	t.record(t.off, ms)
	return false
}

// Flush writes a held record, if any.
func (t *TimingRecorder) Flush() {
	if t == nil || t.f == nil {
		return
	}
	t.flush()
}

// Resize records that the pane became cols x rows at this point of the stream.
func (t *TimingRecorder) Resize(cols, rows int, now time.Time) {
	if t == nil || t.f == nil {
		return
	}
	t.flush()
	t.write(fmt.Sprintf("r %d %d %d %d\n", t.off, now.UnixMilli(), cols, rows))
}

// Close writes the held record and closes the sidecar.
func (t *TimingRecorder) Close() {
	if t == nil || t.f == nil {
		return
	}
	t.flush()
	_ = t.f.Close()
	t.f = nil
}

func (t *TimingRecorder) flush() {
	if !t.pending {
		return
	}
	t.pending = false
	t.record(t.pendOff, t.pendMS)
}

func (t *TimingRecorder) record(off, ms int64) {
	t.written, t.lastMS = true, ms
	t.write(strconv.FormatInt(off, 10) + " " + strconv.FormatInt(ms, 10) + "\n")
}

func (t *TimingRecorder) write(line string) {
	if t.f == nil {
		return
	}
	if t.size+int64(len(line))+int64(len(timingCapLine)) > TimingMaxBytes {
		// Full: say so once and stop. A sidecar already over the cap when
		// it was opened (a lower cap, or reopened by "pipe") is left as is.
		if t.size+int64(len(timingCapLine)) <= TimingMaxBytes {
			_, _ = t.f.WriteString(timingCapLine)
		}
		_ = t.f.Close()
		t.f = nil
		return
	}
	n, err := t.f.WriteString(line)
	t.size += int64(n)
	if err != nil {
		_ = t.f.Close()
		t.f = nil
	}
}

// ReadTiming reads dir's raw.timing. A missing sidecar is (nil, nil).
// Unparseable lines are skipped; at most maxTimingRecords records are kept
// (later ones are dropped, so a replay falls back to reconstruction there).
func ReadTiming(dir string) ([]TimingRecord, error) {
	recs, _, err := ReadTimingSidecar(dir)
	return recs, err
}

// ReadTimingSidecar is ReadTiming that also reports whether the recorder
// stopped at TimingMaxBytes ("# capped"): after that nothing more was
// recorded, however much raw.log grew.
func ReadTimingSidecar(dir string) (recs []TimingRecord, capped bool, err error) {
	f, err := os.Open(TimingPath(dir))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("journal: open raw.timing: %w", err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 4096), 4096)
	for sc.Scan() {
		line := sc.Text()
		if line+"\n" == timingCapLine {
			capped = true
			continue
		}
		if len(recs) >= maxTimingRecords {
			capped = true // not all of it is used: the rest counts as unrecorded
			continue
		}
		if r, ok := parseTimingLine(line); ok {
			recs = append(recs, r)
		}
	}
	return recs, capped, nil
}

func parseTimingLine(s string) (TimingRecord, bool) {
	fs := strings.Fields(s)
	num := func(x string) (int64, bool) {
		v, err := strconv.ParseInt(x, 10, 64)
		return v, err == nil && v >= 0
	}
	switch {
	case len(fs) == 2:
		off, ok1 := num(fs[0])
		ms, ok2 := num(fs[1])
		return TimingRecord{Offset: off, UnixMS: ms}, ok1 && ok2
	case len(fs) == 5 && fs[0] == "r":
		off, ok1 := num(fs[1])
		ms, ok2 := num(fs[2])
		c, ok3 := num(fs[3])
		r, ok4 := num(fs[4])
		ok := ok1 && ok2 && ok3 && ok4 && c > 0 && r > 0 && c <= 4096 && r <= 4096
		return TimingRecord{Offset: off, UnixMS: ms, Cols: int(c), Rows: int(r)}, ok
	}
	return TimingRecord{}, false
}
