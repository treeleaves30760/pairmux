package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/pty"
)

// What `new` takes beyond a name and a directory, for a program that embeds
// pairmux as much as for an agent: an exact argv (no shell in between), a size
// of the terminal's own, an environment handed over on stdin, a bare
// environment, and no output history. See newUsage and the new --help text.

// newValueFlags are new's flags that take a value: splitProgramArgv must skip
// their values when it looks for the "--" that starts the program's argv.
var newValueFlags = map[string]bool{"name": true, "cwd": true, "cmd": true, "size": true}

// splitProgramArgv splits new's arguments at the first "--" in a flag
// position: what precedes it are new's own flags, what follows is the
// program's argv, taken verbatim (a "--json" or "--help" there is the
// program's). hasArgv reports whether there was such a "--".
func splitProgramArgv(args []string) (flags, argv []string, hasArgv bool) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			return args[:i], append([]string{}, args[i+1:]...), true
		}
		if len(a) > 1 && a[0] == '-' {
			if name, _, hasVal := splitFlag(a); newValueFlags[name] && !hasVal {
				i++ // its value, whatever it looks like
			}
		}
	}
	return args, nil, false
}

// Size bounds for new --size. The upper bounds keep a terminal's screen and
// scrollback (which scale with its width) to a sane size.
const (
	minCols, maxCols = 10, 1000
	minRows, maxRows = 2, 1000
)

// parseTermSize parses new --size's "COLSxROWS" within the bounds above.
func parseTermSize(s string) (cols, rows int, err error) {
	cs, rs, ok := strings.Cut(strings.ToLower(s), "x")
	if !ok {
		return 0, 0, fmt.Errorf("bad --size %q: want COLSxROWS, e.g. 120x40", s)
	}
	cols, err1 := strconv.Atoi(cs)
	rows, err2 := strconv.Atoi(rs)
	if err1 != nil || err2 != nil {
		return 0, 0, fmt.Errorf("bad --size %q: want COLSxROWS, e.g. 120x40", s)
	}
	if cols < minCols || cols > maxCols || rows < minRows || rows > maxRows {
		return 0, 0, fmt.Errorf("bad --size %q: columns must be %d-%d and rows %d-%d", s, minCols, maxCols, minRows, maxRows)
	}
	return cols, rows, nil
}

// maxEnvStdin bounds the environment read by --env-stdin. It is far above
// what any OS lets a process start with.
const maxEnvStdin = 4 << 20

// envStdin is where --env-stdin reads from, and whether that is an
// interactive terminal (refused: nobody types an environment NUL-separated).
// A variable so tests can substitute it.
var envStdin = func() (io.Reader, bool) { return os.Stdin, stdinIsTerminal() }

// stdinIsTerminal reports whether standard input is a terminal. /dev/null is
// a character device too, but an empty environment is a legitimate request.
func stdinIsTerminal() bool {
	if !isTerminal(os.Stdin) {
		return false
	}
	fi, err := os.Stdin.Stat()
	if err != nil {
		return true
	}
	if null, err := os.Stat(os.DevNull); err == nil && os.SameFile(fi, null) {
		return false
	}
	return true
}

// readEnvStdin reads and parses --env-stdin's environment. Its errors never
// quote the input: it holds secrets.
func readEnvStdin() ([]string, error) {
	r, tty := envStdin()
	if tty {
		return nil, errors.New("--env-stdin reads NUL-separated KEY=VALUE records from standard input, which is a terminal; pipe the environment in")
	}
	data, err := io.ReadAll(io.LimitReader(r, maxEnvStdin+1))
	if err != nil {
		return nil, fmt.Errorf("--env-stdin: read standard input: %v", err)
	}
	if len(data) > maxEnvStdin {
		return nil, fmt.Errorf("--env-stdin: the environment exceeds %d bytes", maxEnvStdin)
	}
	return parseEnvRecords(data)
}

// parseEnvRecords parses NUL-separated KEY=VALUE records. One trailing NUL is
// allowed (NUL-terminated records); empty input is an empty environment. A
// record without "=" or with an empty key is refused, naming only its
// position. A later record for a key overrides an earlier one, as in any
// environment.
func parseEnvRecords(data []byte) ([]string, error) {
	env := []string{} // non-nil: it replaces the caller's environment
	if len(data) == 0 {
		return env, nil
	}
	data = bytes.TrimSuffix(data, []byte{0})
	for i, rec := range bytes.Split(data, []byte{0}) {
		// A name may start with '=' (Windows' hidden per-drive variables,
		// "=C:=C:\..."): core.CutEnv reads it as Go's Windows support does.
		if _, _, ok := core.CutEnv(string(rec)); !ok {
			what := "has no '='"
			if bytes.IndexByte(rec, '=') >= 0 {
				what = "has an empty name"
			}
			return nil, fmt.Errorf("--env-stdin: record %d %s (want NUL-separated KEY=VALUE records)", i+1, what)
		}
		env = append(env, string(rec))
	}
	return env, nil
}

// quotedArgv renders an argv as one POSIX shell command line that parses back
// into the same words: what the approval policy matches a program terminal's
// argv against, so a rule written for --cmd matches the same program given
// after --.
func quotedArgv(argv []string) string {
	words := make([]string, len(argv))
	for i, a := range argv {
		words[i] = quoteToken(a)
	}
	return strings.Join(words, " ")
}

// envLookup returns the value of key in env (case-insensitively on Windows).
func envLookup(env []string, key string) (string, bool) {
	val, found := "", false
	for _, kv := range env {
		k, v, ok := core.CutEnv(kv)
		if ok && (k == key || (runtime.GOOS == "windows" && strings.EqualFold(k, key))) {
			val, found = v, true
		}
	}
	return val, found
}

// resolveProgram checks that argv0 names a program that can be started, so
// `new` fails instead of leaving a dead terminal behind, and returns the
// argv[0] to start it with. A bare name is looked up in the PATH of the
// program's own environment (base), never this command's when base lacks
// one. A relative path with a separator is made absolute against the
// terminal's working directory, where the program is started: it is the only
// change made to the argv.
func resolveProgram(argv0, cwd string, base []string) (string, error) {
	if strings.ContainsAny(argv0, `/\`) || filepath.IsAbs(argv0) {
		p := argv0
		if !filepath.IsAbs(p) {
			if abs, err := filepath.Abs(filepath.Join(cwd, p)); err == nil {
				p = abs
			}
		}
		if _, err := pty.LookPath(p, base); err != nil {
			return "", fmt.Errorf("program %q is not an executable file", argv0)
		}
		return p, nil
	}
	if path, ok := envLookup(base, "PATH"); !ok || path == "" {
		return "", fmt.Errorf("program %q: the program's environment has no PATH to find it in; give its path", argv0)
	}
	if _, err := pty.LookPath(argv0, base); err != nil {
		return "", fmt.Errorf("program %q not found in the PATH of the program's environment", argv0)
	}
	return argv0, nil
}

// noLogNext replaces the next steps that would read the output history of a
// terminal created with --no-log, which keeps none.
func noLogNext(name string, alive bool) []string {
	if !alive {
		return []string{fmt.Sprintf("%s kept no output history (created with --no-log)", name), "pairmux new"}
	}
	return []string{
		fmt.Sprintf("%s keeps no output history (created with --no-log): look at its screen", name),
		fmt.Sprintf("pairmux peek %s --screen", name),
		fmt.Sprintf("pairmux send %s --text ... --enter", name),
	}
}
