//go:build integration

package integration

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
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

func mcpCommand(e tenv, args ...string) *exec.Cmd {
	cmd := exec.Command(binPath, append([]string{"mcp", "serve"}, args...)...)
	cmd.Env = append(os.Environ(), "PAIRMUX_STATE_DIR="+e.state, "PAIRMUX_SOCKET="+e.socket, "HOME="+e.home,
		"PAIRMUX_BACKEND="+itBackend)
	if e.tmuxTmp != "" {
		cmd.Env = append(cmd.Env, runtimeRootEnv(e)...)
	}
	return cmd
}

func startMCP(t *testing.T, e tenv, args ...string) *mcpClient {
	t.Helper()
	cmd := mcpCommand(e, args...)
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
