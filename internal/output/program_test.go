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
