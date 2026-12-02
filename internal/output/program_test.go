package output

import (
	"bytes"
	"strings"
	"testing"

	"github.com/treeleaves30760/pairmux/internal/core"
)

func TestProgramFieldsJSONAndHuman(t *testing.T) {
	var buf bytes.Buffer
	Emit(&buf, true, Envelope{OK: true, Status: "running", Terminal: "w", Pid: 42, Cols: 120, Rows: 40})
	if got := buf.String(); !strings.Contains(got, `"pid":42,"cols":120,"rows":40`) || strings.Contains(got, `"exit"`) {
		t.Fatalf("live JSON = %s", got)
	}
	buf.Reset()
	sig := core.Exit{Signal: "HUP"}
	Emit(&buf, true, Envelope{OK: true, Status: "dead", Terminal: "w", Exit: &sig})
	if got := buf.String(); !strings.Contains(got, `"exit":{"signal":"HUP"}`) || strings.Contains(got, `"pid"`) {
		t.Fatalf("dead JSON = %s", got)
	}
	buf.Reset()
	Emit(&buf, false, Envelope{OK: true, Status: "running", Terminal: "w", Mode: "sentinel", Pid: 42, Cols: 120, Rows: 40})
	if got := buf.String(); !strings.HasPrefix(got, "running  terminal=w  mode=sentinel  pid=42  size=120x40\n") {
		t.Fatalf("live human = %q", got)
	}
	buf.Reset()
	code := core.ExitCode(1)
	Emit(&buf, false, Envelope{OK: true, Status: "ok", Terminals: []TerminalRow{
		{Name: "a", Status: "dead", Mode: "sentinel", Exit: &code},
		{Name: "b", Status: "dead", Mode: "sentinel", Exit: &sig},
	}})
	if got := buf.String(); !strings.Contains(got, "[exit=1]") || !strings.Contains(got, "[signal=HUP]") {
		t.Fatalf("ls human = %q", got)
	}
}

// held is reported only while true: "held":true in JSON (new, peek, ls rows),
// " held" on the status line and "[held]" on an ls row; omitted otherwise.
func TestHeldField(t *testing.T) {
	var buf bytes.Buffer
	Emit(&buf, true, Envelope{OK: true, Status: "running", Terminal: "w", Pid: 42, Cols: 120, Rows: 40, Held: true})
	if got := buf.String(); !strings.Contains(got, `"held":true`) {
		t.Fatalf("held JSON = %s", got)
	}
	buf.Reset()
	Emit(&buf, true, Envelope{OK: true, Status: "running", Terminal: "w", Pid: 42})
	if got := buf.String(); strings.Contains(got, `"held"`) {
		t.Fatalf("released JSON = %s", got)
	}
	buf.Reset()
	Emit(&buf, false, Envelope{OK: true, Status: "running", Terminal: "w", Mode: "sentinel", Pid: 42, Cols: 120, Rows: 40, Held: true})
	if got := buf.String(); !strings.HasPrefix(got, "running  terminal=w  mode=sentinel  pid=42  size=120x40  held\n") {
		t.Fatalf("held human = %q", got)
	}
	buf.Reset()
	Emit(&buf, true, Envelope{OK: true, Status: "ok", Terminals: []TerminalRow{{Name: "a", Status: "running", Held: true}, {Name: "b", Status: "running"}}})
	if got := buf.String(); strings.Count(got, `"held":true`) != 1 {
		t.Fatalf("ls JSON = %s", got)
	}
	buf.Reset()
	Emit(&buf, false, Envelope{OK: true, Status: "ok", Terminals: []TerminalRow{{Name: "a", Status: "running", Held: true}, {Name: "b", Status: "running"}}})
	if got := buf.String(); strings.Count(got, "[held]") != 1 {
		t.Fatalf("ls human = %q", got)
	}
}
