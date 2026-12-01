//go:build integration

// Package conformance is the parity contract of internal/mux.Mux: one suite
// that calls every Mux method directly (not through the CLI) and runs the same
// assertions against every terminal backend available on the machine — tmux
// (internal/tmux) and the built-in multiplexer (internal/muxd).
//
// Each test states, in its doc comment, what both backends must guarantee.
// Where they legitimately differ today, the difference is a named entry in the
// deviation table (deviations_test.go) and the assertion expects each backend's
// own documented behaviour: the suite passes while stating every known gap, a
// new difference fails, and a gap that closes fails too until its entry is
// removed. Known bugs are entries marked Bug, asserted as they behave today.
//
// Backends: PAIRMUX_IT_BACKEND=tmux|builtin selects one (CI's builtin job sets
// it); unset, every available backend runs. tmux missing skips the tmux half;
// Windows runs the built-in backend only.
//
// Production fidelity: the tmux backend starts panes through pairmux's own
// executable (the __pane-exec helper) and the built-in backend spawns its server
// as `<executable> __muxd`. A go test binary is refused as the pane helper, so
// TestMain copies itself to a temporary "pmxconf" executable and re-executes as
// that copy, which dispatches both hidden subcommands exactly as cmd/pairmux
// does, plus the fixture programs the panes run (fixture_test.go).
package conformance

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/treeleaves30760/pairmux/internal/mux"
	"github.com/treeleaves30760/pairmux/internal/muxd"
	"github.com/treeleaves30760/pairmux/internal/paneexec"
)

const (
	// reexecEnv marks the copy TestMain re-executed; its value is the
	// suite's private temporary root.
	reexecEnv = "PMXCONF_ROOT"
	// fixtureCmd is the hidden subcommand fixtures run under.
	fixtureCmd = "__pmxconf-fixture"
	// inheritedVar is set in the suite's own environment so tests can check
	// that a pane inherits the creating process's environment.
	inheritedVar = "PMXCONF_INHERITED"
	inheritedVal = "from the creating process"
)

var (
	// exe is the re-executed copy: the helper, server and fixture binary.
	exe string
	// root is the suite's private temporary root (HOME, runtime dirs, races).
	root string
	// runtimeRoot is TMUX_TMPDIR and PAIRMUX_TMPDIR: short, for socket paths.
	runtimeRoot string
	// selected is the backends under test, decided once in TestMain.
	selected []string
	// skipped explains a backend that is not under test.
	skipped = map[string]string{}
)

func TestMain(m *testing.M) {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case muxd.ServeCommand:
			recordServer(os.Args[2:])
			os.Exit(muxd.ServeMain(os.Args[2:]))
		case paneexec.Command:
			os.Exit(paneexec.Main(os.Args[2:]))
		case fixtureCmd:
			os.Exit(fixtureMain(os.Args[2:]))
		}
	}
	if r := os.Getenv(reexecEnv); r != "" {
		os.Exit(runSuite(m, r))
	}
	os.Exit(reexec())
}

// reexec prepares the hermetic environment, copies this binary to a name
// paneexec accepts as the pane helper, and runs the suite in that copy.
func reexec() int {
	base := os.TempDir()
	if runtime.GOOS != "windows" {
		base = "/tmp" // socket paths are limited to ~100 bytes; macOS TMPDIR is deep
	}
	r, err := os.MkdirTemp(base, "pmxconf-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "conformance: mktemp:", err)
		return 1
	}
	defer os.RemoveAll(r)
	self, err := os.Executable()
	if err != nil {
		fmt.Fprintln(os.Stderr, "conformance: executable:", err)
		return 1
	}
	name := "pmxconf"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	copyPath := filepath.Join(r, "bin", name)
	if err := copyFile(self, copyPath); err != nil {
		fmt.Fprintln(os.Stderr, "conformance: copy test binary:", err)
		return 1
	}
	for _, d := range []string{"home", "run", "race", "servers"} {
		if err := os.MkdirAll(filepath.Join(r, d), 0o700); err != nil {
			fmt.Fprintln(os.Stderr, "conformance:", err)
			return 1
		}
	}
	cmd := exec.Command(copyPath, os.Args[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.Env = hermeticEnv(os.Environ(), r)
	code := 0
	if err := cmd.Run(); err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			fmt.Fprintln(os.Stderr, "conformance: run suite:", err)
			return 1
		}
	}
	// Race reports from the built-in servers and fixture processes (and this
	// suite's own, whose exit code already says so) land in files: a server's
	// stderr is a log it deletes on a clean exit.
	if races := raceReports(filepath.Join(r, "race")); races != "" {
		fmt.Fprintln(os.Stderr, "conformance: data races reported by suite processes:\n"+races)
		if code == 0 {
			code = 66
		}
	}
	return code
}

// hermeticEnv is the environment the suite (and everything it starts) runs
// with: no user tmux configuration (tmux reads ~/.tmux.conf and
// $XDG_CONFIG_HOME/tmux/tmux.conf; HOME is a fresh directory), private runtime
// roots for both backends' sockets, a plain /bin/sh, and none of the variables
// that would tie it to a pairmux or tmux the developer is running inside.
func hermeticEnv(environ []string, r string) []string {
	drop := map[string]bool{
		"TMUX": true, "TMUX_PANE": true, "TMUX_TMPDIR": true, "PAIRMUX_TMPDIR": true,
		"HOME": true, "XDG_CONFIG_HOME": true, "SHELL": true, "GORACE": true,
		"PAIRMUX_BACKEND": true, "PAIRMUX_SOCKET": true, "PAIRMUX_STATE_DIR": true,
		muxd.BuiltinPaneEnv: true, inheritedVar: true, reexecEnv: true,
	}
	var env []string
	for _, kv := range environ {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "PAIRMUX_TERMINAL") || drop[k] {
			continue
		}
		env = append(env, kv)
	}
	home := filepath.Join(r, "home")
	env = append(env,
		reexecEnv+"="+r,
		"HOME="+home,
		"XDG_CONFIG_HOME="+filepath.Join(home, ".config"),
		"TMUX_TMPDIR="+filepath.Join(r, "run"),
		"PAIRMUX_TMPDIR="+filepath.Join(r, "run"),
		"GORACE=log_path="+filepath.Join(r, "race", "race")+" halt_on_error=0",
		inheritedVar+"="+inheritedVal,
	)
	if runtime.GOOS == "windows" {
		env = append(env, "USERPROFILE="+home)
	} else {
		env = append(env, "SHELL=/bin/sh")
	}
	return env
}

func runSuite(m *testing.M, r string) int {
	root = r
	runtimeRoot = filepath.Join(r, "run")
	var err error
	if exe, err = os.Executable(); err != nil {
		fmt.Fprintln(os.Stderr, "conformance: executable:", err)
		return 1
	}
	// cmd/pairmux enables the pane helper the same way; this binary dispatches
	// paneexec.Command in TestMain.
	paneexec.Enable()
	selectBackends()
	return m.Run()
}

func selectBackends() {
	_, lookErr := exec.LookPath("tmux")
	want := os.Getenv("PAIRMUX_IT_BACKEND")
	for _, b := range []string{mux.BackendTmux, mux.BackendBuiltin} {
		switch {
		case want != "" && want != b:
			skipped[b] = "PAIRMUX_IT_BACKEND=" + want
		case b == mux.BackendTmux && runtime.GOOS == "windows":
			skipped[b] = "tmux does not run on Windows"
		case b == mux.BackendTmux && lookErr != nil:
			skipped[b] = "tmux not installed"
		default:
			selected = append(selected, b)
		}
	}
}

func copyFile(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o700)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func raceReports(dir string) string {
	entries, _ := os.ReadDir(dir)
	var b strings.Builder
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil || len(strings.TrimSpace(string(data))) == 0 {
			continue
		}
		fmt.Fprintf(&b, "--- %s\n%s\n", e.Name(), data)
	}
	return b.String()
}

// recordServer notes, before it does anything else, that a built-in server
// process started for an endpoint: root/servers/<socket>/<pid>. It lets tests
// count every server process a burst of EnsureSession calls spawned —
// including any that lose the race and exit at once — and prove that each
// one is gone after KillServer.
func recordServer(args []string) {
	r := os.Getenv(reexecEnv)
	socket := ""
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "--socket" {
			socket = args[i+1]
		}
	}
	if r == "" || socket == "" {
		return
	}
	dir := filepath.Join(r, "servers", socket)
	if os.MkdirAll(dir, 0o700) == nil {
		_ = os.WriteFile(filepath.Join(dir, strconv.Itoa(os.Getpid())), nil, 0o600)
	}
}
