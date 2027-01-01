package detect

import (
	"bytes"
	"sync"

	"github.com/treeleaves30760/pairmux/internal/journal"
)

// feedBlock is how much of raw.log is in memory at once while it is scanned. A
// command that runs for hours can leave gigabytes between two reads of it.
const feedBlock = 1 << 20

// feedNew gives sc everything raw.log has gained past *off, block by block,
// and calls visit for each mark in order until visit returns true. It moves
// *off past the blocks it read and reports whether visit ended the scan.
func feedNew(j *journal.Journal, sc *Scanner, off *int64, visit func(Mark) bool) (bool, error) {
	size := j.Size()
	for *off < size {
		data, err := j.ReadRange(*off, min(size, *off+feedBlock))
		if err != nil {
			return false, err
		}
		if len(data) == 0 {
			return false, nil
		}
		*off += int64(len(data))
		for _, m := range sc.Feed(data) {
			if visit(m) {
				return true, nil
			}
		}
	}
	return false, nil
}

// markSearch is how far scanForMark has read one journal for one mark.
type markSearch struct {
	from  int64
	want  MarkKind
	sc    *Scanner
	off   int64
	last  []byte // the bytes just before off, which a grown file still has
	found bool
}

// continues reports whether the journal is the one s was reading, with more
// written to it or not. A terminal created again under the same name has a new
// file in the same place, and on Linux often with the old one's inode number.
func (s *markSearch) continues(j *journal.Journal, from int64, want MarkKind) bool {
	if s == nil || s.from != from || s.want != want {
		return false
	}
	last, err := j.ReadRange(s.off-int64(len(s.last)), s.off)
	return err == nil && bytes.Equal(last, s.last)
}

// markSearches keeps the last search of each journal, by directory, so that a
// process that asks for a status again and again (events, wait, the TUI) reads
// only what the command has written since it last asked.
var markSearches = struct {
	sync.Mutex
	m map[string]*markSearch
}{m: map[string]*markSearch{}}

// scanForMark reports whether a mark of kind want appears in raw.log at or
// after offset from. It is read-only.
func scanForMark(j *journal.Journal, from int64, want MarkKind) bool {
	markSearches.Lock()
	defer markSearches.Unlock()
	s := markSearches.m[j.Dir]
	if !s.continues(j, from, want) {
		s = &markSearch{from: from, want: want, sc: NewScanner(from), off: from}
		markSearches.m[j.Dir] = s
	}
	if !s.found {
		found, err := feedNew(j, s.sc, &s.off, func(m Mark) bool { return m.Kind == want && m.Start >= from })
		if err != nil {
			delete(markSearches.m, j.Dir)
			return false
		}
		s.found = found
		s.last, _ = j.ReadRange(max(from, s.off-64), s.off)
	}
	return s.found
}

// outputStartSpan is how far after a command was typed its output can begin:
// the command line as the shell echoes it, redraws included.
const outputStartSpan = 64 << 10

// OutputStart returns where the output begins of the command typed at from, as
// the shell's own mark says; ok is false when there is no mark (yet).
func OutputStart(j *journal.Journal, from int64) (at int64, ok bool) {
	data, err := j.ReadRange(from, min(j.Size(), from+outputStartSpan))
	if err != nil {
		return 0, false
	}
	for _, m := range NewScanner(from).Feed(data) {
		if m.Kind == MarkC {
			return m.End, true
		}
	}
	return 0, false
}
