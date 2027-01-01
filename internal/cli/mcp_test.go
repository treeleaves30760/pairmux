package cli

import (
	"bytes"
	"os"
	"testing"

	"github.com/treeleaves30760/pairmux/internal/backend"
	"github.com/treeleaves30760/pairmux/internal/mux"
	"github.com/treeleaves30760/pairmux/internal/output"
)

func TestMCPServeIsOnlySupportedMCPCommand(t *testing.T) {
	for _, args := range [][]string{nil, {"http"}, {"serve", "extra"}, {"serve", "--layer"}, {"--layer", "a"}, {"serve", "--other", "a"}} {
		var buf bytes.Buffer
		ctx := newTestCtx(&buf, true)
		if rc := ctx.cmdMCP(args); rc != 2 {
			t.Errorf("cmdMCP(%v) rc = %d, want 2", args, rc)
			continue
		}
		envelope := decode(t, &buf)
		if envelope.OK || envelope.Error == nil || envelope.Error.Code != output.CodeBadArgs {
			t.Errorf("cmdMCP(%v) envelope = %+v", args, envelope)
		}
	}
}

func TestDispatchRoutesMCP(t *testing.T) {
	var buf bytes.Buffer
	ctx := newTestCtx(&buf, true)
	if rc := ctx.dispatch([]string{"mcp", "http"}); rc != 2 {
		t.Fatalf("rc = %d, want 2", rc)
	}
	if envelope := decode(t, &buf); envelope.Error == nil || envelope.Error.Code != output.CodeBadArgs {
		t.Errorf("envelope = %+v", envelope)
	}
}

func TestIsPairmuxServeWithALayer(t *testing.T) {
	for _, tt := range []struct {
		args []string
		want bool
	}{
		{[]string{"mcp", "serve"}, true},
		{[]string{"mcp", "serve", "--layer", "trainer"}, true},
		{[]string{"mcp", "serve", "--layer=trainer"}, true},
		{[]string{"mcp", "serve", "extra"}, false},
		{[]string{"mcp", "serve", "--other", "x"}, false},
		{[]string{"mcp"}, false},
		{[]string{"ls", "mcp"}, false},
	} {
		if got := isPairmuxServe("/usr/local/bin/pairmux", tt.args); got != tt.want {
			t.Errorf("isPairmuxServe(%v) = %v, want %v", tt.args, got, tt.want)
		}
	}
}

func TestTUINamesTheLayerNoTerminalShows(t *testing.T) {
	a := &tuiApp{}
	top := treeNode{Path: "trainer/train", Layer: "trainer"}
	top.Term.Name = "train"
	below := treeNode{Path: "trainer/train/sub", Depth: 1}
	below.Term.Name = "sub"
	if got := a.rowName(top) + " " + a.rowName(below); got != "trainer/train sub" {
		t.Errorf("rows read %q", got)
	}
	a.filter = "s"
	if got := a.rowName(below); got != "trainer/train/sub" {
		t.Errorf("under a filter the row reads %q", got)
	}
}

// The tool calls of a client with a layer must all use the parent's backend,
// and must not report as the terminal the server was started in.
func TestNamedLayerEnvironment(t *testing.T) {
	for _, k := range []string{"PAIRMUX_SOCKET", ScopeEnv, backend.Env} {
		t.Setenv(k, "")
	}
	t.Setenv(OwnerSocketEnv, "top")
	t.Setenv(NameEnv, "lead")
	c := &Ctx{StateDir: t.TempDir(), Mux: backend.OpenKind(mux.BackendBuiltin, "top-lead")}
	if err := c.enterNamedLayer("kt"); err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]string{
		"PAIRMUX_SOCKET": "top-lead.kt.layer", ScopeEnv: "top-lead.kt.layer", backend.Env: mux.BackendBuiltin,
		OwnerSocketEnv: "", NameEnv: "",
	} {
		if got := os.Getenv(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
}
