//go:build integration && !windows

package integration

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestMCPLayerLeavesClientMark: a client that ends what carries its mark does
// not reach into a layer that was open before it, and does into its own.
func TestMCPLayerLeavesClientMark(t *testing.T) {
	t.Setenv("KT_STARTED_AS", "the-client")
	e := newEnv(t, bashShell)
	opened := startMCP(t, e, "--layer", "own")
	defer pmx(t, e, "kill", "own")
	marked := func(m *mcpClient, name string) bool {
		t.Helper()
		m.envelope("pairmux_new", map[string]any{"name": name})
		out := m.envelope("pairmux_run", map[string]any{"terminal": name, "command": "echo \"<$KT_STARTED_AS>\""})
		if !strings.Contains(out, `"done"`) {
			t.Fatalf("run: %s", out)
		}
		return strings.Contains(out, "-client")
	}
	if !marked(opened, "first") {
		t.Error("the terminal that opened the layer lost the client's mark")
	}
	if err := os.Unsetenv("KT_STARTED_AS"); err != nil {
		t.Fatal(err)
	}
	pmx1(t, e, "new", "--name", "given/home")
	defer pmx(t, e, "kill", "given")
	t.Setenv("KT_STARTED_AS", "the-client")
	if marked(startMCP(t, e, "--layer", "given"), "job") {
		t.Error("a terminal in a layer that a person opened has the client's mark")
	}
	// A nested layer counts by itself, also while nothing runs in the one above.
	if err := os.Unsetenv("KT_STARTED_AS"); err != nil {
		t.Fatal(err)
	}
	pmx1(t, e, "new", "--name", "deep/jobs/home")
	defer pmx(t, e, "kill", "deep")
	t.Setenv("KT_STARTED_AS", "the-client")
	deep := startMCP(t, e, "--layer", "deep")
	if marked(deep, "jobs/one") || marked(deep, "jobs/one/two") {
		t.Error("a terminal below a nested layer that a person opened has the client's mark")
	}
	t.Setenv("KT_STARTED_AS", "another-client")
	if marked(startMCP(t, e, "--layer", "own"), "second") {
		t.Error("a terminal has the mark of a client that did not open the layer")
	}
}

// A person and a client open the same layer at the same moment. The server of one
// of them holds the terminals, and that one alone decides.
func TestMCPLayerOpenedTogether(t *testing.T) {
	e := newEnv(t, bashShell)
	for i := range 6 {
		layer := fmt.Sprintf("both%d", i)
		t.Setenv("KT_STARTED_AS", "the-client")
		theirs := pmxAsync(t, e, "mcp", "serve", "--layer", layer, "--", "new", "--name", "job")
		if err := os.Unsetenv("KT_STARTED_AS"); err != nil {
			t.Fatal(err)
		}
		mine := pmxAsync(t, e, "new", "--name", layer+"/home")
		theirs()
		mine()
		t.Setenv("KT_STARTED_AS", "the-client")
		pmx1(t, e, "mcp", "serve", "--layer", layer, "--", "new", "--name", "later")
		has := func(name string) string {
			return pmx1(t, e, "run", layer+"/"+name, "echo \"<$KT_STARTED_AS>\"").Output
		}
		if first, later := has("job"), has("later"); first != later {
			t.Errorf("the client's terminals differ: %s, then %s", first, later)
		}
		pmx(t, e, "kill", layer)
	}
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

// One command after -- runs as the client of the server would: in its layer, and
// with its limits.
func TestMCPServeOneCommand(t *testing.T) {
	e := newEnv(t, bashShell)
	pmx1(t, e, "new", "--name", "mine")
	pmx1(t, e, "new", "--name", "own/job")
	defer pmx(t, e, "kill", "own")
	reply := func(args ...string) string {
		t.Helper()
		env, _ := pmx(t, e, args...)
		b, err := json.Marshal(env)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	for _, layer := range [][]string{{"--layer", "own"}, {"-layer", "own"}, {"--layer=own"}} {
		as := func(args ...string) string {
			t.Helper()
			return reply(append(append(append([]string{"mcp", "serve"}, layer...), "--"), args...)...)
		}
		if out := as("ls"); !strings.Contains(out, `"job"`) || strings.Contains(out, `"mine"`) {
			t.Errorf("%v: ls: %s", layer, out)
		}
		if out := as("peek", "mine"); !strings.Contains(out, "E_NO_TERMINAL") {
			t.Errorf("%v: peek at a terminal above: %s", layer, out)
		}
		for _, args := range [][]string{{"--socket", "other", "ls"}, {"approve", "job"}, {"mcp", "serve"}, {"attach", "job"}, {"events"}, {"events", "--", "--wait"}, {"--", "mcp", "serve"}, {"--", "attach", "job"}, {"help"}, {"ls", "--help"}, {"version"}, {}} {
			if out := as(args...); !strings.Contains(out, `"ok":false`) {
				t.Errorf("%v: %v: %s", layer, args, out)
			}
		}
	}
	// An agent may take back what it asked for; the log never calls that a denial.
	policy := filepath.Join(t.TempDir(), "policy")
	if err := os.WriteFile(policy, []byte("ask deploy\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PAIRMUX_POLICY", policy)
	env, _ := pmx(t, e, "mcp", "serve", "--layer", "own", "--", "run", "job", "echo deploy")
	if env.Status != "pending-approval" || env.Approval == nil {
		t.Fatalf("a command that the policy holds: %+v", env)
	}
	// What an agent's shell exports, such as the one these tests may run in.
	for _, mark := range []string{"CLAUDECODE", "CODEX_SANDBOX", "CODEX_SANDBOX_NETWORK_DISABLED", "GEMINI_CLI", "OPENCODE"} {
		t.Setenv(mark, "")
	}
	if out := reply("mcp", "serve", "--", "deny", "own/job"); !strings.Contains(out, "needs --layer") {
		t.Errorf("deny by a client that is no agent: %s", out)
	}
	if env, _ := pmx(t, e, "mcp", "serve", "--layer", "own", "--", "deny", "job", "--id", env.Approval.ID); env.Status != "withdrawn" {
		t.Errorf("deny in the layer: %+v", env)
	}
	env2, _ := pmx(t, e, "wait", "own/job", "--note", "--until", "^withdrawn", "--timeout", "10s")
	if env2.Status != "withdrawn" || env2.Approval == nil || env2.Approval.ID != env.Approval.ID {
		t.Errorf("the note of the withdrawal: %+v", env2)
	}
	if out := reply("mcp", "serve", "--layer", "mine", "--", "ls"); !strings.Contains(out, `"ok":false`) {
		t.Errorf("a layer with the name of a terminal: %s", out)
	}
}
