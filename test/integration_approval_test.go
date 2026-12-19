//go:build integration

package integration

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/mcpserver"
	"github.com/treeleaves30760/pairmux/internal/output"
	"github.com/treeleaves30760/pairmux/internal/pty"
)

// approvalTestPolicy holds back anything mentioning approve-me, so the test
// commands are harmless however the gate behaves.
const approvalTestPolicy = "ask \\bapprove-me\\b  #integration test rule\n"

// withApprovalPolicy writes the test policy and points this process (and so
// every pmx child, which inherits os.Environ) at it.
func withApprovalPolicy(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "policy")
	if err := os.WriteFile(path, []byte(approvalTestPolicy), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PAIRMUX_POLICY", path)
	return path
}

// humanEnv is the environment of a person's shell for e: pmx's variables, and
// none of the markers that make approve refuse (an agent's tool shell, the
// inside of a pairmux terminal) — the test itself may run under an agent.
func humanEnv(e tenv) []string {
	drop := map[string]bool{"PAIRMUX_SCOPE": true, "PAIRMUX_NAME": true, "PAIRMUX_OWNER_SOCKET": true,
		"CLAUDECODE": true, "CODEX_SANDBOX": true, "CODEX_SANDBOX_NETWORK_DISABLED": true, "GEMINI_CLI": true, "OPENCODE": true}
	var env []string
	for _, kv := range os.Environ() {
		if k, _, _ := strings.Cut(kv, "="); !drop[k] {
			env = append(env, kv)
		}
	}
	env = append(env, "PAIRMUX_STATE_DIR="+e.state, "PAIRMUX_SOCKET="+e.socket, "HOME="+e.home,
		"PAIRMUX_BACKEND="+itBackend)
	if e.tmuxTmp != "" {
		env = append(env, runtimeRootEnv(e)...)
	}
	return env
}

// pmxAtTerminal runs pairmux the way a person does: on a terminal of its own,
// with a clean environment. It returns the JSON envelope it printed.
func pmxAtTerminal(t *testing.T, e tenv, args ...string) output.Envelope {
	t.Helper()
	p, err := pty.Start(pty.Options{Argv: append([]string{binPath, "--json"}, args...), Env: humanEnv(e), Cols: 400, Rows: 50})
	if err != nil {
		t.Fatalf("start %v on a pty: %v", args, err)
	}
	defer p.Close()
	done := make(chan []byte, 1)
	go func() {
		b, _ := io.ReadAll(p)
		done <- b
	}()
	var out []byte
	select {
	case out = <-done:
	case <-time.After(20 * time.Second):
		_ = p.Kill()
		t.Fatalf("%v on a pty did not finish", args)
	}
	_, _ = p.Wait()
	for _, line := range strings.Split(string(out), "\n") {
		if i := strings.Index(line, `{"schema"`); i >= 0 {
			var env output.Envelope
			if err := json.Unmarshal([]byte(strings.TrimSpace(line[i:])), &env); err == nil {
				return env
			}
		}
	}
	t.Fatalf("%v printed no envelope: %q", args, out)
	return output.Envelope{}
}

func countStarts(evs []core.Event) int {
	n := 0
	for _, ev := range evs {
		if ev.Type == core.EvCmdStart {
			n++
		}
	}
	return n
}

// TestApprovalApproveLoop is the whole approve path on a real terminal: a
// gated run is held without typing anything, the agent's wait --human blocks,
// a person approves, and the wait wakes with the command's own result.
func TestApprovalApproveLoop(t *testing.T) {
	e := newEnv(t, bashShell)
	withApprovalPolicy(t)
	pmx(t, e, "new", "--name", "t1")

	const cmd = "echo approve-me; sleep 0.5; echo finished-$((40+2))"
	env, code := pmx(t, e, "run", "t1", cmd)
	if code != 0 || !env.OK || env.Status != "pending-approval" || env.Approval == nil {
		t.Fatalf("gated run: code=%d env=%+v", code, env)
	}
	if env.Approval.Command != cmd || env.Approval.Kind != "run" || env.Approval.Reason != "integration test rule" {
		t.Fatalf("approval = %+v", env.Approval)
	}
	if countStarts(readEvents(t, e, "t1")) != 0 {
		t.Fatal("a held-back command was recorded as started")
	}
	time.Sleep(300 * time.Millisecond)
	if peek, _ := pmx(t, e, "peek", "t1"); strings.Contains(peek.Output, "finished-42") || peek.Status != "idle" {
		t.Fatalf("a held-back command reached the terminal: %+v", peek)
	}

	// Nothing else is typed while it is pending.
	if busy, code := pmx(t, e, "run", "t1", "echo other"); code != 1 || busy.Error == nil || busy.Error.Code != output.CodeBusy {
		t.Fatalf("run while pending: code=%d env=%+v", code, busy)
	}
	for _, flags := range [][]string{{"--enter"}, {"--text", "", "--enter"}, {"--key", "Enter"}, {"--key", "KPEnter"}, {"--key", "C-m"}, {"--key", "C-j"}} {
		busy, code := pmx(t, e, append([]string{"send", "t1"}, flags...)...)
		if code != 1 || busy.Error == nil || busy.Error.Code != output.CodeBusy {
			t.Fatalf("submit while pending %v: code=%d env=%+v", flags, code, busy)
		}
	}
	listed, _ := pmx(t, e, "ls")
	if len(listed.Terminals) != 1 || listed.Terminals[0].Approval == nil || listed.Terminals[0].Approval.Command != cmd {
		t.Fatalf("ls does not show the pending approval: %+v", listed.Terminals)
	}

	// An agent cannot approve: no terminal on stdin, and an agent marker.
	if refused, code := pmx(t, e, "approve", "t1"); code != 1 || refused.Error == nil || refused.Error.Code != output.CodeHumanOnly {
		t.Fatalf("approve from a pipe: code=%d env=%+v", code, refused)
	}

	collect := pmxAsync(t, e, "wait", "t1", "--human", "--timeout", "30s")
	time.Sleep(700 * time.Millisecond) // let the wait arm before the decision lands

	approved := pmxAtTerminal(t, e, "approve", "t1", "--id", env.Approval.ID)
	if !approved.OK || approved.Status != "approved" || approved.Approval == nil || approved.Approval.CmdID != 1 {
		t.Fatalf("approve: %+v", approved)
	}

	woke, _ := collect()
	if woke.Status != "done" || woke.ExitCode == nil || *woke.ExitCode != 0 || !strings.Contains(woke.Output, "finished-42") {
		t.Fatalf("wait after approve: %+v", woke)
	}
	if len(woke.Notes) != 1 || !strings.HasPrefix(woke.Notes[0], "approved") {
		t.Fatalf("wait after approve carries no decision note: %+v", woke.Notes)
	}
	full, _ := pmx(t, e, "log", "t1", "--cmd", "1")
	if !strings.Contains(full.Output, "finished-42") {
		t.Fatalf("log --cmd 1 = %+v", full)
	}
	// The terminal is ordinary again.
	if next, _ := pmx(t, e, "run", "t1", "echo after-$((1+1))"); next.Status != "done" || !strings.Contains(next.Output, "after-2") {
		t.Fatalf("run after approval: %+v", next)
	}
	if again := pmxAtTerminal(t, e, "approve", "t1"); again.OK {
		t.Fatalf("a second approve found something to run: %+v", again)
	}
}

// TestApprovalDenyLoop: deny delivers the reason to the waiting agent, and the
// command is never typed.
func TestApprovalDenyLoop(t *testing.T) {
	e := newEnv(t, bashShell)
	withApprovalPolicy(t)
	pmx(t, e, "new", "--name", "t1")

	env, _ := pmx(t, e, "run", "t1", "echo approve-me denied-path")
	if env.Status != "pending-approval" {
		t.Fatalf("gated run: %+v", env)
	}
	collect := pmxAsync(t, e, "wait", "t1", "--human", "--timeout", "30s")
	time.Sleep(700 * time.Millisecond)

	// A person's deny: humanEnv drops the agent markers the test runner may carry.
	denied, code := pmxWithEnv(t, humanEnv(e), "deny", "t1", "use", "the", "staging", "db")
	if code != 0 || denied.Status != "denied" {
		t.Fatalf("deny: code=%d env=%+v", code, denied)
	}
	woke, _ := collect()
	if woke.Status != "denied" || !strings.Contains(woke.Output, "use the staging db") ||
		len(woke.Next) == 0 || !strings.Contains(woke.Next[0], "do NOT retry") {
		t.Fatalf("wait after deny: %+v", woke)
	}
	if countStarts(readEvents(t, e, "t1")) != 0 {
		t.Fatal("a denied command was started")
	}
	if peek, _ := pmx(t, e, "peek", "t1"); strings.Contains(peek.Output, "denied-path") {
		t.Fatalf("a denied command reached the terminal: %q", peek.Output)
	}
	if ok, _ := pmx(t, e, "run", "t1", "echo free-again"); ok.Status != "done" {
		t.Fatalf("run after deny: %+v", ok)
	}
}

// pmxWithEnv runs pairmux with exactly env (no pty) and parses its envelope.
func pmxWithEnv(t *testing.T, env []string, args ...string) (output.Envelope, int) {
	t.Helper()
	cmd := exec.Command(binPath, append([]string{"--json"}, args...)...)
	cmd.Env = env
	out, err := cmd.Output()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatalf("exec %v: %v", args, err)
	}
	var e output.Envelope
	if err := json.Unmarshal([]byte(strings.TrimSpace(string(out))), &e); err != nil {
		t.Fatalf("bad JSON from %v: %v (%q)", args, err, out)
	}
	return e, code
}

// TestApprovalWithdrawnByAgent: a deny from an agent context is recorded and
// reported as a withdrawal, never as a human's denial, and ls and events agree
// that the request is gone.
func TestApprovalWithdrawnByAgent(t *testing.T) {
	e := newEnv(t, bashShell)
	withApprovalPolicy(t)
	pmx(t, e, "new", "--name", "t1")

	if env, _ := pmx(t, e, "run", "t1", "echo approve-me withdrawn-path"); env.Status != "pending-approval" {
		t.Fatalf("gated run: %+v", env)
	}
	collectWait := pmxAsync(t, e, "wait", "t1", "--human", "--timeout", "30s")
	collectEvents := pmxAsync(t, e, "events", "--wait", "--timeout", "30s")
	time.Sleep(1500 * time.Millisecond) // both armed; events takes its baseline listing

	agent := append(humanEnv(e), "CLAUDECODE=1")
	withdrawn, code := pmxWithEnv(t, agent, "deny", "t1", "not", "needed", "any", "more")
	if code != 0 || withdrawn.Status != "withdrawn" || !strings.HasPrefix(withdrawn.Output, "withdrawn by an agent") {
		t.Fatalf("agent deny: code=%d env=%+v", code, withdrawn)
	}
	woke, _ := collectWait()
	if woke.Status != "withdrawn" || !strings.Contains(woke.Output, "not needed any more") ||
		len(woke.Next) == 0 || !strings.Contains(woke.Next[0], "not refused by the human") {
		t.Fatalf("wait after withdrawal: %+v", woke)
	}
	var decision string
	for _, ev := range readEvents(t, e, "t1") {
		if ev.Decision != "" {
			decision = ev.Decision
		}
	}
	if decision != "withdrawn" {
		t.Fatalf("journal decision = %q, want withdrawn", decision)
	}
	listed, _ := pmx(t, e, "ls")
	if len(listed.Terminals) != 1 || listed.Terminals[0].Approval != nil {
		t.Fatalf("ls still shows the withdrawn request: %+v", listed.Terminals)
	}
	changed, _ := collectEvents()
	found := false
	for _, ev := range changed.Events {
		if ev.Path == "t1" && ev.Terminal != nil && ev.Terminal.Approval == nil {
			for _, c := range ev.Changes {
				found = found || c == "approval"
			}
		}
	}
	if changed.Status != "changed" || !found {
		t.Fatalf("events --wait did not report the request going away: %+v", changed)
	}
}

// TestApprovalAppliesThroughMCP: the MCP tools run the same CLI, so a gated
// command sent through pairmux_run is held exactly like one from the shell.
func TestApprovalAppliesThroughMCP(t *testing.T) {
	e := newEnv(t, bashShell)
	withApprovalPolicy(t)
	pmx(t, e, "new", "--name", "t1")

	cmd := exec.Command(binPath, "mcp", "serve")
	cmd.Env = append(os.Environ(), "PAIRMUX_STATE_DIR="+e.state, "PAIRMUX_SOCKET="+e.socket, "HOME="+e.home,
		"PAIRMUX_BACKEND="+itBackend)
	if e.tmuxTmp != "" {
		cmd.Env = append(cmd.Env, runtimeRootEnv(e)...)
	}
	stdin, _ := cmd.StdinPipe()
	stdout, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stdin.Close(); _ = cmd.Wait() }()
	send := func(msg map[string]any) {
		b, _ := json.Marshal(msg)
		fmt.Fprintf(stdin, "%s\n", b)
	}
	lines := bufio.NewScanner(stdout)
	lines.Buffer(make([]byte, 1<<20), 1<<20)
	readID := func(id int) map[string]any {
		deadline := time.Now().Add(30 * time.Second)
		for time.Now().Before(deadline) && lines.Scan() {
			var m map[string]any
			if json.Unmarshal(lines.Bytes(), &m) == nil && m["id"] == float64(id) {
				return m
			}
		}
		t.Fatalf("no MCP response %d", id)
		return nil
	}
	send(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{
		"protocolVersion": mcpserver.ProtocolVersion, "capabilities": map[string]any{},
		"clientInfo": map[string]any{"name": "it", "version": "1"}}})
	readID(1)
	send(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized", "params": map[string]any{}})
	send(map[string]any{"jsonrpc": "2.0", "id": 2, "method": "tools/call", "params": map[string]any{
		"name": "pairmux_run", "arguments": map[string]any{"terminal": "t1", "command": "echo approve-me via-mcp"}}})
	resp := readID(2)
	result, _ := resp["result"].(map[string]any)
	sc, _ := result["structuredContent"].(map[string]any)
	if sc["status"] != "pending-approval" {
		t.Fatalf("pairmux_run of a gated command = %v", resp)
	}
	if countStarts(readEvents(t, e, "t1")) != 0 {
		t.Fatal("the MCP path typed a held-back command")
	}
	listed, _ := pmx(t, e, "ls")
	if len(listed.Terminals) != 1 || listed.Terminals[0].Approval == nil {
		t.Fatalf("ls after MCP run: %+v", listed.Terminals)
	}
}

// TestApprovalNotifySummonsForTheDecision: the pending-approval reply's own
// next step, wait --human --notify, pushes to the off-desk target; the push
// says an approval is waiting and how to decide, and never quotes the command.
func TestApprovalNotifySummonsForTheDecision(t *testing.T) {
	e := newEnv(t, bashShell)
	withApprovalPolicy(t)
	bodies := make(chan []byte, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		bodies <- b
	}))
	defer srv.Close()
	conf := filepath.Join(e.home, ".config", "pairmux", "notify.conf")
	if err := os.MkdirAll(filepath.Dir(conf), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(conf, []byte("webhook+"+srv.URL+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	pmx(t, e, "new", "--name", "t1")
	const cmd = "echo approve-me secret-cmd-text"
	if env, _ := pmx(t, e, "run", "t1", cmd); env.Status != "pending-approval" ||
		!strings.Contains(strings.Join(env.Next, "\n"), "--human --notify") {
		t.Fatalf("gated run: %+v", env)
	}
	env, code := pmx(t, e, "wait", "t1", "--human", "--notify", "--timeout", "3s")
	if code != 0 || env.Status != "timeout" {
		t.Fatalf("wait --human --notify: code=%d env=%+v", code, env)
	}
	var b []byte
	select {
	case b = <-bodies:
	case <-time.After(5 * time.Second):
		t.Fatal("no push received")
	}
	var payload struct {
		Title   string `json:"title"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(b, &payload); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(payload.Message, "waiting for your approval") ||
		!strings.Contains(payload.Message, " approve t1 (or deny)") ||
		!strings.Contains(payload.Message, " attach t1") ||
		strings.Contains(string(b), "secret-cmd-text") || strings.Contains(string(b), "approve-me") {
		t.Fatalf("push = %s", b)
	}
}

// A held byte send must not reach the shell until a human approves it. The
// shell expands the arithmetic only after it receives the original CR.
func TestApprovalHexSend(t *testing.T) {
	e := newEnv(t, bashShell)
	withApprovalPolicy(t)
	pmx1(t, e, "new", "--name", "t1")
	const cmd = "echo approve-me-$((40+2))"
	env, code := pmx(t, e, "send", "t1", "--hex", fmt.Sprintf("%x", cmd), "0d")
	if code != 0 || env.Status != "pending-approval" || env.Approval == nil || env.Approval.Command != cmd || !env.Approval.Submits || !strings.Contains(env.Approval.Input, `\r`) {
		t.Fatalf("held hex: %d %+v", code, env)
	}
	if peek, _ := pmx(t, e, "peek", "t1"); strings.Contains(peek.Output, "approve-me") {
		t.Fatalf("held input reached the shell: %q", peek.Output)
	}
	if approved := pmxAtTerminal(t, e, "approve", "t1", "--id", env.Approval.ID); approved.Status != "approved" {
		t.Fatalf("approve: %+v", approved)
	}
	if woke, _ := pmx(t, e, "wait", "t1", "--human", "--timeout", "3s"); woke.Status != "approved" {
		t.Fatalf("lost the send decision: %+v", woke)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		peek, _ := pmx(t, e, "peek", "t1")
		if strings.Contains(peek.Output, "approve-me-42") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("approved bytes were not submitted: %q", peek.Output)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestApprovalHexViews(t *testing.T) {
	e := newEnv(t, bashShell)
	if err := os.WriteFile(withApprovalPolicy(t), []byte("ask ^echo approve-me$\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	pmx1(t, e, "new", "--name", "t1")
	for _, prefix := range []string{"\x1b", "\x9bC", "\u009bC", "x\x17"} {
		raw := prefix + "echo approve-me\r"
		env, code := pmx(t, e, "send", "t1", "--hex", fmt.Sprintf("%x", raw))
		if code != 0 || env.Status != "pending-approval" || env.Approval == nil {
			t.Fatalf("input %q: %d %+v", raw, code, env)
		}
		if denied, code := pmxWithEnv(t, humanEnv(e), "deny", "t1", "--id", env.Approval.ID); code != 0 || denied.Status != "denied" {
			t.Fatalf("deny: %d %+v", code, denied)
		}
	}
}
