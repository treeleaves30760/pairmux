package output

import (
	"bytes"
	"strings"
	"testing"
)

// TestNotifiedGolden pins the additive notified field wait --notify carries.
func TestNotifiedGolden(t *testing.T) {
	var buf bytes.Buffer
	Emit(&buf, true, Envelope{
		OK: true, Status: "human-done", Terminal: "review", Output: "approved",
		Notified: []Delivery{
			{Target: "desktop", Status: "sent"},
			{Target: "ntfy https://ntfy.sh", Status: "failed", Detail: "HTTP 403"},
		},
		Next: []string{"pairmux peek review"},
	})
	want := `{"schema":"pairmux.v1","ok":true,"status":"human-done","terminal":"review","output":"approved",` +
		`"notified":[{"target":"desktop","status":"sent"},{"target":"ntfy https://ntfy.sh","status":"failed","detail":"HTTP 403"}],` +
		`"next":["pairmux peek review"]}` + "\n"
	if got := buf.String(); got != want {
		t.Fatalf("notified JSON mismatch\n got: %s\nwant: %s", got, want)
	}

	buf.Reset()
	Emit(&buf, false, Envelope{OK: true, Status: "sent", Notified: []Delivery{
		{Target: "desktop", Status: "sent"},
		{Target: "cmd", Status: "failed", Detail: "command exited with status 1"},
	}})
	for _, sub := range []string{"notified:\n", "  sent     desktop\n", "  failed   cmd  (command exited with status 1)\n"} {
		if !strings.Contains(buf.String(), sub) {
			t.Fatalf("human notified block missing %q in:\n%s", sub, buf.String())
		}
	}
}
