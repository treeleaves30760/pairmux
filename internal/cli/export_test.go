package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/export"
	"github.com/treeleaves30760/pairmux/internal/journal"
	"github.com/treeleaves30760/pairmux/internal/output"
)

func TestWriteExportFileOverwriteAndMode(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "out.cast")
	write := func(s string) func(io.Writer) (*export.Stats, error) {
		return func(w io.Writer) (*export.Stats, error) {
			_, err := io.WriteString(w, s)
			return &export.Stats{}, err
		}
	}
	mode := func() os.FileMode {
		fi, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		return fi.Mode().Perm()
	}
	if _, err := writeExportFile(path, false, write("one")); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && mode() != 0o600 {
		t.Errorf("mode %v, want 0600", mode())
	}
	if _, err := writeExportFile(path, false, write("two")); !errors.Is(err, os.ErrExist) {
		t.Fatalf("second write without --force: %v", err)
	}
	if b, _ := os.ReadFile(path); string(b) != "one" {
		t.Fatalf("existing file changed: %q", b)
	}
	// --force over a world-readable file still yields 0600.
	_ = os.Chmod(path, 0o644)
	if _, err := writeExportFile(path, true, write("three")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != "three" {
		t.Fatalf("not replaced: %q", b)
	}
	if runtime.GOOS != "windows" && mode() != 0o600 {
		t.Errorf("forced mode %v, want 0600", mode())
	}
	// A failed export leaves nothing behind, and the old file intact.
	boom := func(w io.Writer) (*export.Stats, error) {
		_, _ = io.WriteString(w, "partial")
		return nil, errors.New("boom")
	}
	if _, err := writeExportFile(path, true, boom); err == nil {
		t.Fatal("error swallowed")
	}
	if b, _ := os.ReadFile(path); string(b) != "three" {
		t.Fatalf("failed --force export touched the file: %q", b)
	}
	fresh := filepath.Join(dir, "fresh.html")
	if _, err := writeExportFile(fresh, false, boom); err == nil {
		t.Fatal("error swallowed")
	}
	if _, err := os.Stat(fresh); !os.IsNotExist(err) {
		t.Fatal("partial file left behind")
	}
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), ".pairmux-export-") {
			t.Fatalf("temp file left: %s", e.Name())
		}
	}
}

func TestCmdSpan(t *testing.T) {
	ec := 0
	evs := []core.Event{
		{Type: core.EvCmdStart, CmdID: 1, Offset: 10},
		{Type: core.EvCmdEnd, CmdID: 1, Offset: 50, ExitCode: &ec},
		{Type: core.EvCmdStart, CmdID: 2, Offset: 60},
		{Type: core.EvCmdStart, CmdID: 3, Offset: 90},
		{Type: core.EvCmdEnd, CmdID: 3, Offset: 120, ExitCode: &ec},
	}
	cases := []struct {
		a, b     int
		from, to int64
		ok       bool
	}{
		{1, 1, 10, 50, true},
		{2, 2, 60, 90, true}, // no end recorded: up to the next start
		{1, 3, 10, 120, true},
		{2, -1, 60, -1, true},
		{3, 9, 90, -1, true}, // B does not exist: to the end
		{7, 7, 0, 0, false},
	}
	for _, c := range cases {
		from, to, ok := cmdSpan(evs, c.a, c.b)
		if from != c.from || to != c.to || ok != c.ok {
			t.Errorf("cmdSpan(%d,%d) = %d,%d,%v want %d,%d,%v", c.a, c.b, from, to, ok, c.from, c.to, c.ok)
		}
	}
}

func TestExportArgParsers(t *testing.T) {
	if c, r, err := parseSize("120x40"); err != nil || c != 120 || r != 40 {
		t.Errorf("parseSize: %d %d %v", c, r, err)
	}
	for _, bad := range []string{"120", "0x5", "x", "5000x10"} {
		if _, _, err := parseSize(bad); err == nil {
			t.Errorf("parseSize(%q) accepted", bad)
		}
	}
	for in, want := range map[string]int64{"100": 100, "64MB": 64 << 20, "2g": 2 << 30, "512KiB": 512 << 10} {
		if got, err := parseByteSize(in); err != nil || got != want {
			t.Errorf("parseByteSize(%q) = %d %v", in, got, err)
		}
	}
	if _, err := parseByteSize("lots"); err == nil {
		t.Error("parseByteSize accepted junk")
	}
	now := time.Date(2026, 12, 1, 9, 8, 7, 0, time.UTC)
	if got := defaultExportName("worker/tests", false, now); got != "worker_tests-20261201-090807" {
		t.Errorf("name %q", got)
	}
	if got := defaultExportName("b", true, now); got != "b.prev-20261201-090807" {
		t.Errorf("name %q", got)
	}
}

func TestExportUsageErrors(t *testing.T) {
	for _, args := range [][]string{
		{"t1"},                     // no format
		{"t1", "--cast", "--html"}, // two formats
		{"t1", "--cast", "--cmd", "1", "--range", "1:2"},
		{"t1", "--cast", "--no-redact", "--redact", "x"},
		{"--cast"},
	} {
		var buf bytes.Buffer
		c := newTestCtx(&buf, true)
		if rc := c.cmdExport(args); rc != 2 {
			t.Errorf("%v: rc %d, want 2 (%s)", args, rc, buf.String())
		}
	}
	var buf bytes.Buffer
	c := newTestCtx(&buf, true)
	if rc := c.cmdExport([]string{"t1", "--cast", "-o", "-"}); rc != 2 {
		t.Errorf("-o - with --json: rc %d", rc)
	}
	buf.Reset()
	c = newTestCtx(&buf, false)
	if rc := c.dispatch([]string{"export", "--help"}); rc != 0 || !strings.Contains(buf.String(), "best effort") {
		t.Errorf("--help: rc %d %q", rc, buf.String())
	}
}

// End to end over a dead terminal's journal (no server): both formats, the
// overwrite refusal, --cmd, --prev. Needs the tmux binary for liveness.
func TestExportDeadTerminal(t *testing.T) {
	var buf bytes.Buffer
	c, ns := newPruneCtx(t, &buf)
	dir := mkDeadTerminal(t, ns, "dead1", 0)
	raw := "$ echo hi\r\nhi\r\nexport GITHUB_TOKEN=ghp_aB3dE5fG7hI9jK1lM3nO5pQ7rS9tU1vW3xY5\r\n"
	if err := os.WriteFile(filepath.Join(dir, "raw.log"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	j := &journal.Journal{Dir: dir}
	ec := 0
	_ = j.AppendEvent(core.Event{Type: core.EvCmdStart, CmdID: 1, Offset: 0, Text: "echo hi"})
	_ = j.AppendEvent(core.Event{Type: core.EvCmdEnd, CmdID: 1, Offset: 15, ExitCode: &ec})
	_ = j.AppendEvent(core.Event{Type: core.EvCmdStart, CmdID: 2, Offset: 15, Text: "export GITHUB_TOKEN=ghp_aB3dE5fG7hI9jK1lM3nO5pQ7rS9tU1vW3xY5"})

	out := t.TempDir()
	exp := func(args ...string) (int, output.Envelope) {
		buf.Reset()
		rc := c.cmdExport(args)
		var env output.Envelope
		if err := json.Unmarshal(buf.Bytes(), &env); err != nil {
			t.Fatalf("envelope: %v: %s", err, buf.String())
		}
		return rc, env
	}
	castPath := filepath.Join(out, "a.cast")
	rc, env := exp("dead1", "--cast", "-o", castPath)
	if rc != 0 || env.Export == nil || env.Status != "exported" {
		t.Fatalf("rc %d env %+v", rc, env)
	}
	if env.Export.Timing != export.TimingReconstructed || !env.Export.Redacted || env.Export.Masked["github-token"] == 0 {
		t.Errorf("export info %+v", env.Export)
	}
	if len(env.Next) == 0 || !strings.Contains(env.Next[0], "best-effort") || strings.Contains(strings.Join(env.Next, " "), "safe to share") {
		t.Errorf("next %v", env.Next)
	}
	b, _ := os.ReadFile(castPath)
	if bytes.Contains(b, []byte("aB3dE5")) {
		t.Error("token in cast")
	}
	if rc, env = exp("dead1", "--cast", "-o", castPath); rc != 1 || env.Error == nil || env.Error.Code != output.CodeExists {
		t.Errorf("overwrite without --force: rc %d %+v", rc, env.Error)
	}
	if rc, _ = exp("dead1", "--html", "-o", filepath.Join(out, "a.html"), "--cmd", "1"); rc != 0 {
		t.Errorf("--cmd 1 html rc %d", rc)
	}
	if h, _ := os.ReadFile(filepath.Join(out, "a.html")); bytes.Contains(h, []byte("GITHUB_TOKEN")) {
		t.Error("--cmd 1 included command 2")
	}
	if rc, env = exp("dead1", "--cast", "-o", filepath.Join(out, "b.cast"), "--cmd", "9"); rc != 1 || env.Error.Code != output.CodeBadArgs {
		t.Errorf("--cmd 9: rc %d", rc)
	}
	if rc, env = exp("dead1", "--cast", "--prev", "-o", filepath.Join(out, "p.cast")); rc != 1 || env.Error.Code != output.CodeNoTerminal {
		t.Errorf("--prev without archive: rc %d %+v", rc, env.Error)
	}
	if err := os.Rename(dir, dir+".prev"); err != nil {
		t.Fatal(err)
	}
	if rc, env = exp("dead1", "--cast", "--prev", "-o", filepath.Join(out, "p.cast")); rc != 0 {
		t.Errorf("--prev: rc %d %+v", rc, env.Error)
	}
	if rc, env = exp("nosuch", "--cast", "-o", filepath.Join(out, "n.cast")); rc != 1 || env.Error.Code != output.CodeNoTerminal {
		t.Errorf("missing terminal: rc %d", rc)
	}
}
