package push

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func envOf(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func writeConf(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "notify.conf")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func kinds(ts []Target) string {
	var s []string
	for _, t := range ts {
		s = append(s, string(t.Kind))
	}
	return strings.Join(s, ",")
}

func TestLoadPrecedence(t *testing.T) {
	file := writeConf(t, "# comment\n\nhttps://ntfy.sh/topic\ncmd page-me\n")

	cfg := load(envOf(nil), file)
	if cfg.Source != SourceFile || kinds(cfg.Targets) != "ntfy,cmd" {
		t.Fatalf("file only: %+v", cfg)
	}

	// Either env variable replaces the file entirely.
	cfg = load(envOf(map[string]string{EnvTargets: "https://hooks.slack.com/services/x  https://api.day.app/k"}), file)
	if cfg.Source != SourceEnv || kinds(cfg.Targets) != "slack,bark" {
		t.Fatalf("env targets: %+v", cfg)
	}
	cfg = load(envOf(map[string]string{EnvCmd: "notify-me --now"}), file)
	if cfg.Source != SourceEnv || kinds(cfg.Targets) != "cmd" || cfg.Targets[0].Cmd != "notify-me --now" {
		t.Fatalf("env cmd: %+v", cfg)
	}
	cfg = load(envOf(map[string]string{EnvTargets: "https://ntfy.sh/a", EnvCmd: "x"}), file)
	if kinds(cfg.Targets) != "ntfy,cmd" {
		t.Fatalf("env both: %+v", cfg)
	}

	// off disables everything, the file and PAIRMUX_NOTIFY_CMD included.
	cfg = load(envOf(map[string]string{EnvTargets: "OFF", EnvCmd: "x"}), file)
	if cfg.Source != SourceOff || len(cfg.Targets) != 0 {
		t.Fatalf("off: %+v", cfg)
	}

	cfg = load(envOf(nil), filepath.Join(t.TempDir(), "missing.conf"))
	if cfg.Source != SourceNone || len(cfg.Targets) != 0 || len(cfg.Problems) != 0 {
		t.Fatalf("missing file: %+v", cfg)
	}
}

func TestLoadReportsBadEntriesByNumber(t *testing.T) {
	file := writeConf(t, "https://ntfy.sh/ok\nnope-SECRET\n")
	cfg := load(envOf(nil), file)
	if kinds(cfg.Targets) != "ntfy" || len(cfg.Problems) != 1 || !strings.HasPrefix(cfg.Problems[0], "line 2:") {
		t.Fatalf("cfg = %+v", cfg)
	}
	cfg = load(envOf(map[string]string{EnvTargets: "https://ntfy.sh/ok ftp://SECRET"}), file)
	if len(cfg.Problems) != 1 || !strings.HasPrefix(cfg.Problems[0], EnvTargets+" entry 2:") {
		t.Fatalf("cfg = %+v", cfg)
	}
	for _, p := range cfg.Problems {
		if strings.Contains(p, "SECRET") {
			t.Fatalf("problem quotes the entry: %q", p)
		}
	}
}

// TestAppendTarget checks the cross-platform contract — the file and its
// directory are created, valid targets are appended under one header, a bad
// one is rejected without touching the file — and, where mode bits mean
// something (not Windows, whose ACLs they do not describe), that the file is
// owner-only and an append tightens a loosened one.
func TestAppendTarget(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "notify.conf")
	if _, err := AppendTarget(path, "https://ntfy.sh/one"); err != nil {
		t.Fatal(err)
	}
	if _, err := AppendTarget(path, "cmd page-me"); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(path)
	if _, err := AppendTarget(path, "not a target"); err == nil {
		t.Fatal("bad target appended")
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Fatal("a rejected target changed the file")
	}
	if runtime.GOOS == "windows" {
		if LoosePermissions(path) {
			t.Fatal("LoosePermissions must not judge Windows mode bits")
		}
	} else {
		st, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode().Perm() != 0o600 {
			t.Fatalf("mode = %v, want 0600", st.Mode().Perm())
		}
		if LoosePermissions(path) {
			t.Fatal("0600 reported as loose")
		}
		if err := os.Chmod(path, 0o644); err != nil {
			t.Fatal(err)
		}
		if !LoosePermissions(path) {
			t.Fatal("0644 not reported as loose")
		}
	}
	if _, err := AppendTarget(path, "https://ntfy.sh/two"); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && LoosePermissions(path) {
		t.Fatal("append left the file readable by others")
	}
	cfg := load(envOf(nil), path)
	if kinds(cfg.Targets) != "ntfy,cmd,ntfy" || len(cfg.Problems) != 0 {
		t.Fatalf("round trip: %+v", cfg)
	}
	data, _ := os.ReadFile(path)
	if strings.Count(string(data), "# pairmux off-desk notifications") != 1 {
		t.Fatalf("header written %d times", strings.Count(string(data), "# pairmux off-desk notifications"))
	}
}

// TestParseFileCRLF: a config file saved by a Windows editor has CRLF lines.
func TestParseFileCRLF(t *testing.T) {
	targets, problems := ParseFile(strings.NewReader("# c\r\nhttps://ntfy.sh/a\r\n\r\ncmd page-me --now\r\n"))
	if kinds(targets) != "ntfy,cmd" || len(problems) != 0 || targets[1].Cmd != "page-me --now" ||
		targets[0].URL.Path != "/a" {
		t.Fatalf("targets=%+v problems=%v", targets, problems)
	}
}

func TestConfigPath(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	got, err := ConfigPath()
	if err != nil || got != filepath.Join(xdg, "pairmux", "notify.conf") {
		t.Fatalf("ConfigPath() = %q, %v", got, err)
	}
}

func TestStamp(t *testing.T) {
	dir := t.TempDir()
	if _, ok := LastSent(dir); ok {
		t.Fatal("fresh dir has a stamp")
	}
	at := time.Now().Add(-10 * time.Second).Truncate(time.Second)
	MarkSent(dir, at)
	got, ok := LastSent(dir)
	if !ok || !got.Equal(at) {
		t.Fatalf("LastSent = %v, %v; want %v", got, ok, at)
	}
}
