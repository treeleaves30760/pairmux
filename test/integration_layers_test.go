//go:build integration && !windows

package integration

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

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

// The same when p-q has ended by itself and only its layer still runs.
func TestKillStaysOffALayerWhoseTerminalEnded(t *testing.T) {
	e := newEnv(t, bashShell)
	for _, args := range [][]string{{"new", "--name", "p"}, {"new", "--name", "p/q"}, {"kill", "p/q"},
		{"new", "--name", "p-q"}, {"new", "--name", "p-q/job"}, {"send", "p-q", "--text", "exit", "--enter"}} {
		pmx1(t, e, args...)
	}
	waitDead(t, e, "p-q")
	pmx1(t, e, "new", "--name", "p/q") // and a q that ended by itself too
	pmx1(t, e, "send", "p/q", "--text", "exit", "--enter")
	for range 50 {
		if strings.Contains(treePaths(t, e), "p/q=dead") {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	pmx1(t, e, "kill", "p")
	if got := treePaths(t, e); !strings.Contains(got, "p-q/job=idle") {
		t.Errorf("kill p ended what p-q left running: %q", got)
	}
	pmx1(t, e, "kill", "p-q")
	if got := treePaths(t, e); strings.Contains(got, "job=idle") {
		t.Errorf("kill p-q left its layer: %q", got)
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
	if env := pmx1(t, e, "prune"); !strings.Contains(env.Output, "kept (ex/* is running)") {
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

// TestPathsToTerminalsOfAnEarlierVersion: before 1.19.0 `new --name worker/x`
// without a terminal worker opened x on the joined endpoint and recorded
// nothing. While x runs, that stays where the path leads.
func TestPathsToTerminalsOfAnEarlierVersion(t *testing.T) {
	e := newEnv(t, bashShell)
	old := e
	old.socket += "-worker"
	defer pmx(t, old, "kill", "--all", "--server")
	pmx1(t, old, "new", "--name", "x")
	pmx1(t, e, "new", "--name", "worker/y")
	for _, name := range []string{"worker/x", "worker/y"} {
		if env := pmx1(t, e, "peek", name); env.Status != "idle" {
			t.Errorf("peek %s: %+v", name, env)
		}
	}
	if out, err := mcpCommand(e, "--layer", "worker").CombinedOutput(); err == nil || !strings.Contains(string(out), "still run outside any layer") {
		t.Errorf("a client's layer hid them: %v %s", err, out)
	}
	pmx1(t, old, "kill", "--all", "--server")
	deep := e
	deep.socket += "-a-b"
	pmx1(t, deep, "new", "--name", "x")
	pmx1(t, e, "new", "--name", "a/b/y")
	for _, name := range []string{"a/b/x", "a/b/y"} {
		if env := pmx1(t, e, "peek", name); env.Status != "idle" {
			t.Errorf("peek %s: %+v", name, env)
		}
	}
	pmx1(t, deep, "kill", "--all", "--server")
	pmx1(t, e, "new", "--name", "worker/z")
	if got := treePaths(t, e); got != "worker/z=idle" {
		t.Errorf("once they are gone: %q", got)
	}
	pmx1(t, e, "kill", "worker")
}

// TestOneNameTwoProcesses: at whatever moment the two meet, a name does not
// become both a terminal's and a layer's.
func TestOneNameTwoProcesses(t *testing.T) {
	e := newEnv(t, bashShell)
	for i := range 12 {
		n := "n" + string(rune('a'+i))
		var wg sync.WaitGroup
		var term, job output.Envelope
		wg.Add(2)
		go func() { defer wg.Done(); term = pmx1(t, e, "new", "--name", n) }()
		go func() {
			defer wg.Done()
			time.Sleep(time.Duration(i) * 6 * time.Millisecond)
			job = pmx1(t, e, "new", "--name", n+"/x")
		}()
		wg.Wait()
		if !term.OK && !job.OK {
			t.Errorf("%s: both refused: %+v %+v", n, term.Error, job.Error)
		}
		paths := " " + treePaths(t, e) + " "
		if term.OK && !strings.Contains(paths, " "+n+"=idle ") || job.OK && !strings.Contains(paths, " "+n+"/x=idle ") {
			t.Errorf("%s: terminal %v, in the layer %v, but listed: %s", n, term.OK, job.OK, paths)
		}
		pmx1(t, e, "kill", n)
		if left := treePaths(t, e); strings.Contains(left, n+"/x=idle") {
			t.Errorf("%s/x survives the kill of %s", n, n)
		}
	}
}

// TestDeadTerminalsOnTheWay: what runs below a dead terminal is ended by the
// kill of anything above it, named by what leaves it running, and not confused
// with the layer of a live terminal whose endpoint has the same name.
func TestDeadTerminalsOnTheWay(t *testing.T) {
	e := newEnv(t, bashShell)
	do := func(list ...[]string) (last output.Envelope) {
		for _, args := range list {
			last = pmx1(t, e, args...)
		}
		return last
	}
	do([]string{"new", "--name", "lead"}, []string{"new", "--name", "lead/w"}, []string{"kill", "lead/w"}, []string{"new", "--name", "lead/w/job"})
	do([]string{"kill", "lead"})
	if env := pmx1(t, e, "peek", "lead/w/job"); env.Status == "idle" {
		t.Error("lead/w/job survives the kill of lead")
	}
	if out := do([]string{"prune"}).Output; strings.Contains(out, "kept") {
		t.Errorf("prune after it: %s", out)
	}

	do([]string{"new", "--name", "dw"}, []string{"kill", "dw"}, []string{"new", "--name", "dw/job"})
	if next := strings.Join(do([]string{"kill", "--all"}).Next, " "); !strings.Contains(next, "still running: the layer(s) dw;") {
		t.Errorf("kill --all does not name dw: %s", next)
	}
	do([]string{"kill", "dw"})

	do([]string{"new", "--name", "p"}, []string{"new", "--name", "p/q"}, []string{"kill", "p/q"},
		[]string{"new", "--name", "p-q"}, []string{"new", "--name", "p-q/job"}, []string{"kill", "p"})
	if out := do([]string{"prune", "p"}).Output; strings.Contains(out, "kept") {
		t.Errorf("p cannot be pruned: %s", out)
	}
	if got := treePaths(t, e); !strings.Contains(got, "p-q/job=idle") {
		t.Errorf("p-q lost its job: %q", got)
	}
}

// TestALayerIsRecordedAgain: a connected client's next terminal is found also
// when the record of its layer was pruned meanwhile.
func TestALayerIsRecordedAgain(t *testing.T) {
	e := newEnv(t, bashShell)
	client := startMCP(t, e, "--layer", "svc")
	pmx1(t, e, "prune", "svc")
	client.envelope("pairmux_new", map[string]any{})
	if got := treePaths(t, e); got != "svc/t1=idle" {
		t.Errorf("ls --tree = %q", got)
	}
	pmx1(t, e, "kill", "svc")
}

// TestARefusedTerminalTakesNoName: nothing was opened, so the name is free.
func TestARefusedTerminalTakesNoName(t *testing.T) {
	e := newEnv(t, bashShell)
	policy := filepath.Join(e.home, "policy")
	if err := os.WriteFile(policy, []byte("deny terraform destroy\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PAIRMUX_POLICY", policy)
	if env := pmx1(t, e, "new", "--name", "infra/job", "--cmd", "terraform destroy"); env.OK {
		t.Fatalf("not refused: %+v", env)
	}
	if env := pmx1(t, e, "new", "--name", "infra"); env.Status != "created" {
		t.Errorf("the name is taken: %+v", env)
	}
}
