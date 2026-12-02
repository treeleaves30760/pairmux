//go:build integration

package conformance

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/mux"
	"github.com/treeleaves30760/pairmux/internal/muxd"
	"github.com/treeleaves30760/pairmux/internal/rundir"
	"github.com/treeleaves30760/pairmux/internal/state"
	"github.com/treeleaves30760/pairmux/internal/tmux"
)

// open returns the Mux for kind on socket: exactly what package backend
// returns for that choice.
func open(kind, socket string) mux.Mux {
	if kind == mux.BackendTmux {
		return tmux.New(socket)
	}
	return muxd.New(socket)
}

// eachBackend runs fn as a parallel subtest per backend under test, each on
// a fresh, isolated endpoint whose server is started.
func eachBackend(t *testing.T, fn func(t *testing.T, e *endpoint)) {
	t.Helper()
	eachBackendRaw(t, func(t *testing.T, e *endpoint) {
		e.start(t)
		fn(t, e)
	})
}

// eachBackendRaw is eachBackend without starting the server.
func eachBackendRaw(t *testing.T, fn func(t *testing.T, e *endpoint)) {
	t.Helper()
	t.Parallel()
	for _, kind := range []string{mux.BackendTmux, mux.BackendBuiltin} {
		t.Run(kind, func(t *testing.T) {
			if why, ok := skipped[kind]; ok {
				t.Skipf("%s backend not under test: %s", kind, why)
			}
			t.Parallel()
			fn(t, newEndpoint(t, kind))
		})
	}
}

func unixOnly(t *testing.T, why string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skipf("not run on Windows: %s", why)
	}
}

var sockSeq atomic.Int32

// endpoint is one isolated multiplexer server: a unique socket, its own
// directory for journals and hand-offs, and a cleanup that kills the server
// and proves nothing it started survived.
type endpoint struct {
	kind   string
	socket string
	m      mux.Mux
	dir    string
	pidDir string
	server proc // the server started by start (zero: none)
	seq    atomic.Int32
}

// proc is a process the suite started or found running: a fixture, a
// built-in server, or a tmux server. A pid alone does not identify one:
// Windows hands a freed pid to a new process within moments, so a pid
// checked after its process exited can name a process of another test —
// and killing it then kills that test's server or pane. since is a time at
// which the process is known to have existed already (when it recorded its
// pid, or when its pid was read from it); a process created after since is
// not this one. See alive and kill.
type proc struct {
	pid   int
	since time.Time
}

func (p proc) String() string { return fmt.Sprintf("pid %d", p.pid) }

func newEndpoint(t *testing.T, kind string) *endpoint {
	t.Helper()
	e := &endpoint{
		kind:   kind,
		socket: fmt.Sprintf("pc%d-%d", os.Getpid(), sockSeq.Add(1)),
	}
	e.m = open(kind, e.socket)
	dir, err := os.MkdirTemp(root, "ep-")
	if err != nil {
		t.Fatal(err)
	}
	e.dir = dir
	e.pidDir = filepath.Join(dir, "pids")
	if err := os.MkdirAll(e.pidDir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		e.shutdown(t)
		if !t.Failed() {
			os.RemoveAll(dir)
		}
	})
	return e
}

func (e *endpoint) builtin() bool { return e.kind == mux.BackendBuiltin }

// start runs EnsureSession and records the server's pid for the leak check.
func (e *endpoint) start(t *testing.T) {
	t.Helper()
	if err := e.m.EnsureSession(); err != nil {
		t.Fatalf("EnsureSession: %v", err)
	}
	e.server = serverProc(t, e)
}

// serverProc returns the running server's process.
func serverProc(t *testing.T, e *endpoint) proc {
	t.Helper()
	// Each answer comes from the running server, so it existed by the time
	// the answer is read.
	if e.builtin() {
		pid, err := e.m.(*muxd.Client).ServerPID()
		if err != nil {
			t.Fatalf("builtin server pid: %v", err)
		}
		return proc{pid, time.Now()}
	}
	out, err := tmuxRaw(e, "display", "-p", "-t", core.SessionName, "#{pid}")
	if err != nil {
		t.Fatalf("tmux server pid: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(out))
	if err != nil {
		t.Fatalf("tmux server pid %q: %v", out, err)
	}
	return proc{pid, time.Now()}
}

// tmuxRaw runs a tmux command on e's socket directly, for what the Mux
// interface does not expose (server pid, a control-mode client).
func tmuxRaw(e *endpoint, args ...string) (string, error) {
	out, err := exec.Command("tmux", append([]string{"-L", e.socket}, args...)...).CombinedOutput()
	return string(out), err
}

// spawnedServers returns every built-in server process started for e so far,
// in the order they recorded themselves (recordServer).
func (e *endpoint) spawnedServers() []proc {
	if !e.builtin() {
		return nil
	}
	procs := recordedProcs(filepath.Join(root, "servers", e.socket))
	var out []proc
	for p := range procs {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].since.Before(out[j].since) })
	return out
}

// socketPaths are the files the server owns on disk for e.
func (e *endpoint) socketPaths() []string {
	if e.builtin() {
		base, err := rundir.FileBase(e.socket)
		d, derr := rundir.Dir()
		if err != nil || derr != nil {
			return nil
		}
		return []string{
			filepath.Join(d, base+".sock"),
			filepath.Join(d, base+".lock"),
			filepath.Join(d, base+".log"),
			filepath.Join(d, base+".start"), // the clients' start lock
		}
	}
	return []string{filepath.Join(runtimeRoot, fmt.Sprintf("tmux-%d", os.Getuid()), e.socket)}
}

// serverLog returns the built-in server's log ("" for tmux, or none): read
// for diagnosis when a server misbehaves.
func (e *endpoint) serverLog() string {
	if !e.builtin() {
		return ""
	}
	data, err := os.ReadFile(e.socketPaths()[2])
	if err != nil {
		return "(no server log: " + err.Error() + ")"
	}
	return string(data)
}

// shutdown kills the endpoint's server (if any) and asserts it left nothing
// behind: no server process, no socket/lock/log/start-lock file, no fixture
// process. A built-in leak is reported with the server's log.
func (e *endpoint) shutdown(t *testing.T) {
	t.Helper()
	if err := e.m.KillServer(); err != nil && !state.IsNoServer(err) {
		t.Errorf("cleanup KillServer: %v", err)
	}
	pids := fixturePIDs(e.pidDir)
	if e.server.pid > 0 {
		pids[e.server] = "server"
	}
	for _, p := range e.spawnedServers() {
		pids[p] = "spawned server"
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		var leaks []string
		if e.m.HasSession() {
			leaks = append(leaks, "server still answering")
		}
		for pid, role := range pids {
			if alive(pid) {
				leaks = append(leaks, fmt.Sprintf("%s %v alive", role, pid))
			}
		}
		for _, p := range e.socketPaths() {
			if _, err := os.Lstat(p); err == nil {
				leaks = append(leaks, "file left: "+p)
			}
		}
		if len(leaks) == 0 {
			return
		}
		if time.Now().After(deadline) {
			msg := fmt.Sprintf("%s endpoint %s leaked after KillServer: %s", e.kind, e.socket, strings.Join(leaks, "; "))
			if e.builtin() {
				msg += "\nserver log:\n" + e.serverLog()
			}
			t.Error(msg)
			for p := range pids {
				kill(p) // keep the machine clean whatever the verdict
			}
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// pane is one window created through create.
type pane struct {
	id      string
	name    string
	journal string
	dir     string
}

// createOpts adjusts the request create sends.
type createOpts struct {
	dir     string
	env     map[string]string
	noName  bool // leave @pairmux_name unset (an unmanaged pane)
	journal bool // false: no journal at all
	// Passed through to mux.NewWindowReq as they are.
	cols, rows int
	baseEnv    []string
	bare       bool
	exitFile   string
	hold       bool
}

// create opens a window the way `pairmux new` does (internal/cli cmdNew):
// pre-created 0600 journal; on a backend without AtomicJournal, a start gate
// for a command and the environment hand-off file, then PipePaneAppend, then
// the gate's release; finally the @pairmux_name option.
func (e *endpoint) create(t *testing.T, name string, argv []string, opts ...func(*createOpts)) *pane {
	t.Helper()
	p, err := e.tryCreate(t, name, argv, opts...)
	if err != nil {
		t.Fatalf("create %s %v: %v", name, argv, err)
	}
	return p
}

func (e *endpoint) tryCreate(t *testing.T, name string, argv []string, opts ...func(*createOpts)) (*pane, error) {
	t.Helper()
	o := createOpts{dir: e.dir, journal: true}
	for _, f := range opts {
		f(&o)
	}
	termDir := filepath.Join(e.dir, fmt.Sprintf("%s-%d", name, e.seq.Add(1)))
	if err := os.MkdirAll(termDir, 0o700); err != nil {
		t.Fatal(err)
	}
	p := &pane{name: name, dir: termDir}
	if o.journal {
		p.journal = filepath.Join(termDir, "raw.log")
		if err := os.WriteFile(p.journal, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	env := map[string]string{pidDirVar: e.pidDir}
	for k, v := range o.env {
		env[k] = v
	}
	atomicJ := e.m.AtomicJournal()
	var gate *startGate
	if len(argv) > 0 && !atomicJ && p.journal != "" {
		var err error
		if gate, err = newStartGate(termDir); err != nil {
			t.Fatal(err)
		}
	}
	req := mux.NewWindowReq{Name: name, Dir: o.dir, Env: env, Argv: argv,
		Cols: o.cols, Rows: o.rows, BaseEnv: o.baseEnv, Bare: o.bare, ExitFile: o.exitFile, HoldOutput: o.hold}
	if gate != nil {
		req.Gate = gate.path
	}
	if atomicJ {
		req.Journal = p.journal
	} else {
		req.EnvFile = filepath.Join(termDir, ".pane-env")
	}
	id, err := e.m.NewWindow(req)
	if err != nil {
		return nil, err
	}
	p.id = id
	if !atomicJ && p.journal != "" {
		if err := e.m.PipePaneAppend(id, p.journal); err != nil {
			t.Fatalf("PipePaneAppend %s: %v", id, err)
		}
	}
	if gate != nil {
		if err := gate.release(); err != nil {
			t.Fatalf("release gate: %v", err)
		}
	}
	if !o.noName {
		if err := e.m.SetPaneOption(id, core.PaneOptName, name); err != nil {
			t.Fatalf("SetPaneOption %s: %v", id, err)
		}
	}
	return p, nil
}

// fixture is the argv of a fixture program.
func fixture(mode string, args ...string) []string {
	return append([]string{exe, fixtureCmd, mode}, args...)
}

// waitFor polls cond until it holds or d elapses; cond's string describes
// the last observation for the failure message.
func waitFor(t *testing.T, d time.Duration, what string, cond func() (bool, string)) {
	t.Helper()
	deadline := time.Now().Add(d)
	for {
		ok, last := cond()
		if ok {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %s waiting for %s; last: %s", d, what, last)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

const waitLong = 10 * time.Second

// waitScreen waits until the visible screen contains s and returns it.
func (e *endpoint) waitScreen(t *testing.T, p *pane, s string) string {
	t.Helper()
	var screen string
	waitFor(t, waitLong, fmt.Sprintf("screen of %s to contain %q", p.id, s), func() (bool, string) {
		var err error
		screen, err = e.m.CapturePane(p.id, 0)
		return err == nil && strings.Contains(screen, s), fmt.Sprintf("err=%v screen=%q", err, screen)
	})
	return screen
}

// waitFile waits until path holds at least n bytes and returns them.
func waitFile(t *testing.T, path string, n int) []byte {
	t.Helper()
	var data []byte
	waitFor(t, waitLong, fmt.Sprintf("%s to reach %d bytes", path, n), func() (bool, string) {
		data, _ = os.ReadFile(path)
		return len(data) >= n, fmt.Sprintf("%d bytes: %q", len(data), tail(data))
	})
	return data
}

// waitFileContains waits until path contains s and returns its content.
func waitFileContains(t *testing.T, path, s string) []byte {
	t.Helper()
	var data []byte
	waitFor(t, waitLong, fmt.Sprintf("%s to contain %q", path, s), func() (bool, string) {
		data, _ = os.ReadFile(path)
		return strings.Contains(string(data), s), fmt.Sprintf("%d bytes: %q", len(data), tail(data))
	})
	return data
}

func tail(b []byte) []byte {
	if len(b) > 300 {
		return b[len(b)-300:]
	}
	return b
}

// listed returns the managed pane with id, if listed.
func (e *endpoint) listed(t *testing.T, id string) (mux.PaneInfo, bool) {
	t.Helper()
	panes, err := e.m.ListManaged()
	if err != nil {
		t.Fatalf("ListManaged: %v", err)
	}
	for _, p := range panes {
		if p.PaneID == id {
			return p, true
		}
	}
	return mux.PaneInfo{}, false
}

// waitUnlisted waits until id has left ListManaged.
func (e *endpoint) waitUnlisted(t *testing.T, id string) {
	t.Helper()
	waitFor(t, waitLong, id+" to leave ListManaged", func() (bool, string) {
		panes, err := e.m.ListManaged()
		if err != nil {
			return state.IsNoServer(err), err.Error()
		}
		for _, p := range panes {
			if p.PaneID == id {
				return false, fmt.Sprintf("%+v", p)
			}
		}
		return true, ""
	})
}

// waitGone waits until the pane no longer exists: CapturePane fails. Used
// for panes whose program exits at once, which may be gone before
// @pairmux_name could be set (so they are created unnamed).
func (e *endpoint) waitGone(t *testing.T, id string) {
	t.Helper()
	waitFor(t, waitLong, id+" to be gone", func() (bool, string) {
		_, err := e.m.CapturePane(id, 0)
		return err != nil, ""
	})
}

func unnamed(o *createOpts) { o.noName = true }

// waitCurrentCmd waits until the pane is listed with CurrentCmd == want and
// returns its PaneInfo. tmux reads CurrentCmd from the pane's foreground
// process (osdep_get_name: tcgetpgrp, then /proc/<pgrp>/cmdline's argv[0] on
// Linux, the process's p_comm on macOS), so right after creation it passes
// through transient values — "" before the pane has a foreground process
// group, "tmux" while the forked child has not exec'd yet, the pairmux helper
// ("pmxconf") until it execs the program — and only then settles. Waiting
// on the expected value, not on the absence of known transients, keeps the
// assertion exact; on timeout every distinct value seen is reported with
// when it was first seen.
func (e *endpoint) waitCurrentCmd(t *testing.T, id, want string) mux.PaneInfo {
	t.Helper()
	start := time.Now()
	var seen []string
	last := "\x00"
	var info mux.PaneInfo
	deadline := start.Add(waitLong)
	for {
		var ok bool
		info, ok = e.listed(t, id)
		v := "(not listed)"
		if ok {
			v = fmt.Sprintf("%q", info.CurrentCmd)
		}
		if v != last {
			seen = append(seen, fmt.Sprintf("%s at +%s", v, time.Since(start).Round(time.Millisecond)))
			last = v
		}
		if ok && info.CurrentCmd == want {
			return info
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: CurrentCmd of %s never became %q within %s; observed: %s",
				e.kind, id, want, waitLong, strings.Join(seen, ", "))
		}
		time.Sleep(20 * time.Millisecond)
	}
}

var paneIDRe = regexp.MustCompile(`^%[0-9]+$`)

// errClass is how the CLI can tell errors apart: internal/state.IsNoServer
// (zero terminals rather than a failure) and the mux sentinels.
func errClass(err error) string {
	switch {
	case err == nil:
		return "nil"
	case errors.Is(err, mux.ErrFitUnsupported):
		return "ErrFitUnsupported"
	case errors.Is(err, mux.ErrPaneWatched):
		return "ErrPaneWatched"
	case errors.Is(err, mux.ErrSizeUnsupported):
		return "ErrSizeUnsupported"
	case errors.Is(err, mux.ErrHoldOutputUnsupported):
		return "ErrHoldOutputUnsupported"
	case errors.Is(err, mux.ErrStreamAttachUnsupported):
		return "ErrStreamAttachUnsupported"
	case state.IsNoServer(err):
		return "no-server"
	}
	return "error"
}
