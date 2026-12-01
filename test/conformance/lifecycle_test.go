//go:build integration

package conformance

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/mux"
)

// TestIdentity — Backend, SocketName, Version, AtomicJournal.
//
// Contract: Backend names the implementation (mux.BackendTmux/BackendBuiltin)
// and SocketName returns the endpoint the client was built for, with or
// without a server. Version returns a non-empty token and needs no running
// server. AtomicJournal is a declared capability, not a parity point: tmux
// cannot honour NewWindowReq.Journal (deviation atomic-journal), and only tmux
// implements mux.FitSweeper (deviation fit-sweeper).
func TestIdentity(t *testing.T) {
	eachBackendRaw(t, func(t *testing.T, e *endpoint) {
		same(t, e, "Backend()", e.m.Backend(), e.kind)
		same(t, e, "SocketName()", e.m.SocketName(), e.socket)
		v, err := e.m.Version()
		same(t, e, "Version() error without a server", err, error(nil))
		same(t, e, "Version() non-empty", v != "", true)
		differ(t, e, "atomic-journal", "AtomicJournal()", e.m.AtomicJournal(), false, true)
		_, sweeper := e.m.(mux.FitSweeper)
		differ(t, e, "fit-sweeper", "implements mux.FitSweeper", sweeper, true, false)
	})
}

// TestSessionLifecycle — EnsureSession, HasSession, KillServer, ListManaged
// with no server.
//
// Contract: before any server exists, HasSession is false, ListManaged either
// returns no panes or an error internal/state.IsNoServer recognises (the CLI
// reports zero terminals), and KillServer fails with such an error.
// EnsureSession starts the server, is idempotent and safe to call
// concurrently (one server results); HasSession is then true. KillServer
// stops it: HasSession turns false and ListManaged is IsNoServer again.
// EnsureSession afterwards starts a fresh server. NewWindow without a
// server differs (deviation new-window-autostart).
func TestSessionLifecycle(t *testing.T) {
	eachBackendRaw(t, func(t *testing.T, e *endpoint) {
		same(t, e, "HasSession() before start", e.m.HasSession(), false)
		panes, err := e.m.ListManaged()
		same(t, e, "ListManaged() before start: no panes", len(panes), 0)
		same(t, e, "ListManaged() error class before start", errClass(err), "no-server")
		same(t, e, "KillServer() error class before start", errClass(e.m.KillServer()), "no-server")

		_, err = e.m.NewWindow(mux.NewWindowReq{Name: "early", Dir: e.dir, Argv: fixture("sleep"),
			EnvFile: filepath.Join(e.dir, ".early-env"), Env: map[string]string{pidDirVar: e.pidDir}})
		differ(t, e, "new-window-autostart", "NewWindow() error class before EnsureSession", errClass(err), "no-server", "nil")
		if err == nil {
			if err := e.m.KillServer(); err != nil {
				t.Fatalf("KillServer: %v", err)
			}
			waitFor(t, waitLong, "auto-started server to stop", func() (bool, string) { return !e.m.HasSession(), "" })
		}

		var wg sync.WaitGroup
		errs := make([]error, 8)
		for i := range errs {
			wg.Add(1)
			go func() { defer wg.Done(); errs[i] = e.m.EnsureSession() }()
		}
		wg.Wait()
		for i, err := range errs {
			if err != nil {
				t.Errorf("concurrent EnsureSession #%d: %v", i, err)
			}
		}
		same(t, e, "HasSession() after EnsureSession", e.m.HasSession(), true)
		// Known bug late-server-revival: a server spawned by a losing
		// EnsureSession can still be starting; let it yield before KillServer.
		settleSpawnedServers(t, e)
		pid := serverPID(t, e)
		e.serverPID = pid
		same(t, e, "EnsureSession() again", e.m.EnsureSession(), error(nil))
		same(t, e, "server pid after a second EnsureSession", serverPID(t, e), pid)
		panes, err = e.m.ListManaged()
		same(t, e, "ListManaged() on a fresh server", len(panes), 0)
		same(t, e, "ListManaged() error on a fresh server", err, error(nil))

		same(t, e, "KillServer()", e.m.KillServer(), error(nil))
		waitFor(t, waitLong, "HasSession() to turn false", func() (bool, string) { return !e.m.HasSession(), "" })
		waitFor(t, waitLong, "server process to exit", func() (bool, string) { return !alive(pid), "" })
		_, err = e.m.ListManaged()
		same(t, e, "ListManaged() error class after KillServer", errClass(err), "no-server")

		same(t, e, "EnsureSession() after KillServer", e.m.EnsureSession(), error(nil))
		same(t, e, "HasSession() after restart", e.m.HasSession(), true)
		e.serverPID = serverPID(t, e)
	})
}

// TestNewWindowCommand — NewWindow with a command, ListManaged, SetPaneOption.
//
// Contract: NewWindow returns a fresh "%N" id per window; the window is listed
// by ListManaged once @pairmux_name is set (Window = the request's name, Name =
// the option, CurrentCmd = the program's base name, Dead = false), in creation
// order; a window without the option is not listed. Names are not unique at
// this layer — the CLI enforces uniqueness — so a duplicate window name is
// accepted and both windows are listed.
func TestNewWindowCommand(t *testing.T) {
	eachBackend(t, func(t *testing.T, e *endpoint) {
		a := e.create(t, "alpha", fixture("sleep"))
		b := e.create(t, "beta", fixture("sleep"))
		dup := e.create(t, "alpha", fixture("sleep"))
		hidden := e.create(t, "hidden", fixture("sleep"), func(o *createOpts) { o.noName = true })
		ids := map[string]bool{}
		for _, p := range []*pane{a, b, dup, hidden} {
			same(t, e, "pane id format "+p.id, paneIDRe.MatchString(p.id), true)
			ids[p.id] = true
		}
		same(t, e, "distinct pane ids", len(ids), 4)
		e.waitScreen(t, a, "SLEEP-READY")

		panes, err := e.m.ListManaged()
		if err != nil {
			t.Fatal(err)
		}
		want := []mux.PaneInfo{
			{PaneID: a.id, Window: "alpha", Name: "alpha", CurrentCmd: "pmxconf"},
			{PaneID: b.id, Window: "beta", Name: "beta", CurrentCmd: "pmxconf"},
			{PaneID: dup.id, Window: "alpha", Name: "alpha", CurrentCmd: "pmxconf"},
		}
		same(t, e, "ListManaged()", panes, want)
	})
}

// TestOptions — SetPaneOption round-trips through ListManaged.
//
// Contract: @pairmux_name is the only option pairmux reads back; setting it
// again renames the listed pane, an empty value unlists it, and other
// @-prefixed user options do not affect listing. Options that are not
// user options differ (deviation plain-option).
func TestOptions(t *testing.T) {
	eachBackend(t, func(t *testing.T, e *endpoint) {
		p := e.create(t, "opt", fixture("sleep"))
		same(t, e, "SetPaneOption(@other)", e.m.SetPaneOption(p.id, "@pairmux_other", "x y|z"), error(nil))
		info, ok := e.listed(t, p.id)
		same(t, e, "listed after @other", ok, true)
		same(t, e, "name after @other", info.Name, "opt")

		same(t, e, "rename", e.m.SetPaneOption(p.id, core.PaneOptName, "renamed"), error(nil))
		info, _ = e.listed(t, p.id)
		same(t, e, "Name after rename", info.Name, "renamed")
		same(t, e, "Window after rename (the window name is not the option)", info.Window, "opt")

		same(t, e, "clear name", e.m.SetPaneOption(p.id, core.PaneOptName, ""), error(nil))
		_, ok = e.listed(t, p.id)
		same(t, e, "listed after clearing the name", ok, false)

		err := e.m.SetPaneOption(p.id, "pairmux-not-a-user-option", "1")
		differ(t, e, "plain-option", "SetPaneOption(non-@ option) error class", errClass(err), "error", "nil")
	})
}

// TestSelectWindow — SelectWindow.
//
// Contract: SelectWindow succeeds for an existing window name and fails
// (not IsNoServer) for a missing one. A duplicated name differs (deviation
// select-ambiguous).
func TestSelectWindow(t *testing.T) {
	eachBackend(t, func(t *testing.T, e *endpoint) {
		e.create(t, "one", fixture("sleep"))
		same(t, e, "SelectWindow(existing)", errClass(e.m.SelectWindow("one")), "nil")
		same(t, e, "SelectWindow(missing)", errClass(e.m.SelectWindow("nope")), "error")
		e.create(t, "two", fixture("sleep"))
		e.create(t, "two", fixture("sleep"))
		differ(t, e, "select-ambiguous", "SelectWindow(duplicated name)", errClass(e.m.SelectWindow("two")), "error", "nil")
	})
}

type envDump struct {
	Cwd  string             `json:"cwd"`
	Cols int                `json:"cols"`
	Rows int                `json:"rows"`
	Env  map[string]*string `json:"env"`
}

func readEnvDump(t *testing.T, path string) envDump {
	t.Helper()
	waitFor(t, waitLong, path, func() (bool, string) { _, err := os.Stat(path); return err == nil, "" })
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var d envDump
	if err := json.Unmarshal(data, &d); err != nil {
		t.Fatalf("env dump %q: %v", data, err)
	}
	return d
}

func strp(s string) *string { return &s }

func realpath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

// TestNewWindowEnvAndDir — NewWindow's Dir, Env and initial size.
//
// Contract: the program starts in Dir, with the creating process's
// environment overlaid by Env (Env wins; an empty value is set, not
// dropped; values keep spaces, '=', newlines and UTF-8), on a 220x50
// terminal. The variables describing the terminal itself differ by design:
// TERM (deviation term), TMUX (deviation tmux-env) and the built-in pane
// marker (deviation builtin-pane-marker).
func TestNewWindowEnvAndDir(t *testing.T) {
	eachBackend(t, func(t *testing.T, e *endpoint) {
		work := filepath.Join(e.dir, "work dir")
		if err := os.MkdirAll(work, 0o700); err != nil {
			t.Fatal(err)
		}
		odd := "a b=c\n中文 😀"
		vars := []string{inheritedVar, "PMXCONF_SET", "PMXCONF_EMPTY", "PMXCONF_ODD", "TERM", "TMUX", "PAIRMUX_BUILTIN_PANE"}
		dumpA := filepath.Join(e.dir, "env-a.json")
		e.create(t, "enva", fixture("env", append([]string{dumpA}, vars...)...), func(o *createOpts) {
			o.dir = work
			o.env = map[string]string{"PMXCONF_SET": "set", "PMXCONF_EMPTY": "", "PMXCONF_ODD": odd}
		})
		dumpB := filepath.Join(e.dir, "env-b.json")
		pb := e.create(t, "envb", fixture("env", append([]string{dumpB}, vars...)...), func(o *createOpts) {
			o.env = map[string]string{inheritedVar: "overridden"}
		})
		a, b := readEnvDump(t, dumpA), readEnvDump(t, dumpB)

		same(t, e, "cwd", realpath(a.Cwd), realpath(work))
		same(t, e, "initial size", [2]int{a.Cols, a.Rows}, [2]int{220, 50})
		same(t, e, "inherited variable", a.Env[inheritedVar], strp(inheritedVal))
		same(t, e, "request variable", a.Env["PMXCONF_SET"], strp("set"))
		same(t, e, "empty request variable", a.Env["PMXCONF_EMPTY"], strp(""))
		same(t, e, "odd request variable", a.Env["PMXCONF_ODD"], strp(odd))
		same(t, e, "request overrides inherited", b.Env[inheritedVar], strp("overridden"))

		term := ""
		if v := a.Env["TERM"]; v != nil {
			term = *v
		}
		if runtime.GOOS != "windows" {
			differ(t, e, "term", "TERM", term == "xterm-256color", false, true)
		}
		differ(t, e, "tmux-env", "TMUX set in the pane", a.Env["TMUX"] != nil, true, false)
		marker := ""
		if v := b.Env["PAIRMUX_BUILTIN_PANE"]; v != nil {
			marker = *v
		}
		differ(t, e, "builtin-pane-marker", "PAIRMUX_BUILTIN_PANE", marker, "", e.socket+"/"+pb.id)
	})
}

// TestNewWindowShell — NewWindow with no Argv runs the default shell.
//
// Contract: an empty Argv starts $SHELL (here /bin/sh): the pane is listed
// with CurrentCmd "sh" and runs what is typed into it. tmux starts it as a
// login shell, the built-in multiplexer does not (deviation shell-login);
// CurrentCmd follows the foreground job on tmux only (deviation
// current-command).
func TestNewWindowShell(t *testing.T) {
	unixOnly(t, "the default shell there is cmd.exe; covered by the CLI integration suite")
	eachBackend(t, func(t *testing.T, e *endpoint) {
		p := e.create(t, "shell", nil)
		// On tmux the pane starts as the pairmux helper (__pane-exec), which
		// reads the environment hand-off and only then execs the shell; a
		// shell has no start gate. Until that exec, CurrentCmd is the helper's
		// name and typed input is only echoed by the tty, so wait for the shell
		// itself: CurrentCmd no longer the helper, and its prompt on screen.
		var info mux.PaneInfo
		waitFor(t, waitLong, "the shell to replace the pane helper", func() (bool, string) {
			var ok bool
			info, ok = e.listed(t, p.id)
			return ok && info.CurrentCmd != "pmxconf", fmt.Sprintf("%+v", info)
		})
		e.waitScreen(t, p, "$")
		// tmux reports the process name the OS has for the pane's foreground
		// process (macOS runs /bin/sh as bash; Linux reports the name it was
		// executed by, sh); the built-in server reports the base name of the
		// argv it started (deviation current-command).
		if e.builtin() {
			same(t, e, "shell CurrentCmd", info.CurrentCmd, "sh")
		} else if want := map[string]string{"darwin": "bash"}[runtime.GOOS]; want != "" {
			same(t, e, "shell CurrentCmd", info.CurrentCmd, want)
		} else {
			same(t, e, "shell CurrentCmd", info.CurrentCmd, "sh")
		}
		// The quotes split the marker so the echoed command line cannot match;
		// the result is searched anywhere in a row, after whatever prompt.
		if err := e.m.SendLiteral(p.id, `echo "ze""ro=[$0]"`); err != nil {
			t.Fatal(err)
		}
		if err := e.m.SendKeys(p.id, "Enter"); err != nil {
			t.Fatal(err)
		}
		zeroRe := regexp.MustCompile(`zero=\[[^]]*\]`)
		var zero string
		waitFor(t, waitLong, "the shell to print $0", func() (bool, string) {
			screen, err := e.m.CapturePane(p.id, 0)
			zero = zeroRe.FindString(screen)
			return err == nil && zero != "", screen
		})
		differ(t, e, "shell-login", "$0 of the default shell", zero, "zero=[-sh]", "zero=[/bin/sh]")

		if err := e.m.SendLiteral(p.id, exe+" "+fixtureCmd+" sleep\n"); err != nil {
			t.Fatal(err)
		}
		e.waitScreen(t, p, "SLEEP-READY")
		info, _ = e.listed(t, p.id)
		differ(t, e, "current-command", "CurrentCmd while the shell runs a job", info.CurrentCmd, "pmxconf", "sh")
	})
}

// TestNewWindowFailures — NewWindow with a bad request.
//
// Contract: a request the backend cannot start never leaves a listed pane
// behind. How the failure surfaces differs: a missing program (deviation
// missing-command), a missing directory (deviation missing-dir), and the
// environment hand-off file tmux requires (deviation envfile-required).
func TestNewWindowFailures(t *testing.T) {
	unixOnly(t, "uses Unix paths")
	eachBackend(t, func(t *testing.T, e *endpoint) {
		p, err := e.tryCreate(t, "nocmd", []string{"/nonexistent/pmxconf-no-such-program"}, unnamed)
		differ(t, e, "missing-command", "NewWindow(missing program) error class", errClass(err), "nil", "error")
		if p != nil {
			e.waitGone(t, p.id)
			data := waitFileContains(t, p.journal, "no-such-program")
			same(t, e, "journal names the missing program", strings.Contains(string(data), "pmxconf-no-such-program"), true)
		}

		p, err = e.tryCreate(t, "nodir", fixture("sleep"), func(o *createOpts) { o.dir = "/nonexistent/pmxconf-dir" })
		started := ""
		if err == nil {
			e.waitScreen(t, p, "SLEEP-READY")
			started = "started"
		}
		differ(t, e, "missing-dir", "NewWindow(missing Dir) outcome", errClass(err)+"/"+started, "nil/started", "error/")
		if err == nil {
			if err := e.m.KillWindowOf(p.id); err != nil {
				t.Fatal(err)
			}
		}

		// tmux carries the whole command line in one client message, limited
		// to ~16 KiB; the built-in request has no such bound.
		longArgv := fixture("print", hexArg(strings.Repeat("y", 10000)))
		p, err = e.tryCreate(t, "longargv", longArgv)
		differ(t, e, "argv-size-limit", "NewWindow(20 KB argv) error class", errClass(err), "error", "nil")
		if err == nil {
			e.waitScreen(t, p, "yyyy")
			if err := e.m.KillWindowOf(p.id); err != nil {
				t.Fatal(err)
			}
		}

		_, err = e.m.NewWindow(mux.NewWindowReq{Name: "noenv", Dir: e.dir, Argv: fixture("sleep"),
			Env: map[string]string{pidDirVar: e.pidDir}})
		differ(t, e, "envfile-required", "NewWindow(no EnvFile) error class", errClass(err), "error", "nil")
		panes, _ := e.m.ListManaged()
		same(t, e, "no listed pane after failures", len(panes), 0)
	})
}

// TestLiveness — a pane whose program exits, is killed, or gets Ctrl-C.
//
// Contract: neither backend keeps a dead pane: when the program exits by
// itself (any status) the pane leaves ListManaged, Dead is never reported,
// and the exit status is not available through Mux at all — pairmux reads
// exit codes from the journal (sentinels). KillWindowOf removes the pane from
// ListManaged before it returns and ends the program and its process group
// (a child it started, even one that holds no terminal or ignores SIGHUP:
// SIGHUP, then SIGKILL after a grace period); killing it again is an error.
// A program still running after the grace differs (deviation
// kill-busy-program). Ctrl-C (SendKeys "C-c")
// interrupts a program in cooked mode.
func TestLiveness(t *testing.T) {
	eachBackend(t, func(t *testing.T, e *endpoint) {
		// A program that exits at once may be gone before SetPaneOption could
		// name it (on both backends), so these panes are left unnamed.
		ok0 := e.create(t, "exit0", fixture("print", hexArg("bye\r\n"), "0"), unnamed)
		ok3 := e.create(t, "exit3", fixture("print", hexArg("bye\r\n"), "3"), unnamed)
		e.waitGone(t, ok0.id)
		e.waitGone(t, ok3.id)
		_, err := e.m.CapturePane(ok3.id, 0)
		same(t, e, "CapturePane(exited pane) error class", errClass(err), "error")

		// The pane's program starts a child in its process group whose stdio is
		// not the terminal (os/exec's default). On macOS such a child survived
		// tmux's hang-up of the pane: the kernel signals only the session
		// leader, and its exit no longer reaches the group once it was the
		// last process holding the terminal. A child that ignores SIGHUP
		// survives a hang-up on every OS unless SIGKILL follows.
		for _, variant := range []struct{ name, child string }{{"", "sleep"}, {"nohup", "sleep-nohup"}} {
			before := fixturePIDs(e.pidDir)
			args := []string{}
			if variant.name != "" {
				args = append(args, variant.name)
			}
			sp := e.create(t, "spawn", fixture("spawn", args...))
			e.waitScreen(t, sp, "SPAWN-READY")
			var spawnPID, childPID int
			waitFor(t, waitLong, "spawn and its child to record pids", func() (bool, string) {
				for pid, role := range fixturePIDs(e.pidDir) {
					if _, old := before[pid]; old {
						continue
					}
					switch role {
					case "spawn":
						spawnPID = pid
					case variant.child:
						childPID = pid
					}
				}
				return spawnPID > 0 && childPID > 0, ""
			})
			same(t, e, "KillWindowOf()", e.m.KillWindowOf(sp.id), error(nil))
			_, listed := e.listed(t, sp.id)
			same(t, e, "listed right after KillWindowOf", listed, false)
			waitFor(t, waitLong, "the pane's program to die after KillWindowOf", func() (bool, string) { return !alive(spawnPID), "" })
			// Both backends signal the pane's process group: SIGHUP, then SIGKILL
			// after a 2s grace for what is left of it.
			deadline := time.Now().Add(5 * time.Second)
			for alive(childPID) && time.Now().Before(deadline) {
				time.Sleep(20 * time.Millisecond)
			}
			same(t, e, "child ("+variant.child+") of the pane's program alive after KillWindowOf", alive(childPID), false)
			kill(childPID)
			same(t, e, "KillWindowOf(killed pane) error class", errClass(e.m.KillWindowOf(sp.id)), "error")
		}

		// A pane program that is itself still running after the grace (here:
		// it ignores SIGHUP) is SIGKILLed only by the built-in backend.
		if runtime.GOOS != "windows" {
			before := fixturePIDs(e.pidDir)
			busy := e.create(t, "busy", fixture("sleep-nohup"))
			e.waitScreen(t, busy, "SLEEP-READY")
			var busyPID int
			for pid, role := range fixturePIDs(e.pidDir) {
				if _, old := before[pid]; !old && role == "sleep-nohup" {
					busyPID = pid
				}
			}
			same(t, e, "KillWindowOf(busy program)", e.m.KillWindowOf(busy.id), error(nil))
			deadline := time.Now().Add(5 * time.Second)
			for alive(busyPID) && time.Now().Before(deadline) {
				time.Sleep(20 * time.Millisecond)
			}
			differ(t, e, "kill-busy-program", "SIGHUP-ignoring pane program alive after KillWindowOf", alive(busyPID), true, false)
			kill(busyPID)
		}

		if runtime.GOOS != "windows" {
			sl := e.create(t, "ctrlc", fixture("sleep"))
			e.waitScreen(t, sl, "SLEEP-READY")
			same(t, e, "SendKeys(C-c)", e.m.SendKeys(sl.id, "C-c"), error(nil))
			e.waitUnlisted(t, sl.id)
		}
	})
}

// TestKillServerKillsAll — KillServer with live panes.
//
// Contract: KillServer ends every pane's program, with its process group, and
// the server; afterwards
// HasSession is false, ListManaged is IsNoServer, and the server's socket
// (and, built-in, its lock and log) is gone — checked by every endpoint's
// cleanup, which also proves no fixture process survived.
func TestKillServerKillsAll(t *testing.T) {
	eachBackend(t, func(t *testing.T, e *endpoint) {
		var ps []*pane
		for _, n := range []string{"k1", "k2", "k3"} {
			ps = append(ps, e.create(t, n, fixture("sleep")))
		}
		for _, p := range ps {
			e.waitScreen(t, p, "SLEEP-READY")
		}
		// Children in a pane's process group that hold no terminal (see
		// TestLiveness): one that dies of SIGHUP, and on Unix one that ignores
		// it, which only SIGKILL ends (known bug kill-server-sigkill).
		spawns := [][]string{fixture("spawn")}
		if runtime.GOOS != "windows" {
			spawns = append(spawns, fixture("spawn", "nohup"))
		}
		for i, argv := range spawns {
			sp := e.create(t, fmt.Sprintf("s%d", i), argv)
			e.waitScreen(t, sp, "SPAWN-READY")
		}
		roleOf := func(want string) int {
			for pid, role := range fixturePIDs(e.pidDir) {
				if role == want {
					return pid
				}
			}
			return 0
		}
		waitFor(t, waitLong, "the spawned children to record their pids", func() (bool, string) {
			return roleOf("sleep") > 0 && (runtime.GOOS == "windows" || roleOf("sleep-nohup") > 0), ""
		})
		same(t, e, "KillServer()", e.m.KillServer(), error(nil))
		if nohup := roleOf("sleep-nohup"); nohup > 0 {
			deadline := time.Now().Add(5 * time.Second)
			for alive(nohup) && time.Now().Before(deadline) {
				time.Sleep(20 * time.Millisecond)
			}
			differ(t, e, "kill-server-sigkill", "SIGHUP-ignoring child of a pane's program alive after KillServer", alive(nohup), false, true)
			kill(nohup) // the built-in survivor, so the checks below see the rest
		}
		waitFor(t, waitLong, "HasSession() false", func() (bool, string) { return !e.m.HasSession(), "" })
		waitFor(t, waitLong, "server process to exit", func() (bool, string) { return !alive(e.serverPID), "" })
		sock := e.socketPaths()[0]
		_, err := os.Lstat(sock)
		differ(t, e, "tmux-socket-left", "socket file after KillServer", err == nil, true, false)
		if e.builtin() {
			// The log is removed on a clean exit on Unix; on Windows it stays
			// (known bug windows-log-left).
			logPath := e.socketPaths()[2]
			waitFor(t, waitLong, "log to settle", func() (bool, string) {
				_, err := os.Lstat(logPath)
				return err != nil || runtime.GOOS == "windows", ""
			})
			_, err := os.Lstat(logPath)
			osBug(t, e, "windows-log-left", "server log file after a clean exit", err == nil, runtime.GOOS == "windows")
		}
		for pid, role := range fixturePIDs(e.pidDir) {
			waitFor(t, waitLong, role+" to die with the server", func() (bool, string) { return !alive(pid), "" })
		}
		_, err = e.m.ListManaged()
		same(t, e, "ListManaged() after KillServer", errClass(err), "no-server")
	})
}

// TestPaneTTY — PaneTTY.
//
// Contract: a non-empty identifier, distinct per pane; on Unix the path of
// the pane's terminal device (a character device).
func TestPaneTTY(t *testing.T) {
	eachBackend(t, func(t *testing.T, e *endpoint) {
		a := e.create(t, "ttya", fixture("sleep"))
		b := e.create(t, "ttyb", fixture("sleep"))
		ta, errA := e.m.PaneTTY(a.id)
		tb, errB := e.m.PaneTTY(b.id)
		same(t, e, "PaneTTY errors", [2]error{errA, errB}, [2]error{nil, nil})
		same(t, e, "PaneTTY distinct and non-empty", ta != "" && tb != "" && ta != tb, true)
		if runtime.GOOS != "windows" {
			fi, err := os.Stat(ta)
			same(t, e, "PaneTTY is a character device", err == nil && fi.Mode()&os.ModeCharDevice != 0, true)
		}
	})
}

// TestKillServerAfterConcurrentStart — KillServer right after concurrent
// EnsureSession calls on a fresh endpoint.
//
// Contract: once KillServer has returned and the server has gone, no server
// answers on the endpoint again unless someone starts one. The built-in
// backend breaks it intermittently (known bug late-server-revival): every
// losing EnsureSession spawns a server process, and one still starting when
// the winner is killed takes the endpoint over. Run with
// PMXCONF_KNOWN_BUGS=1 to reproduce it.
func TestKillServerAfterConcurrentStart(t *testing.T) {
	eachBackendRaw(t, func(t *testing.T, e *endpoint) {
		if e.builtin() && os.Getenv("PMXCONF_KNOWN_BUGS") == "" {
			t.Skip("known bug late-server-revival (deviations_test.go); PMXCONF_KNOWN_BUGS=1 runs it")
		}
		rounds := 3
		if os.Getenv("PMXCONF_KNOWN_BUGS") != "" {
			rounds = 10 // the revival shows in about half of the rounds
		}
		for round := 0; round < rounds; round++ {
			var wg sync.WaitGroup
			for i := 0; i < 8; i++ {
				wg.Add(1)
				go func() { defer wg.Done(); _ = e.m.EnsureSession() }()
			}
			wg.Wait()
			if err := e.m.KillServer(); err != nil {
				t.Fatalf("round %d: KillServer: %v", round, err)
			}
			waitFor(t, waitLong, "HasSession() false", func() (bool, string) { return !e.m.HasSession(), "" })
			time.Sleep(1500 * time.Millisecond)
			if e.m.HasSession() {
				t.Errorf("round %d (%s): a server answers again 1.5s after KillServer", round, e.kind)
				_ = e.m.KillServer()
				waitFor(t, waitLong, "revived server to stop", func() (bool, string) { return !e.m.HasSession(), "" })
			}
		}
	})
}
