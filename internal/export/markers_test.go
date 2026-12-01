package export

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/journal"
)

// reviewSession mirrors the shape of a session that exposed two marker bugs:
// a send between a password prompt and its response, an idle gap before a
// command, and a secret-bearing note (and the kill) after the last output.
//
//	50.000  "$ "                         prompt
//	51.451  cmd_start #2 (offset A)
//	51.500  "sudo -k true\r\nPassword: "  echo + prompt
//	52.387  sent (offset B: end of "Password: ")
//	52.400  "\r\nok\r\n$ "                response
//	57.493  cmd_start #3 (offset C)
//	57.500  "echo three\r\nthree\r\n$ "   echo + output
//	57.606  note "the api key is sk-..."  after the last output byte
//	58.000  note "killed"
func reviewSession(recorded bool) fixture {
	ec := 0
	var raw []byte
	add := func(s string) int64 { raw = append(raw, s...); return int64(len(raw)) }
	p0 := add("$ ")
	a := p0
	b := add("sudo -k true\r\nPassword: ")
	c := add("\r\nok\r\n$ ")
	d := add("echo three\r\nthree\r\n$ ")
	f := fixture{raw: raw, events: []core.Event{
		{TS: at(50), Type: core.EvCreated},
		{TS: at(51.451), Type: core.EvCmdStart, CmdID: 2, Offset: a, Text: "sudo -k true"},
		{TS: at(52.387), Type: core.EvSent, Offset: b, Text: "text+enter"},
		{TS: at(52.45), Type: core.EvCmdEnd, CmdID: 2, Offset: c - 2, ExitCode: &ec},
		{TS: at(57.493), Type: core.EvCmdStart, CmdID: 3, Offset: c, Text: "echo three"},
		{TS: at(57.55), Type: core.EvCmdEnd, CmdID: 3, Offset: d - 2, ExitCode: &ec},
		{TS: at(57.606998), Type: core.EvNote, Text: "the api key is sk-noteSECRETabcdefghij123456"},
		{TS: at(58), Type: core.EvNote, Text: "killed"},
	}}
	if recorded {
		f.recs = []journal.TimingRecord{
			{Offset: 0, UnixMS: at(50).UnixMilli(), Cols: 80, Rows: 24},
			{Offset: p0, UnixMS: at(50).UnixMilli()},
			{Offset: b, UnixMS: at(51.5).UnixMilli()},
			{Offset: c, UnixMS: at(52.4).UnixMilli()},
			{Offset: d, UnixMS: at(57.5).UnixMilli()},
		}
	}
	return f
}

// eventAt finds the first event whose data contains s (code o) or whose
// label contains s (code m).
func eventAt(t *testing.T, evs []castEvent, code, s string) float64 {
	t.Helper()
	for _, e := range evs {
		if e.code == code && strings.Contains(e.data, s) {
			return e.t
		}
	}
	t.Fatalf("no %s event containing %q in %+v", code, s, evs)
	return 0
}

func TestMarkersFollowTheirOwnTime(t *testing.T) {
	for _, recorded := range []bool{true, false} {
		name := "reconstructed"
		if recorded {
			name = "recorded"
		}
		t.Run(name, func(t *testing.T) {
			in := reviewSession(recorded).input(t)
			out, st := run(t, in, Options{Format: FormatCast, To: -1, IdleLimit: 2 * time.Second})
			_, evs := validateCast(t, out)
			for _, e := range evs {
				t.Logf("%8.3f %s %q", e.t, e.code, e.data)
			}
			prompt := eventAt(t, evs, "o", "Password: ")
			sent := eventAt(t, evs, "m", "input sent")
			resp := eventAt(t, evs, "o", "ok")
			cmd3 := eventAt(t, evs, "m", "echo three")
			echo3 := eventAt(t, evs, "o", "echo three")
			note := eventAt(t, evs, "m", "the api key")
			killed := eventAt(t, evs, "m", "killed")

			// The send sits between the prompt and the response it caused.
			if !(prompt <= sent && sent <= resp) {
				t.Errorf("input marker %.3f not between prompt %.3f and response %.3f", sent, prompt, resp)
			}
			// A command's marker comes with its own echo, not before the idle gap.
			if d := echo3 - cmd3; d < 0 || d > 0.1 {
				t.Errorf("command marker %.3f vs its echo %.3f (gap %.3f)", cmd3, echo3, d)
			}
			if cmd3 < resp {
				t.Errorf("command marker %.3f before the earlier response %.3f", cmd3, resp)
			}
			// Notes after the last output are present, masked, and after it.
			last := 0.0
			for _, e := range evs {
				if e.code == "o" {
					last = e.t
				}
			}
			if !(note >= last && killed >= note) {
				t.Errorf("closing notes at %.3f/%.3f, last output %.3f", note, killed, last)
			}
			if bytes.Contains(out, []byte("noteSECRET")) {
				t.Error("note secret not masked")
			}
			if st.Markers != 5 || float64(st.DurationMS)/1000 < killed-1e-9 {
				t.Errorf("markers %d duration %d ms (killed at %.3f)", st.Markers, st.DurationMS, killed)
			}
			if recorded {
				// Wall-clock gaps survive where under the idle limit: the
				// answer came 0.887 s after the prompt.
				if d := sent - prompt; d < 0.85 || d > 0.9 {
					t.Errorf("send %.3f s after the prompt, want 0.887", d)
				}
			}
		})
	}
}

// The HTML list carries the closing note too, masked, and its duration
// reaches it.
func TestHTMLHasClosingNote(t *testing.T) {
	in := reviewSession(true).input(t)
	out, st := run(t, in, Options{Format: FormatHTML, To: -1, IdleLimit: 2 * time.Second})
	page := string(out)
	if !strings.Contains(page, "the api key is") || strings.Contains(page, "noteSECRET") {
		t.Fatal("closing note missing or unmasked")
	}
	if st.Markers != 5 {
		t.Errorf("markers %d", st.Markers)
	}
}

// Offset-less events belong to the command they follow: with --cmd on the
// last command the closing notes come along; with --cmd on an earlier one
// they do not.
func TestOffsetlessEventsInRange(t *testing.T) {
	f := reviewSession(false)
	in := f.input(t)
	var a, c int64
	for _, ev := range f.events {
		if ev.Type == core.EvCmdStart && ev.CmdID == 2 {
			a = ev.Offset
		}
		if ev.Type == core.EvCmdStart && ev.CmdID == 3 {
			c = ev.Offset
		}
	}
	markers := func(from, to int64) string {
		out, _ := run(t, in, Options{Format: FormatCast, From: from, To: to})
		_, evs := validateCast(t, out)
		var ls []string
		for _, e := range evs {
			if e.code == "m" {
				ls = append(ls, e.data)
			}
		}
		return strings.Join(ls, "|")
	}
	if got := markers(a, c); strings.Contains(got, "note") || !strings.Contains(got, "input sent") || strings.Contains(got, "echo three") {
		t.Errorf("command 2 range markers: %s", got)
	}
	if got := markers(c, -1); !strings.Contains(got, "the api key") || !strings.Contains(got, "killed") || strings.Contains(got, "sudo") {
		t.Errorf("command 3 range markers: %s", got)
	}
}
