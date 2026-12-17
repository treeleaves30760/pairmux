package journal

import (
	"os"
	"strings"
	"testing"

	"github.com/treeleaves30760/pairmux/internal/core"
)

func BenchmarkAppendEvent(b *testing.B) {
	j, err := Open(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	ev := core.Event{Type: core.EvCmdStart, CmdID: 13, Text: "echo hello"}
	b.ReportAllocs()
	for b.Loop() {
		if err := j.AppendEvent(ev); err != nil {
			b.Fatal(err)
		}
	}
}

func TestOrdinaryAppendAfterTornLine(t *testing.T) {
	j, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(j.indexPath(), []byte(`{"ts":`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := j.AppendEvent(core.Event{Type: core.EvSent}); err != nil {
		t.Fatal(err)
	}
	evs, err := j.Events()
	if err != nil || len(evs) != 1 || evs[0].Type != core.EvSent {
		t.Fatalf("lost ordinary record: %+v %v", evs, err)
	}
}

func TestAppendEventLineLimit(t *testing.T) {
	j, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ev := core.Event{Type: core.EvNote, Text: strings.Repeat("x", maxEventLine)}
	for _, write := range []func(core.Event) error{j.AppendEvent, j.AppendEventSync} {
		if err := write(ev); err == nil {
			t.Error("wrote an event the reader cannot scan")
		}
	}
	if err := j.AppendEvent(core.Event{Type: core.EvSent}); err != nil {
		t.Fatal(err)
	}
	if evs, err := j.Events(); err != nil || len(evs) != 1 {
		t.Fatalf("damaged index: %d events, %v", len(evs), err)
	}
}

func TestAppendAfterIndexShrinks(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "index")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString("abcdefgh"); err != nil {
		t.Fatal(err)
	}
	for _, size := range []int64{4, 0} {
		if err := f.Truncate(size); err != nil {
			t.Fatal(err)
		}
		line, err := separateLine(f, 8, []byte("event\n"))
		if err != nil || (size > 0 && string(line) != "\nevent\n") {
			t.Errorf("size %d: %q, %v", size, line, err)
		}
	}
}
