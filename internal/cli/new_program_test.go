package cli

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/treeleaves30760/pairmux/internal/output"
)

func TestSplitProgramArgv(t *testing.T) {
	for _, tt := range []struct {
		args       []string
		flags      []string
		argv       []string
		hasArgv    bool
		parsedName string
	}{
		{args: []string{"--name", "a"}, flags: []string{"--name", "a"}},
		{args: []string{"--name", "a", "--", "prog", "--json", "--", ""},
			flags: []string{"--name", "a"}, argv: []string{"prog", "--json", "--", ""}, hasArgv: true},
		// A value flag's value is never the separator.
		{args: []string{"--cmd", "--", "--name", "b"}, flags: []string{"--cmd", "--", "--name", "b"}},
		{args: []string{"--cmd=x", "--", "p"}, flags: []string{"--cmd=x"}, argv: []string{"p"}, hasArgv: true},
		{args: []string{"--bare", "--"}, flags: []string{"--bare"}, argv: []string{}, hasArgv: true},
	} {
		flags, argv, has := splitProgramArgv(tt.args)
		if !reflect.DeepEqual(flags, tt.flags) || has != tt.hasArgv || (has && !reflect.DeepEqual(argv, tt.argv)) {
			t.Errorf("splitProgramArgv(%q) = %q, %q, %v; want %q, %q, %v", tt.args, flags, argv, has, tt.flags, tt.argv, tt.hasArgv)
		}
	}
}

func TestParseTermSize(t *testing.T) {
	for in, want := range map[string][2]int{"120x40": {120, 40}, "80X24": {80, 24}, "10x2": {10, 2}, "1000x1000": {1000, 1000}} {
		c, r, err := parseTermSize(in)
		if err != nil || c != want[0] || r != want[1] {
			t.Errorf("parseTermSize(%q) = %d, %d, %v", in, c, r, err)
		}
	}
	for _, bad := range []string{"", "120", "x40", "120x", "9x40", "120x1", "1001x40", "120x1001", "-1x5", "a x b", "120x40x2"} {
		if _, _, err := parseTermSize(bad); err == nil {
			t.Errorf("parseTermSize(%q) accepted", bad)
		}
	}
}

func TestParseEnvRecords(t *testing.T) {
	for _, tt := range []struct {
		in   string
		want []string
	}{
		{"", []string{}},
		{"A=1", []string{"A=1"}},
		{"A=1\x00", []string{"A=1"}},
		{"A=1\x00B=\x00C=x=y\nz\x00", []string{"A=1", "B=", "C=x=y\nz"}},
		{"A=1\x00A=2", []string{"A=1", "A=2"}},
		// A Windows environment's hidden per-drive variables.
		{"=C:=C:\\Users\\x\x00=D:=D:\\\x00A=1", []string{`=C:=C:\Users\x`, `=D:=D:\`, "A=1"}},
	} {
		got, err := parseEnvRecords([]byte(tt.in))
		if err != nil || got == nil || !reflect.DeepEqual(got, tt.want) {
			t.Errorf("parseEnvRecords(%q) = %q, %v; want %q", tt.in, got, err, tt.want)
		}
	}
	for _, bad := range []string{"NOEQUALS", "A=1\x00secret-value", "=v", "=", "==v", "A=1\x00\x00B=2", "\x00"} {
		_, err := parseEnvRecords([]byte(bad))
		if err == nil {
			t.Errorf("parseEnvRecords(%q) accepted", bad)
			continue
		}
		// Never quote the input: it may be a secret.
		if strings.Contains(err.Error(), "secret-value") || strings.Contains(err.Error(), "NOEQUALS") {
			t.Errorf("error quotes the input: %v", err)
		}
	}
}

func TestReadEnvStdinRefusesATerminal(t *testing.T) {
	old := envStdin
	defer func() { envStdin = old }()
	envStdin = func() (io.Reader, bool) { return strings.NewReader("A=1"), true }
	if _, err := readEnvStdin(); err == nil || !strings.Contains(err.Error(), "terminal") {
		t.Fatalf("readEnvStdin from a terminal = %v", err)
	}
	envStdin = func() (io.Reader, bool) { return strings.NewReader("A=1\x00B=2\x00"), false }
	if env, err := readEnvStdin(); err != nil || !reflect.DeepEqual(env, []string{"A=1", "B=2"}) {
		t.Fatalf("readEnvStdin = %q, %v", env, err)
	}
	envStdin = func() (io.Reader, bool) { return bytes.NewReader(make([]byte, maxEnvStdin+1)), false }
	if _, err := readEnvStdin(); err == nil {
		t.Fatal("an oversized environment was accepted")
	}
}

func TestQuotedArgv(t *testing.T) {
	got := quotedArgv([]string{"rm", "-rf", "a b", "", "it's", "$HOME"})
	want := `rm -rf 'a b' '' 'it'\''s' '$HOME'`
	if got != want {
		t.Fatalf("quotedArgv = %s, want %s", got, want)
	}
}

func TestResolveProgram(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses Unix executable bits")
	}
	dir := t.TempDir()
	prog := filepath.Join(dir, "tool")
	if err := os.WriteFile(prog, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "data"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	env := []string{"PATH=" + dir}
	if got, err := resolveProgram("tool", "/", env); err != nil || got != "tool" {
		t.Errorf("bare name = %q, %v; want it unchanged", got, err)
	}
	if got, err := resolveProgram("./tool", dir, nil); err != nil || got != prog {
		t.Errorf("relative path = %q, %v; want %q", got, err, prog)
	}
	if got, err := resolveProgram(prog, "/", nil); err != nil || got != prog {
		t.Errorf("absolute path = %q, %v", got, err)
	}
	for _, tt := range []struct {
		argv0 string
		env   []string
	}{
		{"nosuch-pmx-tool", env},
		{"tool", []string{"HOME=/"}}, // no PATH: not this command's either
		{"./data", nil},              // not executable
		{"./missing", nil},
	} {
		if got, err := resolveProgram(tt.argv0, dir, tt.env); err == nil {
			t.Errorf("resolveProgram(%q, %q) = %q, want an error", tt.argv0, tt.env, got)
		}
	}
}

// new's argument errors are reported before any multiplexer is contacted
// (newTestCtx's tmux socket does not exist).
func TestNewRefusesBadProgramArguments(t *testing.T) {
	for _, tt := range []struct {
		args []string
		rc   int
		want string
	}{
		{[]string{"--name", "a", "--"}, 2, "nothing after --"},
		{[]string{"--name", "a", "--", ""}, 1, "empty"},
		{[]string{"--name", "a", "--cmd", "x", "--", "y"}, 1, "mutually exclusive"},
		{[]string{"--name", "a", "--bare"}, 1, "need a program"},
		{[]string{"--name", "a", "--no-log"}, 1, "need a program"},
		{[]string{"--name", "a", "--size", "5x5", "--", "true"}, 1, "--size"},
		{[]string{"--name", "a", "prog"}, 2, "go after --"},
		{[]string{"--name", "a", "--", "nosuch-pmx-program-xyz"}, 1, "not found"},
	} {
		var buf bytes.Buffer
		c := newTestCtx(&buf, true)
		rc := c.cmdNew(tt.args)
		e := decode(t, &buf)
		if rc != tt.rc || e.OK || e.Error == nil || e.Error.Code != output.CodeBadArgs ||
			!strings.Contains(e.Error.Message+" "+e.Error.Hint, tt.want) {
			t.Errorf("new %q: rc=%d envelope=%+v; want rc %d mentioning %q", tt.args, rc, e, tt.rc, tt.want)
		}
	}
}

func TestNoLogNext(t *testing.T) {
	if n := noLogNext("w", true); len(n) != 3 || !strings.Contains(n[1], "pairmux peek w --screen") {
		t.Errorf("alive = %q", n)
	}
	if n := noLogNext("w", false); len(n) != 2 || !strings.Contains(n[0], "--no-log") || n[1] != "pairmux new" {
		t.Errorf("dead = %q", n)
	}
}

func TestEnvLookupWithDriveVariables(t *testing.T) {
	env := []string{`=C:=C:\Users\x`, "PATH=/bin", `=D:=D:\`}
	if v, ok := envLookup(env, "=C:"); !ok || v != `C:\Users\x` {
		t.Errorf("envLookup(=C:) = %q, %v", v, ok)
	}
	if v, ok := envLookup(env, "PATH"); !ok || v != "/bin" {
		t.Errorf("envLookup(PATH) = %q, %v", v, ok)
	}
	if v, ok := envLookup(env, ""); ok {
		t.Errorf("envLookup of an empty name found %q", v)
	}
}
