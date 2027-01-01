//go:build integration && !windows

package integration

import (
	"strings"
	"testing"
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
	pmx1(t, e, "prune")
	expect("over a dead terminal", "term/job=idle")

	// kill --all leaves the layers no terminal drives, and says so.
	pmx1(t, e, "new", "--name", "top")
	if got := next("kill", "--all", "--server"); !strings.Contains(got, "still running: the layer(s) term") {
		t.Errorf("kill --all --server: %s", got)
	}
	pmx1(t, e, "kill", "term")
}

// TestPruneKeepsWhatALiveTerminalDrove: that its name was once a layer without
// a terminal does not make a live terminal's sub-agents orphans.
func TestPruneKeepsWhatALiveTerminalDrove(t *testing.T) {
	e := newEnv(t, bashShell)
	startMCP(t, e, "--layer", "marked").close()
	pmx1(t, e, "new", "--name", "marked")
	pmx1(t, e, "new", "--name", "marked/w")
	pmx1(t, e, "run", "marked/w", "echo to-keep")
	sub := e
	sub.socket += "-marked"
	pmx1(t, sub, "kill", "--all", "--server")
	pmx1(t, e, "prune")
	if got := pmx1(t, e, "log", "marked/w").Output; !strings.Contains(got, "to-keep") {
		t.Errorf("the history is gone: %q", got)
	}
}

// TestLayersThatWouldBeOne: endpoint names join with "-", so the terminal
// "data" below the layer "team" and the layer "team-data" are one endpoint.
// Neither may come into being while the other exists, and no path leads across.
func TestLayersThatWouldBeOne(t *testing.T) {
	e := newEnv(t, bashShell)
	team, data := startMCP(t, e, "--layer", "team"), startMCP(t, e, "--layer", "team-data")
	defer pmx(t, e, "kill", "team")
	defer pmx(t, e, "kill", "team-data")
	data.envelope("pairmux_new", map[string]any{"name": "job"})
	if got := team.envelope("pairmux_peek", map[string]any{"terminal": "data/job"}); !strings.Contains(got, "E_NO_TERMINAL") {
		t.Errorf("one client reads the other's terminal: %s", got)
	}
	if got := team.envelope("pairmux_new", map[string]any{"name": "data"}); !strings.Contains(got, "E_EXISTS") {
		t.Errorf("a terminal took over the other client's layer: %s", got)
	}
	if got := team.envelope("pairmux_new", map[string]any{"name": "other"}); !strings.Contains(got, `"created"`) {
		t.Errorf("a name of its own: %s", got)
	}
	if got := treePaths(t, e); got != "team/other=idle team-data/job=idle" {
		t.Errorf("ls --tree = %q", got)
	}
	// The other way round: the terminal is there first.
	if env := pmx1(t, e, "new", "--name", "team-other/job"); env.Error == nil || env.Error.Code != "E_EXISTS" {
		t.Errorf("a layer took over that of a terminal: %+v", env)
	}
}
