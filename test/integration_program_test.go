//go:build integration

package integration

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/output"
	"github.com/treeleaves30760/pairmux/internal/pty"
)

// Program terminals as a program that embeds pairmux drives them: an exact
// argv, a size of their own, an environment handed over on stdin, a bare
// environment, no output history, and the program's pid and exit status.

// pmxIn is pmx with stdin fed to the command.
func pmxIn(t *testing.T, e tenv, stdin []byte, args ...string) (output.Envelope, int) {
	t.Helper()
	if err := trackCleanupCommand(e, args); err != nil {
		t.Fatalf("capture writers before %v: %v", args, err)
	}
	defer func() {
		if err := trackCleanupCommand(e, args); err != nil {
			t.Errorf("capture writers after %v: %v", args, err)
		}
	}()
	cmd := exec.Command(binPath, append([]string{"--json"}, args...)...)
	cmd.Env = append(os.Environ(),
		"PAIRMUX_STATE_DIR="+e.state, "PAIRMUX_SOCKET="+e.socket, "HOME="+e.home, "PAIRMUX_BACKEND="+itBackend,
		"PAIRMUX_NOTIFY=", "PAIRMUX_NOTIFY_CMD=", "XDG_CONFIG_HOME="+filepath.Join(e.home, ".config"))
	if e.tmuxTmp != "" {
		cmd.Env = append(cmd.Env, runtimeRootEnv(e)...)
	}
	cmd.Stdin = bytes.NewReader(stdin)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	code := 0
	if err := cmd.Run(); err != nil {
		ee, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("exec %v: %v", args, err)
		}
		code = ee.ExitCode()
	}
	var env output.Envelope
	if err := json.Unmarshal(bytes.TrimSpace(out.Bytes()), &env); err != nil {
		t.Fatalf("bad JSON from %v: %v\nstdout=%q\nstderr=%q", args, err, out.String(), errb.String())
	}
	return env, code
}

func unixPrograms(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the programs these tests start are Unix ones (/bin/sh, /usr/bin/env)")
	}
}

// waitDead polls peek --json until the terminal is dead and returns that
// envelope. Every reply on the way must be a successful one, never "running"
// again once dead, and on the built-in backend never dead without its exit:
// what a host polling at 2 Hz relies on.
func waitDead(t *testing.T, e tenv, name string) output.Envelope {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		env, code := pmx(t, e, "peek", name)
		if code != 0 || !env.OK {
			t.Fatalf("peek %s while it ends: code=%d env=%+v", name, code, env)
		}
		if env.Status == "dead" {
			if builtinIT() && env.Exit == nil {
				t.Fatalf("peek %s: dead without exit: %+v", name, env)
			}
			if env.Pid != 0 {
				t.Fatalf("peek %s: dead with a pid: %+v", name, env)
			}
			return env
		}
		if env.Status != "running" || env.Pid == 0 {
			t.Fatalf("peek %s: %+v, want running with a pid until dead", name, env)
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s never ended", name)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// TestProgramArgvExact: everything after -- reaches the program as its argv,
// byte for byte, with no shell in between.
func TestProgramArgvExact(t *testing.T) {
	unixPrograms(t)
	e := newEnv(t, "")
	out := filepath.Join(t.TempDir(), "argv")
	args := []string{"a b", "", "it's", `"q"`, "ü 中文 😀", "--json", "--socket", "x", "--", "--help", "$HOME", `back\slash`, "new\nline", "*"}
	script := `out=$1; shift; for a in "$@"; do printf '%s\0' "$a"; done >"$out"`
	newArgs := append([]string{"new", "--name", "argv", "--", "/bin/sh", "-c", script, "sh", out}, args...)
	env, code := pmx(t, e, newArgs...)
	if code != 0 || !env.OK || env.Terminal != "argv" || env.Mode != "sentinel" {
		t.Fatalf("new: code=%d env=%+v", code, env)
	}
	waitDead(t, e, "argv")
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join(args, "\x00") + "\x00"
	if string(got) != want {
		t.Fatalf("argv arrived as %q, want %q", got, want)
	}
	// A program terminal: run refuses it, like --cmd.
	if env, code := pmx(t, e, "run", "argv", "echo x"); code == 0 || env.OK {
		t.Fatalf("run on an argv terminal: code=%d env=%+v", code, env)
	}
}

// TestProgramArgvRefusals: a program that cannot be started fails new and
// leaves no terminal behind; --cmd and -- are exclusive.
func TestProgramArgvRefusals(t *testing.T) {
	e := newEnv(t, "")
	for _, args := range [][]string{
		{"new", "--name", "nf", "--", "pmx-no-such-program-xyz", "arg"},
		{"new", "--name", "nf", "--", "./pmx-no-such-program"},
		{"new", "--name", "nf", "--cmd", "true", "--", "true"},
	} {
		env, code := pmx(t, e, args...)
		if code != 1 || env.Error == nil || env.Error.Code != output.CodeBadArgs {
			t.Fatalf("%q: code=%d env=%+v, want E_BAD_ARGS", args, code, env)
		}
	}
	if ls := pmx1(t, e, "ls"); len(ls.Terminals) != 0 {
		t.Fatalf("refused creates left terminals: %+v", ls.Terminals)
	}
}

// sizeReporter is a program that prints its terminal's size at start and on
// every SIGWINCH.
var sizeReporter = []string{"/bin/sh", "-c", `trap 'echo "size $(stty size)"' WINCH; echo "size $(stty size)"; while :; do sleep 0.1; done`}

// TestProgramSize: --size is the size the program starts at and the one the
// terminal returns to when the human who attached detaches, on both backends.
func TestProgramSize(t *testing.T) {
	unixPrograms(t)
	e := newEnv(t, "")
	newArgs := append([]string{"new", "--name", "sized", "--size", "100x30", "--"}, sizeReporter...)
	env, code := pmx(t, e, newArgs...)
	if code != 0 || env.Cols != 100 || env.Rows != 30 || env.Pid == 0 {
		t.Fatalf("new --size: code=%d env=%+v", code, env)
	}
	waitPeekContains(t, e, "sized", "size 30 100", 5*time.Second)
	if first := strings.SplitN(pmx1(t, e, "peek", "sized").Output, "\n", 2)[0]; first != "size 30 100" {
		t.Fatalf("the program's first look saw %q, want size 30 100 (no start-then-resize)", first)
	}

	// A person attaches at 150x45, then detaches (Ctrl-b d).
	// tmux attach refuses a client without a usable TERM, which CI does not set.
	attachEnv := append(humanEnv(e), "TERM=xterm-256color")
	p, err := pty.Start(pty.Options{Argv: []string{binPath, "attach", "sized"}, Env: attachEnv, Cols: 150, Rows: 45})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	go func() { _, _ = io.Copy(io.Discard, p) }()
	waitSize := func(cols, rows int) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for {
			env := pmx1(t, e, "peek", "sized")
			if env.Cols == cols && env.Rows == rows {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("size %dx%d, want %dx%d", env.Cols, env.Rows, cols, rows)
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	// tmux's status line takes a row of the client's.
	attachedRows := 45
	if !builtinIT() {
		attachedRows = 44
	}
	waitSize(150, attachedRows)
	waitPeekContains(t, e, "sized", fmt.Sprintf("size %d 150", attachedRows), 5*time.Second)
	if _, err := p.Write([]byte{0x02, 'd'}); err != nil {
		t.Fatal(err)
	}
	waitSize(100, 30)
	deadline := time.Now().Add(5 * time.Second)
	for !strings.HasSuffix(strings.TrimSpace(pmx1(t, e, "peek", "sized").Output), "size 30 100") {
		if time.Now().After(deadline) {
			t.Fatal("the program never saw 30x100 again")
		}
		time.Sleep(100 * time.Millisecond)
	}
	if row := lsRow(t, e, "sized"); row.Cols != 100 || row.Rows != 30 || row.Pid == 0 {
		t.Fatalf("ls row = %+v", row)
	}
}

func lsRow(t *testing.T, e tenv, name string) output.TerminalRow {
	t.Helper()
	for _, r := range pmx1(t, e, "ls").Terminals {
		if r.Name == name {
			return r
		}
	}
	t.Fatalf("ls has no %s", name)
	return output.TerminalRow{}
}

// envDump starts /usr/bin/env -0 as a program terminal (stdin is the
// --env-stdin input, nil for none) and returns the environment it printed.
func envDump(t *testing.T, e tenv, name string, stdin []byte, flags ...string) map[string]string {
	t.Helper()
	args := append(append([]string{"new", "--name", name}, flags...), "--", "/usr/bin/env", "-0")
	env, code := pmxIn(t, e, stdin, args...)
	if code != 0 || !env.OK {
		t.Fatalf("new %v: code=%d env=%+v", flags, code, env)
	}
	waitDead(t, e, name)
	raw, err := os.ReadFile(filepath.Join(terminalStatePath(e, name), "raw.log"))
	if err != nil {
		t.Fatal(err)
	}
	// The terminal turns each newline into CRLF; values with newlines get
	// theirs back.
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	out := map[string]string{}
	for _, kv := range strings.Split(strings.TrimSuffix(text, "\x00"), "\x00") {
		if k, v, ok := core.CutEnv(kv); ok {
			out[k] = v
		}
	}
	return out
}

// TestProgramEnvStdinAndBare: --env-stdin replaces the inherited environment
// with NUL-separated records from stdin; --bare adds none of pairmux's own
// variables; together the program's environment is exactly the records. None
// of it is written anywhere but where the program itself prints it.
func TestProgramEnvStdinAndBare(t *testing.T) {
	unixPrograms(t)
	e := newEnv(t, "")
	const secret = "pmx-secret-7f3a9c"
	// "=C:=..." is the form of Windows' hidden per-drive variables, which a
	// host passing its whole environment sends; harmless elsewhere.
	records := []string{"PATH=/usr/bin:/bin", "PMX_ODD=a b\nc=d ü", "PMX_EMPTY=", "PMX_SECRET=" + secret, `=C:=C:\pmx`}
	stdin := []byte(strings.Join(records, "\x00") + "\x00")
	want := map[string]string{"PATH": "/usr/bin:/bin", "PMX_ODD": "a b\nc=d ü", "PMX_EMPTY": "", "PMX_SECRET": secret, "=C:": `C:\pmx`}

	exact := envDump(t, e, "exact", stdin, "--env-stdin", "--bare")
	if len(exact) != len(want) {
		t.Fatalf("--env-stdin --bare environment = %q, want exactly %q", exact, want)
	}
	for k, v := range want {
		if exact[k] != v {
			t.Fatalf("%s = %q, want %q", k, exact[k], v)
		}
	}

	added := envDump(t, e, "added", stdin, "--env-stdin")
	for k, v := range want {
		if added[k] != v {
			t.Fatalf("--env-stdin: %s = %q, want %q", k, added[k], v)
		}
	}
	if added["PAIRMUX_NAME"] != "added" || added["PAIRMUX"] != "1" || added["TERM"] == "" {
		t.Fatalf("--env-stdin without --bare lacks pairmux's variables: %q", added)
	}
	if _, ok := added["HOME"]; ok {
		t.Fatalf("--env-stdin inherited this command's HOME: %q", added)
	}

	bare := envDump(t, e, "bare", nil, "--bare")
	if bare["HOME"] != e.home {
		t.Fatalf("--bare must inherit this command's environment: HOME=%q", bare["HOME"])
	}
	for _, k := range []string{"PAIRMUX_NAME", "PAIRMUX_SCOPE", "PAIRMUX_TERMINAL_DIR", "PAIRMUX_BUILTIN_PANE", "TMUX_PANE"} {
		if v, ok := bare[k]; ok {
			t.Fatalf("--bare set %s=%q", k, v)
		}
	}
	// Not nested: the program's own pairmux targets this command's endpoint,
	// as its environment says, not a layer below the terminal.
	if bare["PAIRMUX_SOCKET"] != e.socket {
		t.Fatalf("--bare PAIRMUX_SOCKET = %q, want the creator's %q", bare["PAIRMUX_SOCKET"], e.socket)
	}

	// Malformed input is refused without echoing it.
	env, code := pmxIn(t, e, []byte("PMX_OK=1\x00"+secret), "new", "--name", "bad", "--env-stdin", "--", "/usr/bin/env")
	if code != 1 || env.Error == nil || env.Error.Code != output.CodeBadArgs || strings.Contains(env.Error.Message, secret) {
		t.Fatalf("malformed --env-stdin: code=%d env=%+v", code, env)
	}

	// The secret is in the journals of the programs that printed it, nowhere
	// else pairmux keeps state.
	err := filepath.Walk(e.state, func(path string, fi os.FileInfo, err error) error {
		if err != nil || fi.IsDir() || filepath.Base(path) == "raw.log" {
			return err
		}
		if b, _ := os.ReadFile(path); bytes.Contains(b, []byte(secret)) {
			t.Errorf("the secret was written to %s", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestProgramNoLog: --no-log writes nothing the program prints to disk, while
// the screen, send, kill and status keep working, and the commands that read
// the output history say there is none.
func TestProgramNoLog(t *testing.T) {
	unixPrograms(t)
	e := newEnv(t, "")
	const marker = "pmx-nolog-output-4b1e"
	env, code := pmx(t, e, "new", "--name", "nl", "--no-log", "--", "/bin/sh", "-c", "echo "+marker+"; exec cat")
	if code != 0 || env.Status != "running" || env.Pid == 0 || !nextContains(env.Next, "pairmux peek nl --screen") {
		t.Fatalf("new --no-log: code=%d env=%+v", code, env)
	}
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(pmx1(t, e, "peek", "nl", "--screen").Output, marker) {
		if time.Now().After(deadline) {
			t.Fatal("the screen never showed the program's output")
		}
		time.Sleep(100 * time.Millisecond)
	}
	if env := pmx1(t, e, "peek", "nl"); env.Output != "" || !nextContains(env.Next, "--no-log") || env.Status != "running" {
		t.Fatalf("peek of a --no-log terminal = %+v", env)
	}
	if env, code := pmx(t, e, "log", "nl"); code != 0 || env.Output != "" || !nextContains(env.Next, "--no-log") {
		t.Fatalf("log: code=%d env=%+v", code, env)
	}
	if env, code := pmx(t, e, "wait", "nl", "--pattern", "x"); code != 1 || env.Error == nil || env.Error.Code != output.CodeBadArgs {
		t.Fatalf("wait --pattern: code=%d env=%+v", code, env)
	}
	if env, code := pmx(t, e, "send", "nl", "--text", "typed-"+marker, "--enter"); code != 0 || env.Status != "sent" {
		t.Fatalf("send: code=%d env=%+v", code, env)
	}
	deadline = time.Now().Add(10 * time.Second)
	for strings.Count(pmx1(t, e, "peek", "nl", "--screen").Output, "typed-"+marker) < 2 { // echoed, then cat's copy
		if time.Now().After(deadline) {
			t.Fatal("send never reached the program")
		}
		time.Sleep(100 * time.Millisecond)
	}
	dir := terminalStatePath(e, "nl")
	if fi, err := os.Stat(filepath.Join(dir, "raw.log")); err == nil && fi.Size() != 0 {
		t.Fatalf("raw.log holds %d bytes", fi.Size())
	}
	if _, err := os.Stat(filepath.Join(dir, "raw.timing")); err == nil {
		t.Fatal("raw.timing exists")
	}
	var meta struct {
		NoLog bool `json:"no_log"`
	}
	if b, err := os.ReadFile(filepath.Join(dir, "meta.json")); err != nil || json.Unmarshal(b, &meta) != nil || !meta.NoLog {
		t.Fatalf("meta.json does not record no_log: %s, %v", b, err)
	}
	if env, code := pmx(t, e, "kill", "nl"); code != 0 || !env.OK {
		t.Fatalf("kill: code=%d env=%+v", code, env)
	}
	err := filepath.Walk(e.state, func(path string, fi os.FileInfo, err error) error {
		if err == nil && !fi.IsDir() {
			if b, _ := os.ReadFile(path); bytes.Contains(b, []byte(marker)) {
				t.Errorf("output reached %s", path)
			}
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// humanPeek is peek's human-readable reply.
func humanPeek(t *testing.T, e tenv, name string) string {
	t.Helper()
	cmd := exec.Command(binPath, "peek", name)
	cmd.Env = append(humanEnv(e), "PAIRMUX_NOTIFY=")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("peek %s: %v: %s", name, err, out)
	}
	return string(out)
}
