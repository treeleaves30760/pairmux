package detect

import (
	"bytes"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/journal"
)

// bytewise feeds one byte at a time, which never lets the Scanner skip more
// than a byte, so it is the plain reading of the stream.
func bytewise(stream []byte) []Mark {
	sc := NewScanner(0)
	var out []Mark
	for i := range stream {
		out = append(out, sc.Feed(stream[i:i+1])...)
	}
	return out
}

func TestScannerSkippingFindsTheSameMarks(t *testing.T) {
	pieces := []string{
		"plain output ", "\r 47%|████    | 47/100", "\n", "\x1b", "\x1b[32m", "\x1b]", "\x07", "\x1b\\",
		"\x1b]133;C\x07", "\x1b]133;D;3\x07", "\x1b]7779;p;0\x1b\\", "\x1b]0;title", core.SentinelBoundary,
		"\u200b", core.SentinelBoundary[:4], core.SentinelBoundary[5:], "\u2588\u2588",
	}
	rng := rand.New(rand.NewSource(1))
	for round := range 3000 {
		var stream []byte
		for range rng.Intn(30) {
			stream = append(stream, pieces[rng.Intn(len(pieces))]...)
		}
		want := bytewise(stream)
		sc := NewScanner(0)
		var got []Mark
		for rest := stream; len(rest) > 0; {
			n := 1 + rng.Intn(len(rest))
			got = append(got, sc.Feed(rest[:n])...)
			rest = rest[n:]
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("round %d: %q\n got %+v\nwant %+v", round, stream, got, want)
		}
	}
}

// A mark on the edge of a block is found, whichever side of it it falls.
func TestFeedNewAcrossBlocks(t *testing.T) {
	mark := buildOSC("133;D;7", "bel")
	for _, lead := range []int{feedBlock - len(mark), feedBlock - 3, feedBlock, 2*feedBlock - 1} {
		j := &journal.Journal{Dir: t.TempDir()}
		raw := append(bytes.Repeat([]byte("x"), lead), mark...)
		if err := os.WriteFile(filepath.Join(j.Dir, "raw.log"), raw, 0o600); err != nil {
			t.Fatal(err)
		}
		var got []Mark
		off := int64(0)
		if _, err := feedNew(j, NewScanner(0), &off, func(m Mark) bool { got = append(got, m); return false }); err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got[0].Start != int64(lead) || got[0].ExitCode != 7 || off != int64(len(raw)) {
			t.Fatalf("lead %d: marks %+v, off %d", lead, got, off)
		}
	}
}

// scanForMark remembers how far it read, and forgets it for another command
// and for a journal that was started again.
func TestScanForMarkContinuesAndStartsOver(t *testing.T) {
	j := &journal.Journal{Dir: t.TempDir()}
	path := filepath.Join(j.Dir, "raw.log")
	write := func(s string) {
		t.Helper()
		f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.WriteString(s); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	check := func(what string, from int64, want bool) {
		t.Helper()
		if got := scanForMark(j, from, MarkD); got != want {
			t.Fatalf("%s: scanForMark = %v, want %v", what, got, want)
		}
	}
	check("no file", 0, false)
	write("epoch 1\n\x1b]133;")
	check("half a mark", 0, false)
	write("D;0\x07")
	check("the rest of it", 0, true)
	check("asked again", 0, true)
	next := j.Size()
	check("the next command", next, false)
	write("more\x1b]133;D;1\x07")
	check("the next command finished", next, true)

	// Emptied in place, which keeps the inode number as Linux does for a file
	// created right after another was removed.
	if err := os.Truncate(path, 0); err != nil {
		t.Fatal(err)
	}
	write("a new terminal of the same name, with a longer first line than before ...")
	check("a new file", next, false)
}
