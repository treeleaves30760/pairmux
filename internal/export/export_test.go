package export

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/journal"
)

// fixture is a journal directory built for a test.
type fixture struct {
	raw    []byte
	events []core.Event
	recs   []journal.TimingRecord
}

func (f fixture) input(t *testing.T) Input {
	t.Helper()
	return f.inputAt(t, t.TempDir())
}

func (f fixture) inputAt(t testing.TB, dir string) Input {
	t.Helper()
	j, err := journal.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(j.RawPath(), f.raw, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, ev := range f.events {
		if err := j.AppendEvent(ev); err != nil {
			t.Fatal(err)
		}
	}
	if len(f.recs) > 0 {
		var b strings.Builder
		b.WriteString("# pairmux raw.timing v1\n")
		for _, r := range f.recs {
			if r.IsResize() {
				fmt.Fprintf(&b, "r %d %d %d %d\n", r.Offset, r.UnixMS, r.Cols, r.Rows)
			} else {
				fmt.Fprintf(&b, "%d %d\n", r.Offset, r.UnixMS)
			}
		}
		if err := os.WriteFile(journal.TimingPath(dir), []byte(b.String()), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	end := at(100)
	_ = os.Chtimes(j.RawPath(), end, end)
	in, err := LoadInput(j)
	if err != nil {
		t.Fatal(err)
	}
	return in
}

func run(t *testing.T, in Input, opts Options) ([]byte, *Stats) {
	t.Helper()
	var buf bytes.Buffer
	if opts.Redactor == nil {
		opts.Redactor = NewRedactor(RedactOptions{Identity: testIdentity})
	}
	st, err := Run(&buf, in, opts)
	if err != nil {
		t.Fatal(err)
	}
	if st.Bytes != int64(buf.Len()) {
		t.Fatalf("stats bytes %d, wrote %d", st.Bytes, buf.Len())
	}
	return buf.Bytes(), st
}

type castEvent struct {
	t    float64
	code string
	data string
}

// validateCast is a strict asciicast v2 reader: it fails the test on
// anything a conforming player could reject or misread.
func validateCast(t *testing.T, b []byte) (map[string]json.RawMessage, []castEvent) {
	t.Helper()
	if !utf8.Valid(b) {
		t.Fatal("cast is not valid UTF-8")
	}
	if len(b) == 0 || b[len(b)-1] != '\n' {
		t.Fatal("cast must end with a newline")
	}
	lines := strings.Split(string(b[:len(b)-1]), "\n")
	var hdr map[string]json.RawMessage
	if err := json.Unmarshal([]byte(lines[0]), &hdr); err != nil {
		t.Fatalf("header: %v", err)
	}
	known := map[string]bool{"version": true, "width": true, "height": true, "timestamp": true, "duration": true,
		"idle_time_limit": true, "command": true, "title": true, "env": true, "theme": true}
	for k := range hdr {
		if !known[k] {
			t.Errorf("unknown header key %q", k)
		}
	}
	posInt := func(k string, required bool) {
		raw, ok := hdr[k]
		if !ok {
			if required {
				t.Fatalf("header lacks %s", k)
			}
			return
		}
		if !regexp.MustCompile(`^[1-9][0-9]*$`).Match(raw) {
			t.Fatalf("header %s = %s, want a positive integer", k, raw)
		}
	}
	if string(hdr["version"]) != "2" {
		t.Fatalf("version %s", hdr["version"])
	}
	posInt("width", true)
	posInt("height", true)
	posInt("timestamp", false)
	if env, ok := hdr["env"]; ok {
		var m map[string]string
		if err := json.Unmarshal(env, &m); err != nil {
			t.Fatalf("env: %v", err)
		}
	}
	if title, ok := hdr["title"]; ok {
		var s string
		if err := json.Unmarshal(title, &s); err != nil {
			t.Fatalf("title: %v", err)
		}
	}
	var evs []castEvent
	last := 0.0
	for i, ln := range lines[1:] {
		dec := json.NewDecoder(strings.NewReader(ln))
		dec.UseNumber()
		var arr []any
		if err := dec.Decode(&arr); err != nil {
			t.Fatalf("event line %d: %v: %q", i+2, err, ln)
		}
		if dec.More() {
			t.Fatalf("event line %d: trailing data", i+2)
		}
		if len(arr) != 3 {
			t.Fatalf("event line %d: %d elements", i+2, len(arr))
		}
		num, ok := arr[0].(json.Number)
		if !ok {
			t.Fatalf("event line %d: time is %T", i+2, arr[0])
		}
		tm, err := num.Float64()
		if err != nil || math.IsNaN(tm) || tm < 0 {
			t.Fatalf("event line %d: bad time %v", i+2, num)
		}
		if tm < last {
			t.Fatalf("event line %d: time goes back %v < %v", i+2, tm, last)
		}
		last = tm
		code, ok1 := arr[1].(string)
		data, ok2 := arr[2].(string)
		if !ok1 || !ok2 {
			t.Fatalf("event line %d: code/data not strings", i+2)
		}
		switch code {
		case "o":
			// Each output event must be whole: no partial UTF-8 character
			// and no escape sequence left open at its end.
			z := newTokenizer(0, func(token) {})
			z.feed([]byte(data))
			if z.st != stGround {
				t.Fatalf("event line %d ends inside a sequence: %q", i+2, data)
			}
			if strings.ContainsRune(data, utf8.RuneError) && !strings.Contains(string(b), "\\ufffd") {
				t.Fatalf("event line %d has U+FFFD", i+2)
			}
		case "m", "i":
		case "r":
			if !regexp.MustCompile(`^[1-9][0-9]*x[1-9][0-9]*$`).MatchString(data) {
				t.Fatalf("resize %q", data)
			}
		default:
			t.Fatalf("event line %d: code %q", i+2, code)
		}
		evs = append(evs, castEvent{tm, code, data})
	}
	return hdr, evs
}

func sessionFixture() fixture {
	ec0, ec1 := 0, 1
	var raw []byte
	add := func(s string) int64 { raw = append(raw, s...); return int64(len(raw)) }
	add("\x1b]0;alice@devbox:~\x07alice@devbox:~$ ")
	o1 := int64(len(raw))
	add("echo 日本語 \x1b[1;31mred\x1b[0m\r\n日本語 red\r\nalice@devbox:~$ ")
	o1e := int64(len(raw)) - int64(len("alice@devbox:~$ "))
	o2 := int64(len(raw))
	add("sudo true\r\n[sudo] password for alice: \r\nsorry\r\nEnter API token: tok-typed-and-echoed-123\r\n")
	add("export GITHUB_TOKEN=ghp_\x1b[2m" + "aB3dE5fG7hI9jK1lM3nO5pQ7rS9tU1vW3xY5\x1b[0m\r\n")
	o2e := int64(len(raw))
	return fixture{
		raw: raw,
		events: []core.Event{
			{TS: at(0), Type: core.EvCreated, Text: "t1"},
			{TS: at(1), Type: core.EvCmdStart, CmdID: 1, Offset: o1, Text: "echo 日本語"},
			{TS: at(1.5), Type: core.EvCmdEnd, CmdID: 1, Offset: o1e, ExitCode: &ec0},
			{TS: at(30), Type: core.EvCmdStart, CmdID: 2, Offset: o2, Text: "sudo true"},
			{TS: at(31), Type: core.EvNote, Text: "token is ghp_ZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZ </script>"},
			{TS: at(32), Type: core.EvSent, Offset: o2e - 10, Text: "text+enter"},
			{TS: at(40), Type: core.EvCmdEnd, CmdID: 2, Offset: o2e, ExitCode: &ec1},
		},
	}
}

func TestCastIsValidAndRedacted(t *testing.T) {
	in := sessionFixture().input(t)
	out, st := run(t, in, Options{Format: FormatCast, Title: "t1", To: -1, IdleLimit: 2 * time.Second})
	hdr, evs := validateCast(t, out)
	if string(hdr["width"]) != "220" || string(hdr["height"]) != "50" {
		t.Errorf("size %s x %s", hdr["width"], hdr["height"])
	}
	for _, leak := range []string{"ghp_aB3d", "xY5", "tok-typed", "alice", "devbox", "ZZZZ"} {
		if bytes.Contains(out, []byte(leak)) {
			t.Errorf("cast leaks %q", leak)
		}
	}
	if st.Timing != TimingReconstructed {
		t.Errorf("timing %s", st.Timing)
	}
	var markers, outputs int
	last := 0.0
	for _, e := range evs {
		if e.code == "m" {
			markers++
		}
		if e.code == "o" {
			outputs++
		}
		if e.t-last > 2.0+1e-9 {
			t.Errorf("gap %v exceeds the idle limit", e.t-last)
		}
		last = e.t
	}
	if markers != 4 || outputs == 0 {
		t.Errorf("markers %d outputs %d", markers, outputs)
	}
	if !bytes.Contains(out, []byte("日本語")) {
		t.Error("multi-byte text lost")
	}
	if st.Dropped == 0 {
		t.Error("the OSC title should have been dropped")
	}
}

// Recorded timing cuts the stream at arbitrary byte offsets, inside UTF-8
// characters and escape sequences; events must still be whole.
func TestCastChunksNeverSplitRunesOrSequences(t *testing.T) {
	var raw []byte
	for i := 0; i < 40; i++ {
		raw = append(raw, fmt.Sprintf("\x1b[3%dm行%d€\x1b[0m\x1b]8;;http://x/%d\x1b\\l\x1b]8;;\x1b\\\r\n", i%8, i, i)...)
	}
	var recs []journal.TimingRecord
	for off := int64(0); off <= int64(len(raw)); off += 3 { // every 3 bytes: lands mid-everything
		recs = append(recs, journal.TimingRecord{Offset: off, UnixMS: at(float64(off) / 10).UnixMilli()})
	}
	recs = append(recs, journal.TimingRecord{Offset: int64(len(raw)), UnixMS: at(float64(len(raw)) / 10).UnixMilli()})
	in := fixture{raw: raw, recs: recs}.input(t)
	out, st := run(t, in, Options{Format: FormatCast, To: -1, IdleLimit: time.Second})
	_, evs := validateCast(t, out)
	if len(evs) < 40 {
		t.Fatalf("only %d events", len(evs))
	}
	if st.Timing != TimingRecorded {
		t.Errorf("timing %s", st.Timing)
	}
	var all strings.Builder
	for _, e := range evs {
		all.WriteString(e.data)
	}
	if !strings.Contains(all.String(), "行39€") {
		t.Error("content lost")
	}
}

func TestCastRangeAndResize(t *testing.T) {
	raw := []byte("one\r\ntwo\r\nthree\r\n")
	recs := []journal.TimingRecord{
		{Offset: 0, UnixMS: at(0).UnixMilli(), Cols: 80, Rows: 24},
		{Offset: 5, UnixMS: at(1).UnixMilli()},
		{Offset: 5, UnixMS: at(1).UnixMilli(), Cols: 120, Rows: 40},
		{Offset: 10, UnixMS: at(2).UnixMilli()},
		{Offset: 17, UnixMS: at(3).UnixMilli()},
	}
	in := fixture{raw: raw, recs: recs}.input(t)
	out, _ := run(t, in, Options{Format: FormatCast, To: -1})
	hdr, evs := validateCast(t, out)
	if string(hdr["width"]) != "80" {
		t.Errorf("width %s", hdr["width"])
	}
	var resized bool
	for _, e := range evs {
		if e.code == "r" && e.data == "120x40" {
			resized = true
		}
	}
	if !resized {
		t.Error("no resize event")
	}
	// A byte range: only "two".
	out, st := run(t, in, Options{Format: FormatCast, From: 5, To: 10})
	if !bytes.Contains(out, []byte("two")) || bytes.Contains(out, []byte("one")) || bytes.Contains(out, []byte("three")) {
		t.Errorf("range: %s", out)
	}
	if st.From != 5 || st.To != 10 {
		t.Errorf("range %d-%d", st.From, st.To)
	}
}

func extractData(t *testing.T, page string) map[string]json.RawMessage {
	t.Helper()
	const open = `<script type="application/json" id="replay-data">`
	i := strings.Index(page, open)
	if i < 0 {
		t.Fatal("no data element")
	}
	rest := page[i+len(open):]
	j := strings.Index(rest, "</script>")
	var d map[string]json.RawMessage
	if err := json.Unmarshal([]byte(rest[:j]), &d); err != nil {
		t.Fatalf("data JSON: %v", err)
	}
	return d
}

func TestHTMLEscapesHostileContent(t *testing.T) {
	hostile := "</script><script>alert(1)</script><!--<img src=x onerror=alert(2)> </SCRIPT >"
	raw := []byte("$ " + hostile + "\r\n\x1b]0;</title><script>alert(4)</script>\x07ok\r\n")
	ec := 0
	f := fixture{raw: raw, events: []core.Event{
		{TS: at(0), Type: core.EvCmdStart, CmdID: 1, Offset: 0, Text: `echo "</script><b onclick=x>"`},
		{TS: at(1), Type: core.EvCmdEnd, CmdID: 1, Offset: int64(len(raw)), ExitCode: &ec},
		{TS: at(0.5), Type: core.EvNote, Text: "<img src=x onerror=alert(3)>"},
	}}
	in := f.input(t)
	out, st := run(t, in, Options{Format: FormatHTML, Title: "</title><script>alert(5)</script>", To: -1})
	page := string(out)
	lower := strings.ToLower(page)
	if n := strings.Count(lower, "</script"); n != 2 {
		t.Errorf("%d </script occurrences, want exactly the page's own 2", n)
	}
	if n := strings.Count(lower, "<script"); n != 2 {
		t.Errorf("%d <script occurrences, want 2", n)
	}
	for _, bad := range []string{"<img", "<!--", "<b ", "</title><script", " "} {
		if strings.Contains(lower, bad) {
			t.Errorf("page contains %q", bad)
		}
	}
	if strings.Count(lower, "</title>") != 1 {
		t.Error("title element broken out of")
	}
	d := extractData(t, page)
	var frames []struct {
		R []json.RawMessage `json:"r"`
	}
	if err := json.Unmarshal(d["frames"], &frames); err != nil {
		t.Fatal(err)
	}
	var rows strings.Builder
	for _, f := range frames {
		for _, r := range f.R {
			var parts []any
			if err := json.Unmarshal(r, &parts); err != nil {
				t.Fatal(err)
			}
			for _, p := range parts {
				switch v := p.(type) {
				case string:
					rows.WriteString(v)
				case []any:
					rows.WriteString(v[0].(string))
				}
			}
		}
	}
	// The hostile text is there, as data.
	if !strings.Contains(rows.String(), "</script><script>alert(1)</script>") {
		t.Errorf("hostile text not preserved as data: %q", rows.String())
	}
	if strings.Contains(rows.String(), "alert(4)") {
		t.Error("OSC title content reached the screen")
	}
	if st.Frames == 0 || st.Markers != 2 {
		t.Errorf("frames %d markers %d", st.Frames, st.Markers)
	}
	var markers []Marker
	if err := json.Unmarshal(d["markers"], &markers); err != nil || len(markers) != 2 {
		t.Fatalf("markers %v %v", markers, err)
	}
}

func TestHTMLRedactedAndSelfContained(t *testing.T) {
	in := sessionFixture().input(t)
	out, st := run(t, in, Options{Format: FormatHTML, Title: "t1", To: -1})
	page := string(out)
	for _, leak := range []string{"ghp_aB3d", "xY5", "tok-typed", "alice", "devbox", "ZZZZ"} {
		if strings.Contains(page, leak) {
			t.Errorf("html leaks %q", leak)
		}
	}
	// Nothing is loaded from anywhere.
	for _, ext := range []string{"http://", "https://", "src=", "@import", "url("} {
		if strings.Contains(page, ext) {
			t.Errorf("page references %q", ext)
		}
	}
	if !strings.Contains(page, "default-src 'none'") {
		t.Error("no CSP")
	}
	d := extractData(t, page)
	if string(d["redacted"]) != "true" || st.Masked["github-token"] == 0 {
		t.Errorf("redaction stats %s %v", d["redacted"], st.Masked)
	}
}

func TestHTMLSizeLimit(t *testing.T) {
	var raw []byte
	for i := 0; i < 5000; i++ {
		raw = append(raw, fmt.Sprintf("distinct line %d %x\r\n", i, i*7919)...)
	}
	var recs []journal.TimingRecord
	for off := int64(100); off <= int64(len(raw)); off += 100 {
		recs = append(recs, journal.TimingRecord{Offset: off, UnixMS: at(float64(off) / 100).UnixMilli()})
	}
	in := fixture{raw: raw, recs: recs}.input(t)
	_, err := Run(&bytes.Buffer{}, in, Options{Format: FormatHTML, To: -1, MaxBytes: 20 << 10, Redactor: NewRedactor(RedactOptions{})})
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err = %v, want ErrTooLarge", err)
	}
}

func TestEmptyJournal(t *testing.T) {
	in := fixture{}.input(t)
	out, _ := run(t, in, Options{Format: FormatCast, To: -1})
	validateCast(t, out)
	out, _ = run(t, in, Options{Format: FormatHTML, To: -1})
	extractData(t, string(out))
}

func TestStyleCSS(t *testing.T) {
	in := fixture{raw: []byte("\x1b[1;38;5;196;48;2;1;2;3mX\x1b[7mY\x1b[0m")}.input(t)
	out, _ := run(t, in, Options{Format: FormatHTML, To: -1})
	page := string(out)
	for _, want := range []string{"color:#ff0000", "background:#010203", "font-weight:bold"} {
		if !strings.Contains(page, want) {
			t.Errorf("missing %q", want)
		}
	}
}
