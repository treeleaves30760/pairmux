//go:build integration && !windows

package integration

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/treeleaves30760/pairmux/internal/mcpserver"
)

// mcpClient is one MCP client of a real `pairmux mcp serve` process.
type mcpClient struct {
	t     *testing.T
	in    io.WriteCloser
	out   *bufio.Scanner
	id    int
	close func()
}

func startMCP(t *testing.T, e tenv, args ...string) *mcpClient {
	t.Helper()
	cmd := exec.Command(binPath, append([]string{"mcp", "serve"}, args...)...)
	cmd.Env = append(os.Environ(), "PAIRMUX_STATE_DIR="+e.state, "PAIRMUX_SOCKET="+e.socket, "HOME="+e.home,
		"PAIRMUX_BACKEND="+itBackend)
	if e.tmuxTmp != "" {
		cmd.Env = append(cmd.Env, runtimeRootEnv(e)...)
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	m := &mcpClient{t: t, in: stdin, out: bufio.NewScanner(stdout)}
	m.out.Buffer(make([]byte, 1<<20), 1<<20)
	closed := false
	m.close = func() {
		if !closed {
			closed = true
			_ = stdin.Close()
			_ = cmd.Wait()
		}
	}
	t.Cleanup(m.close)
	m.request("initialize", map[string]any{"protocolVersion": mcpserver.ProtocolVersion,
		"capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "it", "version": "1"}})
	m.send(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized", "params": map[string]any{}})
	return m
}

func (m *mcpClient) send(msg map[string]any) {
	m.t.Helper()
	b, err := json.Marshal(msg)
	if err != nil {
		m.t.Fatal(err)
	}
	if _, err := fmt.Fprintf(m.in, "%s\n", b); err != nil {
		m.t.Fatal(err)
	}
}

func (m *mcpClient) request(method string, params map[string]any) map[string]any {
	m.t.Helper()
	m.id++
	m.send(map[string]any{"jsonrpc": "2.0", "id": m.id, "method": method, "params": params})
	for m.out.Scan() {
		var msg map[string]any
		if json.Unmarshal(m.out.Bytes(), &msg) == nil && msg["id"] == float64(m.id) {
			return msg
		}
	}
	m.t.Fatalf("no MCP response to %s: %v", method, m.out.Err())
	return nil
}

func (m *mcpClient) call(tool string, args map[string]any) map[string]any {
	m.t.Helper()
	return m.request("tools/call", map[string]any{"name": tool, "arguments": args})
}

// envelope is the pairmux.v1 reply of a tool call, as JSON text to search in.
func (m *mcpClient) envelope(tool string, args map[string]any) string {
	m.t.Helper()
	result, _ := m.call(tool, args)["result"].(map[string]any)
	b, err := json.Marshal(result["structuredContent"])
	if err != nil {
		m.t.Fatal(err)
	}
	return string(b)
}

// TestMCPServeLayer: two MCP clients with a layer each cannot reach the
// person's terminals or each other's, keep theirs over a restart of the
// server, and the person reaches both from the top.
func TestMCPServeLayer(t *testing.T) {
	e := newEnv(t, bashShell)
	pmx1(t, e, "new", "--name", "mine")
	pmx1(t, e, "new", "--name", "writer/home") // the person opens this layer first
	if tree := pmx1(t, e, "ls", "--tree").Terminals; len(tree) != 2 || tree[1].Path != "writer/home" {
		t.Fatalf("ls --tree after opening a layer by path: %+v", tree)
	}
	a, b := startMCP(t, e, "--layer", "trainer"), startMCP(t, e, "--layer", "writer")
	defer pmx(t, e, "kill", "writer")
	defer pmx(t, e, "kill", "trainer")

	want := func(what, got, part string) {
		t.Helper()
		if !strings.Contains(got, part) {
			t.Fatalf("%s: no %q in %s", what, part, got)
		}
	}
	for _, m := range []*mcpClient{a, b} {
		want("new", m.envelope("pairmux_new", map[string]any{"name": "job"}), `"created"`)
	}
	want("run", a.envelope("pairmux_run", map[string]any{"terminal": "job", "command": "kept=by-the-shell"}), `"done"`)
	want("the person's terminal", a.envelope("pairmux_peek", map[string]any{"terminal": "mine"}), "E_NO_TERMINAL")
	want("the other client's", a.envelope("pairmux_peek", map[string]any{"terminal": "writer/job"}), "E_NO_TERMINAL")
	if tree := a.envelope("pairmux_ls", map[string]any{"tree": true}); strings.Contains(tree, "mine") || strings.Contains(tree, "writer") {
		t.Fatalf("a client lists what is not below it: %s", tree)
	}

	ls := pmx1(t, e, "ls")
	if len(ls.Terminals) != 1 || !strings.Contains(strings.Join(ls.Next, "\n"), "trainer, writer") {
		t.Fatalf("ls does not point at the layers: %+v", ls)
	}
	var paths []string
	for _, r := range pmx1(t, e, "ls", "--tree").Terminals {
		paths = append(paths, r.Path)
	}
	if got := strings.Join(paths, ","); got != "mine,trainer/job,writer/home,writer/job" {
		t.Fatalf("ls --tree paths = %s", got)
	}

	a.close()
	a = startMCP(t, e, "--layer", "trainer")
	want("after a restart", a.envelope("pairmux_run", map[string]any{"terminal": "job", "command": "echo kept=$kept"}), "kept=by-the-shell")
	out := a.envelope("pairmux_run", map[string]any{"terminal": "job", "command": binPath + " --json --socket " + e.socket + " ls"})
	want("up from its terminal", out, "E_SCOPE")

	kill := pmx1(t, e, "kill", "trainer")
	if kill.Status != "killed" || !strings.Contains(strings.Join(kill.Next, "\n"), "nested layer") {
		t.Fatalf("kill of a layer: %+v", kill)
	}
	if left := pmx1(t, e, "ls", "--tree").Terminals; len(left) != 3 {
		t.Fatalf("left after the kill: %+v", left)
	}
	want("prune", pmx1(t, e, "prune", "--dry-run").Output, "trainer/*")
	want("the other client", b.envelope("pairmux_ls", map[string]any{}), `"job"`)
}
