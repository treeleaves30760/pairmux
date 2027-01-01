//go:build integration && !windows

package integration

import (
	"strings"
	"testing"

	"github.com/treeleaves30760/pairmux/internal/output"
)

func treePaths(t *testing.T, e tenv) string {
	t.Helper()
	var paths []string
	for _, r := range pmx1(t, e, "ls", "--tree").Terminals {
		paths = append(paths, r.Path+"="+r.Status)
	}
	return strings.Join(paths, " ")
}

// TestLayersNoTerminalDrives: a layer opened by path, at any depth, is listed,
// is not pruned while anything below it runs, and goes with the kill of
// whatever it is under.
func TestLayersNoTerminalDrives(t *testing.T) {
	e := newEnv(t, bashShell)
	next := func(args ...string) string { return strings.Join(pmx1(t, e, args...).Next, "\n") }
	expect := func(what, want string) {
		t.Helper()
		if got := treePaths(t, e); got != want {
			t.Fatalf("%s: ls --tree = %q, want %q", what, got, want)
		}
	}
	pmx1(t, e, "new", "--name", "a/b/x") // nothing runs in a itself
	pmx1(t, e, "new", "--name", "c/home")
	pmx1(t, e, "new", "--name", "c/d/x")
	pmx1(t, e, "new", "--name", "term")
	pmx1(t, e, "new", "--name", "term/k/x")
	all := "term=idle term/k/x=idle a/b/x=idle c/home=idle c/d/x=idle"
	expect("opened", all)

	pmx1(t, e, "prune")
	expect("after a prune", all)

	if got := next("kill", "a"); !strings.Contains(got, "1 nested layer") {
		t.Errorf("kill a: %s", got)
	}
	if got := next("kill", "c"); !strings.Contains(got, "2 nested layer") {
		t.Errorf("kill c: %s", got)
	}
	if got := next("kill", "term"); !strings.Contains(got, "1 nested layer") {
		t.Errorf("kill term: %s", got)
	}
	for _, name := range []string{"a/b/x", "c/d/x", "term/k/x"} {
		if env := pmx1(t, e, "peek", name); env.Status == "idle" {
			t.Errorf("%s still runs after the kill above it", name)
		}
	}

	// A dead terminal of the same name does not hide the layer.
	expect("killed", "term=dead")
	pmx1(t, e, "new", "--name", "term/job")
	pmx1(t, e, "new", "--name", "lay/job")
	pmx1(t, e, "prune")
	expect("over a dead terminal", "term=dead term/job=idle lay/job=idle")

	// kill --all leaves the layers no terminal drives, and says so.
	pmx1(t, e, "new", "--name", "top")
	if got := next("kill", "--all", "--server"); !strings.Contains(got, "still running: the layer(s) lay") {
		t.Errorf("kill --all --server: %s", got)
	}
	pmx1(t, e, "kill", "term")
	pmx1(t, e, "kill", "lay")
}

// TestANameIsATerminalsOrALayers: the two are addressed alike, so neither may
// take a name the other has until it is pruned.
func TestANameIsATerminalsOrALayers(t *testing.T) {
	e := newEnv(t, bashShell)
	refused := func(env output.Envelope, code string) {
		t.Helper()
		if env.Error == nil || env.Error.Code != code {
			t.Errorf("want %s, got %+v", code, env)
		}
	}
	startMCP(t, e, "--layer", "svc").close()
	refused(pmx1(t, e, "new", "--name", "svc"), "E_EXISTS")
	pmx1(t, e, "new", "--name", "svc/job")
	refused(pmx1(t, e, "prune", "svc"), "E_BUSY")
	pmx1(t, e, "kill", "svc")
	pmx1(t, e, "prune") // the sweep keeps the name for a client still connected
	refused(pmx1(t, e, "new", "--name", "svc"), "E_EXISTS")
	if env := pmx1(t, e, "prune", "svc"); env.Status != "pruned" {
		t.Errorf("prune svc: %+v", env)
	}
	if env := pmx1(t, e, "new", "--name", "svc"); env.Status != "created" {
		t.Errorf("the name is not free: %+v", env)
	}
	cmd := mcpCommand(e, "--layer", "svc")
	if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "a terminal has this name") {
		t.Errorf("a layer took a terminal's name: %v %s", err, out)
	}
}

// TestLayersWithNamesThatJoin: endpoint names join with "-", so for terminals
// "data" below "team" and what "team-data" drives are one endpoint. A named
// layer shares one with nobody, whoever comes first.
func TestLayersWithNamesThatJoin(t *testing.T) {
	e := newEnv(t, bashShell)
	defer pmx(t, e, "kill", "team")
	defer pmx(t, e, "kill", "team-data")
	defer pmx(t, e, "kill", "team-t1")
	pmx1(t, e, "new", "--name", "team-real")
	pmx1(t, e, "new", "--name", "team-real/job")
	team := startMCP(t, e, "--layer", "team")
	for _, l := range []string{"team-data", "team-t1"} {
		startMCP(t, e, "--layer", l).envelope("pairmux_new", map[string]any{"name": "job"})
	}
	for _, other := range []string{"data", "t1", "real"} {
		if got := team.envelope("pairmux_peek", map[string]any{"terminal": other + "/job"}); !strings.Contains(got, "E_NO_TERMINAL") {
			t.Errorf("a client reads %s/job of another layer: %s", other, got)
		}
	}
	for _, args := range []map[string]any{{"name": "data"}, {"name": "real"}, {}} { // {}: an automatic t1
		if got := team.envelope("pairmux_new", args); !strings.Contains(got, `"created"`) {
			t.Errorf("new %v: %s", args, got)
		}
	}
	team.envelope("pairmux_kill", map[string]any{"all": true, "server": true})
	if got := treePaths(t, e); got != "team-real=idle team-real/job=idle team-data/job=idle team-t1/job=idle" {
		t.Errorf("after the client killed all of its own: %q", got)
	}
}

// TestKillStaysOffAnotherTerminalsLayer: the dead terminal q below p joins to
// the endpoint that the live p-q drives.
func TestKillStaysOffAnotherTerminalsLayer(t *testing.T) {
	e := newEnv(t, bashShell)
	for _, args := range [][]string{{"new", "--name", "p"}, {"new", "--name", "p/q"}, {"kill", "p/q"},
		{"new", "--name", "p-q"}, {"new", "--name", "p-q/job"}, {"kill", "p"}} {
		pmx1(t, e, args...)
	}
	if got := treePaths(t, e); !strings.Contains(got, "p-q/job=idle") {
		t.Errorf("kill p ended what p-q drives: %q", got)
	}
}

// TestPruneKeepsTheWayToARunningLayer: a terminal that ended by itself leaves
// its layer running, and its entry is how the layer is found.
func TestPruneKeepsTheWayToARunningLayer(t *testing.T) {
	e := newEnv(t, bashShell)
	pmx1(t, e, "new", "--name", "ex")
	pmx1(t, e, "new", "--name", "ex/job")
	pmx1(t, e, "send", "ex", "--text", "exit", "--enter")
	waitDead(t, e, "ex")
	if env := pmx1(t, e, "prune"); !strings.Contains(env.Output, "kept (a layer below it is running)") {
		t.Errorf("prune: %+v", env)
	}
	if got := treePaths(t, e); got != "ex=dead ex/job=idle" {
		t.Errorf("ls --tree = %q", got)
	}
	pmx1(t, e, "kill", "ex")
	pmx1(t, e, "prune")
	if got := treePaths(t, e); got != "" {
		t.Errorf("left after kill and prune: %q", got)
	}
}
