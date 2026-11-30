package journal

import (
	"os"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestTimingRecorderCoalescesAndReads(t *testing.T) {
	dir := t.TempDir()
	base := time.UnixMilli(1_000_000)
	ms := func(d int) time.Time { return base.Add(time.Duration(d) * time.Millisecond) }

	rec := OpenTimingRecorder(dir, 100)
	if rec == nil {
		t.Fatal("recorder not opened")
	}
	rec.Resize(80, 24, ms(0))
	if rec.Wrote(5, ms(1)) { // first chunk: written at once
		t.Error("first chunk held")
	}
	if !rec.Wrote(5, ms(4)) { // within the window: held, Flush owed
		t.Error("chunk inside the window not held")
	}
	rec.Wrote(7, ms(30))        // writes the held record, then its own
	rec.Resize(100, 30, ms(31)) // flushes the pending record first
	rec.Wrote(0, ms(40))        // nothing written: no record
	rec.Wrote(3, ms(500))
	rec.Close()
	rec.Close() // idempotent

	b, err := os.ReadFile(TimingPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(b), timingHeader) {
		t.Fatalf("no header: %q", b)
	}
	if fi, _ := os.Stat(TimingPath(dir)); runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode().Perm())
	}
	got, err := ReadTiming(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []TimingRecord{
		{Offset: 100, UnixMS: 1_000_000, Cols: 80, Rows: 24},
		{Offset: 105, UnixMS: 1_000_001},
		{Offset: 110, UnixMS: 1_000_004},
		{Offset: 117, UnixMS: 1_000_030},
		{Offset: 117, UnixMS: 1_000_031, Cols: 100, Rows: 30},
		{Offset: 120, UnixMS: 1_000_500},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("records\n got %+v\nwant %+v", got, want)
	}

	// A reopened recorder appends without a second header.
	rec = OpenTimingRecorder(dir, 120)
	rec.Wrote(1, ms(600))
	rec.Wrote(1, ms(601))
	rec.Flush()
	rec.Close()
	b, _ = os.ReadFile(TimingPath(dir))
	if strings.Count(string(b), "# pairmux") != 1 {
		t.Fatal("header repeated")
	}
	if !strings.HasSuffix(string(b), "121 1000600\n122 1000601\n") {
		t.Fatalf("flush: %q", b)
	}
}

func TestReadTimingSkipsGarbage(t *testing.T) {
	dir := t.TempDir()
	content := "# pairmux raw.timing v1\n10 1000\nnonsense\n-5 10\nr 10 1000 0 24\nr 10 1001 80 24\n20 1002 extra\n30 1003\n"
	if err := os.WriteFile(TimingPath(dir), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := ReadTiming(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []TimingRecord{{Offset: 10, UnixMS: 1000}, {Offset: 10, UnixMS: 1001, Cols: 80, Rows: 24}, {Offset: 30, UnixMS: 1003}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
	if recs, err := ReadTiming(t.TempDir()); recs != nil || err != nil {
		t.Fatal("missing sidecar should be nil, nil")
	}
}

func TestNilTimingRecorderIsSafe(t *testing.T) {
	var r *TimingRecorder
	r.Wrote(3, time.Now())
	r.Flush()
	r.Resize(1, 1, time.Now())
	r.Close()
	if OpenTimingRecorder("/nonexistent/dir/for/pairmux", 0) != nil {
		t.Fatal("unopenable sidecar should give nil")
	}
}

func TestTimingRecorderStopsAtCap(t *testing.T) {
	old := TimingMaxBytes
	TimingMaxBytes = 200
	defer func() { TimingMaxBytes = old }()
	dir := t.TempDir()
	rec := OpenTimingRecorder(dir, 0)
	for i := 0; i < 100; i++ {
		rec.Wrote(10, time.UnixMilli(int64(1_000_000+i*100)))
	}
	rec.Close()
	b, err := os.ReadFile(TimingPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	if len(b) > 200 || !strings.HasSuffix(string(b), "# capped\n") {
		t.Fatalf("%d bytes, tail %q", len(b), b[len(b)-12:])
	}
	recs, _ := ReadTiming(dir)
	if len(recs) == 0 || recs[len(recs)-1].Offset >= 1000 {
		t.Fatalf("records %d, last %+v", len(recs), recs[len(recs)-1])
	}
	// Reopened at the cap (a new server for the same journal): nothing more.
	rec = OpenTimingRecorder(dir, 1000)
	if rec != nil {
		rec.Wrote(5, time.UnixMilli(2_000_000))
		rec.Close()
	}
	if b2, _ := os.ReadFile(TimingPath(dir)); len(b2) > 200 || strings.Count(string(b2), "# capped") > 2 {
		t.Fatalf("grew past the cap after reopening: %d bytes", len(b2))
	}
}
