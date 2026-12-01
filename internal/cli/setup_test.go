package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/output"
)

// setupEnv isolates a setup test: a temp HOME (never the real one), a PATH
// holding only a fake pairmux (plus any stub agent CLIs a test adds), a temp
// working directory, and no human at the terminal. It returns HOME and the
// PATH directory.
func setupEnv(t *testing.T) (home, bin string) {
	t.Helper()
	home = t.TempDir()
	setHome(t, home)
	bin = t.TempDir()
	t.Setenv("PATH", bin)
	for _, k := range []string{"CLAUDE_CONFIG_DIR", "CODEX_HOME", "XDG_CONFIG_HOME"} {
		t.Setenv(k, "")
	}
	t.Chdir(t.TempDir())
	exe := filepath.Join(bin, "pairmux")
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	if err := os.WriteFile(exe, []byte("fake"), 0o755); err != nil {
		t.Fatal(err)
	}
	oldExe, oldInteractive, oldConfirm, oldTemp, oldNow := setupExecutable, setupInteractive, setupConfirm, setupTemporaryPath, setupNow
	t.Cleanup(func() {
		setupExecutable, setupInteractive, setupConfirm, setupTemporaryPath, setupNow = oldExe, oldInteractive, oldConfirm, oldTemp, oldNow
	})
	setupExecutable = func() (string, error) { return exe, nil }
	setupInteractive = func(*Ctx) bool { return false }
	setupConfirm = func(*Ctx, string) bool { t.Fatal("setup prompted without a human at the terminal"); return false }
	setupTemporaryPath = func(string) bool { return false }
	setupNow = func() time.Time { return time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC) }
	return home, bin
}

func mkdirs(t *testing.T, root string, dirs ...string) {
	t.Helper()
	for _, d := range dirs {
		if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(d)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// snapshot maps every file under root to its content (directories as "/").
func snapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	m := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			m[p] = "/"
			return nil
		}
		b, err := os.ReadFile(p)
		m[p] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func sameSnapshot(t *testing.T, before, after map[string]string) {
	t.Helper()
	for p, v := range after {
		if w, ok := before[p]; !ok {
			t.Errorf("created %s", p)
		} else if w != v {
			t.Errorf("changed %s", p)
		}
	}
	for p := range before {
		if _, ok := after[p]; !ok {
			t.Errorf("removed %s", p)
		}
	}
}

func runSetup(t *testing.T, args ...string) (output.Envelope, int) {
	t.Helper()
	var buf bytes.Buffer
	c := newTestCtx(&buf, true)
	rc := c.dispatch(append([]string{"setup"}, args...))
	return decode(t, &buf), rc
}

func TestSetupIsNoTerminalCommand(t *testing.T) {
	if !noTerminalCommand("setup") || !scopeExempt("setup") {
		t.Fatal("setup must work without a multiplexer and inside a scoped terminal")
	}
}

func TestSetupDetectsAgentsAndPlansWithoutWriting(t *testing.T) {
	home, _ := setupEnv(t)
	mkdirs(t, home, ".claude", ".codex", ".cursor")
	before := snapshot(t, home)

	e, rc := runSetup(t, "--mcp")
	if rc != 0 || !e.OK || e.Status != "planned" {
		t.Fatalf("rc=%d envelope=%+v", rc, e)
	}
	for _, want := range []string{
		"claude-code  skill install " + filepath.Join("~", ".claude", "skills", "pairmux"),
		"codex        skill install " + filepath.Join("~", ".agents", "skills", "pairmux"),
		"codex        mcp   create  " + filepath.Join("~", ".codex", "config.toml"),
		"cursor       skill covered " + filepath.Join("~", ".claude", "skills", "pairmux"),
		"can be registered for claude-code",
		"cursor       mcp   create  " + filepath.Join("~", ".cursor", "mcp.json"),
		"claude-code  mcp   manual", // no claude CLI on PATH; ~/.claude.json is never hand-edited
		"user-global",
	} {
		if !strings.Contains(e.Output, want) {
			t.Errorf("plan missing %q:\n%s", want, e.Output)
		}
	}
	for _, absent := range []string{"gemini", "opencode"} {
		if strings.Contains(e.Output, absent+" ") {
			t.Errorf("undetected agent %s in plan:\n%s", absent, e.Output)
		}
	}
	if len(e.Next) == 0 || !strings.HasPrefix(e.Next[0], "pairmux setup --yes --mcp") {
		t.Errorf("planned must say how to apply: %v", e.Next)
	}
	sameSnapshot(t, before, snapshot(t, home))
}

func TestSetupDefaultIsSkillOnly(t *testing.T) {
	home, _ := setupEnv(t)
	mkdirs(t, home, ".claude")
	e, rc := runSetup(t, "--yes")
	if rc != 0 || e.Status != "applied" {
		t.Fatalf("rc=%d envelope=%+v", rc, e)
	}
	if strings.Contains(e.Output, " mcp ") || !strings.Contains(e.Output, "add --mcp") {
		t.Errorf("default must not plan MCP, and must say how to add it:\n%s", e.Output)
	}
	files, err := skillFiles()
	if err != nil {
		t.Fatal(err)
	}
	assertSkillBundle(t, filepath.Join(home, ".claude", "skills", "pairmux"), files)
	if _, err := os.Stat(filepath.Join(home, ".claude.json")); !os.IsNotExist(err) {
		t.Error("skill-only setup touched ~/.claude.json")
	}
	if len(e.Next) < 2 || !strings.Contains(e.Next[0], "restart claude-code") || !strings.Contains(e.Next[1], "pairmux") {
		t.Errorf("missing try-this hint: %v", e.Next)
	}
}

func TestSetupNoAgents(t *testing.T) {
	home, _ := setupEnv(t)
	before := snapshot(t, home)
	e, rc := runSetup(t, "--yes")
	if rc != 0 || e.Status != "unchanged" || !strings.Contains(e.Output, "no supported coding agent detected") {
		t.Fatalf("rc=%d envelope=%+v", rc, e)
	}
	sameSnapshot(t, before, snapshot(t, home))
}

func TestSetupDryRunWritesNothing(t *testing.T) {
	home, bin := setupEnv(t)
	mkdirs(t, home, ".claude", ".codex", ".cursor", ".config/opencode", ".gemini")
	writeFile(t, filepath.Join(home, ".cursor", "mcp.json"), `{"mcpServers": {}}`)
	log := filepath.Join(t.TempDir(), "calls")
	stubCLI(t, bin, "claude", log, 0)
	stubCLI(t, bin, "opencode", log, 0)
	before := snapshot(t, home)
	setupInteractive = func(*Ctx) bool { return true } // even a human's run must not prompt
	for _, args := range [][]string{{"--dry-run", "--mcp"}, {"--dry-run"}, {"--dry-run", "--yes", "--mcp"}} {
		e, rc := runSetup(t, args...)
		if rc != 0 || e.Status != "dry-run" {
			t.Fatalf("%v: rc=%d envelope=%+v", args, rc, e)
		}
	}
	sameSnapshot(t, before, snapshot(t, home))
	if _, err := os.Stat(log); !os.IsNotExist(err) {
		t.Error("dry-run ran an agent CLI")
	}
}

func TestSetupInteractive(t *testing.T) {
	for _, answer := range []bool{false, true} {
		t.Run(map[bool]string{false: "declined", true: "accepted"}[answer], func(t *testing.T) {
			home, _ := setupEnv(t)
			mkdirs(t, home, ".claude")
			before := snapshot(t, home)
			setupInteractive = func(*Ctx) bool { return true }
			asked := ""
			setupConfirm = func(_ *Ctx, q string) bool { asked = q; return answer }
			var buf bytes.Buffer
			c := newTestCtx(&buf, false)
			rc := c.cmdSetup(nil)
			if rc != 0 || !strings.Contains(asked, "[Y/n]") {
				t.Fatalf("rc=%d asked=%q", rc, asked)
			}
			// The plan is shown before the question.
			if !strings.Contains(buf.String(), "claude-code  skill install") {
				t.Errorf("plan not shown:\n%s", buf.String())
			}
			_, err := os.Stat(filepath.Join(home, ".claude", "skills", "pairmux", "SKILL.md"))
			if answer {
				if err != nil || !strings.HasPrefix(buf.String(), "pairmux setup") || !strings.Contains(buf.String(), "applied") {
					t.Errorf("accepted: err=%v out=%s", err, buf.String())
				}
			} else {
				if !strings.Contains(buf.String(), "cancelled") {
					t.Errorf("declined: %s", buf.String())
				}
				sameSnapshot(t, before, snapshot(t, home))
			}
		})
	}
}

func TestSetupNonTTYNeverPrompts(t *testing.T) {
	home, _ := setupEnv(t)
	mkdirs(t, home, ".claude")
	// setupEnv's setupConfirm fails the test if called.
	e, rc := runSetup(t)
	if rc != 0 || e.Status != "planned" {
		t.Fatalf("rc=%d envelope=%+v", rc, e)
	}
	// The real interactivity check: --json, a non-terminal stdout, or an agent
	// shell is never a human.
	setupInteractive = func(c *Ctx) bool { return c.humanAtTerminal() }
	t.Setenv("CLAUDECODE", "1")
	if e, _ = runSetup(t); e.Status != "planned" {
		t.Fatalf("agent invocation: %+v", e)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude", "skills")); !os.IsNotExist(err) {
		t.Error("planned run wrote the skill")
	}
}

func TestSetupIdempotent(t *testing.T) {
	home, _ := setupEnv(t)
	mkdirs(t, home, ".claude", ".codex", ".cursor")
	writeFile(t, filepath.Join(home, ".cursor", "mcp.json"), "{\n  \"mcpServers\": {}\n}\n")
	e, rc := runSetup(t, "--yes", "--mcp")
	if rc != 0 || e.Status != "partial" { // claude-code MCP is manual without its CLI
		t.Fatalf("first run: rc=%d envelope=%+v", rc, e)
	}
	after1 := snapshot(t, home)
	setupNow = func() time.Time { return time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC) }
	e, rc = runSetup(t, "--yes", "--mcp")
	if rc != 0 || e.Status != "unchanged" {
		t.Fatalf("second run: rc=%d envelope=%+v", rc, e)
	}
	for _, want := range []string{"up to date", "already registered"} {
		if !strings.Contains(e.Output, want) {
			t.Errorf("second run should say %q:\n%s", want, e.Output)
		}
	}
	sameSnapshot(t, after1, snapshot(t, home))
}

func TestSetupCursorMergePreservesAndBacksUp(t *testing.T) {
	home, bin := setupEnv(t)
	mkdirs(t, home, ".cursor")
	orig := "{\n\t\"zeta\": true,\n\t\"mcpServers\": {\n\t\t\"other\": {\"command\": \"x\", \"env\": {\"K\": \"v\"}}\n\t},\n\t\"alpha\": [1, 2]\n}\n"
	cfg := filepath.Join(home, ".cursor", "mcp.json")
	writeFile(t, cfg, orig)
	e, rc := runSetup(t, "--yes", "--mcp", "--no-skill")
	if rc != 0 || e.Status != "applied" {
		t.Fatalf("rc=%d envelope=%+v", rc, e)
	}
	got, _ := os.ReadFile(cfg)
	want := "{\n\t\"zeta\": true,\n\t\"mcpServers\": {\n\t\t\"other\": {\"command\": \"x\", \"env\": {\"K\": \"v\"}},\n" +
		"\t\t\"pairmux\": {\n\t\t\t\"command\": " + jsonString(filepath.Join(bin, "pairmux")) + ",\n\t\t\t\"args\": [\n\t\t\t\t\"mcp\",\n\t\t\t\t\"serve\"\n\t\t\t]\n\t\t}\n" +
		"\t},\n\t\"alpha\": [1, 2]\n}\n"
	if runtime.GOOS != "windows" && string(got) != want {
		t.Errorf("merged file:\n%s\nwant:\n%s", got, want)
	}
	backup := cfg + ".pairmux-backup-20261201T093000Z"
	if b, err := os.ReadFile(backup); err != nil || string(b) != orig {
		t.Errorf("backup: %q, %v", b, err)
	}
	if !strings.Contains(e.Output, "backup") {
		t.Errorf("output should name the backup:\n%s", e.Output)
	}
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestSetupRefusesUnsafeFiles(t *testing.T) {
	tests := []struct {
		name, content, why string
	}{
		{"jsonc", "{\n  // mine\n  \"mcpServers\": {}\n}\n", "JSONC"},
		{"trailing comma", "{\"mcpServers\": {\"a\": {},},}", "JSONC"},
		{"malformed", "{\"mcpServers\": ", "cannot read"},
		{"array root", "[1]", "expected a JSON object"},
		{"container not object", "{\"mcpServers\": []}", "expected a JSON object"},
		{"duplicate key", "{\"mcpServers\": {}, \"mcpServers\": {}}", "appears twice"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home, _ := setupEnv(t)
			cfg := filepath.Join(home, ".cursor", "mcp.json")
			writeFile(t, cfg, tt.content)
			before := snapshot(t, home)
			e, rc := runSetup(t, "--yes", "--mcp", "--no-skill")
			if rc != 0 {
				t.Fatalf("rc=%d envelope=%+v", rc, e)
			}
			if !strings.Contains(e.Output, "cursor       mcp   manual") || !strings.Contains(e.Output, tt.why) ||
				!strings.Contains(e.Output, "manual steps") || !strings.Contains(e.Output, `"pairmux": {`) {
				t.Errorf("want refusal (%s) with snippet:\n%s", tt.why, e.Output)
			}
			sameSnapshot(t, before, snapshot(t, home))
		})
	}
}

func TestSetupLeavesDifferentEntry(t *testing.T) {
	home, _ := setupEnv(t)
	cfg := filepath.Join(home, ".cursor", "mcp.json")
	writeFile(t, cfg, `{"mcpServers": {"pairmux": {"command": "/opt/wrapper.sh"}}}`)
	before := snapshot(t, home)
	e, rc := runSetup(t, "--yes", "--mcp", "--no-skill")
	if rc != 0 || e.Status != "unchanged" || !strings.Contains(e.Output, "left unchanged") {
		t.Fatalf("rc=%d envelope=%+v", rc, e)
	}
	sameSnapshot(t, before, snapshot(t, home))
}

func TestSetupFollowsSymlinkedConfig(t *testing.T) {
	home, _ := setupEnv(t)
	real := filepath.Join(t.TempDir(), "dotfiles-mcp.json")
	writeFile(t, real, `{"mcpServers": {}}`)
	mkdirs(t, home, ".cursor")
	link := filepath.Join(home, ".cursor", "mcp.json")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if e, rc := runSetup(t, "--yes", "--mcp", "--no-skill"); rc != 0 || e.Status != "applied" {
		t.Fatalf("rc=%d envelope=%+v", rc, e)
	}
	info, err := os.Lstat(link)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("the config symlink was replaced by a file")
	}
	if b, _ := os.ReadFile(real); !strings.Contains(string(b), `"pairmux"`) {
		t.Errorf("symlink target not updated: %s", b)
	}
}

func TestSetupCodexTOMLWithoutCLI(t *testing.T) {
	home, bin := setupEnv(t)
	cfg := filepath.Join(home, ".codex", "config.toml")
	orig := "model = \"o3\"\n\n[mcp_servers.other]\ncommand = \"x\"" // no trailing newline
	writeFile(t, cfg, orig)
	e, rc := runSetup(t, "--yes", "--mcp", "--agent", "codex")
	if rc != 0 || e.Status != "applied" {
		t.Fatalf("rc=%d envelope=%+v", rc, e)
	}
	got, _ := os.ReadFile(cfg)
	want := orig + "\n\n[mcp_servers.pairmux]\ncommand = " + tomlQuote(filepath.Join(bin, "pairmux")) + "\nargs = [\"mcp\", \"serve\"]\n"
	if runtime.GOOS != "windows" && string(got) != want {
		t.Errorf("config.toml:\n%s\nwant:\n%s", got, want)
	}
	if b, err := os.ReadFile(cfg + ".pairmux-backup-20261201T093000Z"); err != nil || string(b) != orig {
		t.Errorf("backup %q %v", b, err)
	}
	if p, _ := tomlServerPresence(cfg); p != mcpPresent {
		t.Errorf("appended table not recognised: %v", p)
	}
}

func TestTOMLHelpers(t *testing.T) {
	refuse := []string{
		"mcp_servers = { other = { command = \"x\" } }\n",
		"mcp_servers.other.command = \"x\"\n",
		"[[mcp_servers]]\nname = \"x\"\n",
		"x = \"\"\"\n[mcp_servers.pairmux]\n\"\"\"\n",
		"[mcp_servers.pairmux.env]\nK = \"v\"\n",
		"[mcp_servers]\npairmux = { command = \"x\" }\n",
		"[mcp_servers]\n\"pairmux\".command = \"x\"\n",
	}
	for _, s := range refuse {
		if _, err := appendTOMLTable([]byte(s), codexTOMLTable("/p")); !errors.Is(err, errRefuse) {
			t.Errorf("should refuse %q: %v", s, err)
		}
	}
	if out, err := appendTOMLTable(nil, codexTOMLTable("/p")); err != nil || string(out) != codexTOMLTable("/p") {
		t.Errorf("new file: %q %v", out, err)
	}
	if got := tomlQuote(`C:\Users\a "b"`); got != `"C:\\Users\\a \"b\""` {
		t.Errorf("tomlQuote = %s", got)
	}

	dir := t.TempDir()
	pm := filepath.Join(dir, "pairmux")
	writeFile(t, pm, "bin")
	cases := []struct {
		content string
		want    mcpPresence
	}{
		{"[mcp_servers.pairmux]\ncommand = @PM@\nargs = [\"mcp\", \"serve\"]\n", mcpPresent},
		{"[mcp_servers.pairmux]\ncommand = \"/gone/pairmux\"\nargs = [\"mcp\", \"serve\"]\n", mcpStale},
		{"[mcp_servers]\npairmux = { command = \"x\" }\n", mcpPresent}, // inline key: never appended to
		{"[mcp_servers]\nother = { command = \"x\" }\n", mcpAbsent},
		{"[mcp_servers.\"pairmux\"]\ncommand = 'pairmux'\nargs = [\"mcp\",\"serve\"]\n[other]\n", mcpPresent},
		{"[mcp_servers.pairmux]\ncommand = \"node\"\nargs = [\"x.js\"]\n", mcpDiffers},
		{"[mcp_servers.pairmux]\ncommand = \"\"\"weird\"\"\"\n", mcpPresent}, // unverified: never rewritten
		{"[mcp_servers.pairmux2]\ncommand = \"x\"\n", mcpAbsent},
		{"", mcpAbsent},
	}
	for i, tc := range cases {
		p := filepath.Join(dir, "c"+string(rune('a'+i))+".toml")
		writeFile(t, p, strings.ReplaceAll(tc.content, "@PM@", jsonString(pm)))
		if got, detail := tomlServerPresence(p); got != tc.want {
			t.Errorf("%q: presence %v (%s), want %v", tc.content, got, detail, tc.want)
		}
	}
	if got, _ := tomlServerPresence(filepath.Join(dir, "missing.toml")); got != mcpAbsent {
		t.Error("missing file should be absent")
	}
}

func TestInsertJSONMember(t *testing.T) {
	entry := mcpJSONEntry{Command: "/p", Args: []string{"mcp", "serve"}}
	tests := []struct {
		name, in, want string
	}{
		{"empty file", "", "{\n  \"mcpServers\": {\n    \"pairmux\": {\n      \"command\": \"/p\",\n      \"args\": [\n        \"mcp\",\n        \"serve\"\n      ]\n    }\n  }\n}\n"},
		{"empty object", "{}", "{\n  \"mcpServers\": {\n    \"pairmux\": {\n      \"command\": \"/p\",\n      \"args\": [\n        \"mcp\",\n        \"serve\"\n      ]\n    }\n  }\n}"},
		{"empty container", "{\n  \"mcpServers\": {}\n}\n", "{\n  \"mcpServers\": {\n    \"pairmux\": {\n      \"command\": \"/p\",\n      \"args\": [\n        \"mcp\",\n        \"serve\"\n      ]\n    }\n  }\n}\n"},
		{"no container keeps other keys", "{\n  \"b\": 1,\n  \"a\": {\"x\": null}\n}", "{\n  \"b\": 1,\n  \"a\": {\"x\": null},\n  \"mcpServers\": {\n    \"pairmux\": {\n      \"command\": \"/p\",\n      \"args\": [\n        \"mcp\",\n        \"serve\"\n      ]\n    }\n  }\n}"},
		{"strings with braces", "{\"s\": \"}{\\\"\", \"mcpServers\": {\"o\": {\"command\": \"}\"}}}", "{\"s\": \"}{\\\"\", \"mcpServers\": {\"o\": {\"command\": \"}\"},\n    \"pairmux\": {\n      \"command\": \"/p\",\n      \"args\": [\n        \"mcp\",\n        \"serve\"\n      ]\n    }}}"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := insertJSONMember([]byte(tt.in), "mcpServers", "pairmux", entry)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tt.want {
				t.Errorf("got:\n%s\nwant:\n%s", got, tt.want)
			}
		})
	}
	if _, err := insertJSONMember([]byte(`{"mcpServers": {"pairmux": {}}}`), "mcpServers", "pairmux", entry); !errors.Is(err, errRefuse) {
		t.Errorf("existing member must be refused: %v", err)
	}
}

func TestJSONServerPresence(t *testing.T) {
	dir := t.TempDir()
	pm := filepath.Join(dir, "pairmux")
	writeFile(t, pm, "bin")
	cases := []struct {
		content string
		want    mcpPresence
	}{
		{`{"mcpServers": {"pairmux": {"command": @PM@, "args": ["mcp", "serve"]}}}`, mcpPresent},
		{`{"mcpServers": {"pairmux": {"command": "/gone/bin/pairmux", "args": ["mcp", "serve"]}}}`, mcpStale},
		{`{"mcpServers": {"pairmux": {"command": "pairmux", "args": ["mcp", "serve"], "env": {}}}}`, mcpPresent},
		{"{\n // c\n \"mcpServers\": {\"pairmux\": {\"command\": \"C:\\\\bin\\\\pairmux.exe\", \"args\": [\"mcp\", \"serve\",],},}\n}", mcpStale},
		{`{"mcpServers": {"pairmux": {"command": "uvx", "args": ["pairmux", "mcp", "serve"]}}}`, mcpDiffers},
		{`{"mcpServers": {"other": {}}}`, mcpAbsent},
		{`{"mcpServers": `, mcpUnreadable},
	}
	for i, tc := range cases {
		p := filepath.Join(dir, string(rune('a'+i))+".json")
		writeFile(t, p, strings.ReplaceAll(tc.content, "@PM@", jsonString(pm)))
		if got, detail := jsonServerPresence(p, [][]string{{"mcpServers"}}, commandArgsEntry); got != tc.want {
			t.Errorf("%s: %v (%s), want %v", tc.content, got, detail, tc.want)
		}
	}
	// OpenCode: both the nested (v2) and flat shapes.
	for _, c := range []string{
		`{"mcp": {"servers": {"pairmux": {"type": "local", "command": [` + jsonString(pm) + `, "mcp", "serve"]}}}}`,
		`{"mcp": {"pairmux": {"type": "local", "command": ["pairmux", "mcp", "serve"], "enabled": true}}}`,
	} {
		p := filepath.Join(dir, "opencode.json")
		writeFile(t, p, c)
		if got, _ := jsonServerPresence(p, [][]string{{"mcp", "servers"}, {"mcp"}}, commandListEntry); got != mcpPresent {
			t.Errorf("%s: %v", c, got)
		}
	}
}

// stubCLI writes a fake agent CLI that appends its arguments to log and exits
// with rc. POSIX shell only.
func stubCLI(t *testing.T, bin, name, log string, rc int) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("stub agent CLIs are shell scripts")
	}
	script := "#!/bin/sh\necho \"" + name + " $*\" >> '" + log + "'\n"
	if rc != 0 {
		script += "echo 'boom from " + name + "' >&2\n"
	}
	script += "exit " + string(rune('0'+rc)) + "\n"
	if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestSetupUsesAgentCLIs(t *testing.T) {
	home, bin := setupEnv(t)
	mkdirs(t, home, ".claude", ".codex", ".config/opencode")
	log := filepath.Join(t.TempDir(), "calls")
	for _, name := range []string{"claude", "codex", "opencode"} {
		stubCLI(t, bin, name, log, 0)
	}
	// Codex's file exists: with the CLI on PATH it must not be hand-edited.
	writeFile(t, filepath.Join(home, ".codex", "config.toml"), "model = \"o3\"\n")
	before := snapshot(t, filepath.Join(home, ".codex"))
	e, rc := runSetup(t, "--yes", "--mcp", "--no-skill")
	if rc != 0 || e.Status != "applied" {
		t.Fatalf("rc=%d envelope=%+v", rc, e)
	}
	pm := filepath.Join(bin, "pairmux")
	b, _ := os.ReadFile(log)
	want := "claude mcp add --scope user pairmux -- " + pm + " mcp serve\n" +
		"codex mcp add pairmux -- " + pm + " mcp serve\n" +
		"opencode mcp add --global pairmux -- " + pm + " mcp serve\n"
	if string(b) != want {
		t.Errorf("CLI calls:\n%s\nwant:\n%s", b, want)
	}
	sameSnapshot(t, before, snapshot(t, filepath.Join(home, ".codex")))
	if _, err := os.Stat(filepath.Join(home, ".claude.json")); !os.IsNotExist(err) {
		t.Error("setup wrote ~/.claude.json itself")
	}
}

func TestSetupCLIAlreadyRegisteredIsNotCalled(t *testing.T) {
	home, bin := setupEnv(t)
	mkdirs(t, home, ".claude")
	log := filepath.Join(t.TempDir(), "calls")
	stubCLI(t, bin, "claude", log, 0)
	old := filepath.Join(t.TempDir(), "pairmux")
	writeFile(t, old, "bin")
	writeFile(t, filepath.Join(home, ".claude.json"), `{"numStartups": 9, "mcpServers": {"pairmux": {"type": "stdio", "command": `+jsonString(old)+`, "args": ["mcp", "serve"]}}}`)
	e, rc := runSetup(t, "--yes", "--mcp", "--no-skill")
	if rc != 0 || e.Status != "unchanged" || !strings.Contains(e.Output, "already registered: "+old+" mcp serve") {
		t.Fatalf("rc=%d envelope=%+v", rc, e)
	}
	if _, err := os.Stat(log); !os.IsNotExist(err) {
		t.Error("claude mcp add was called for an existing entry")
	}
}

func TestSetupCLIFailure(t *testing.T) {
	home, bin := setupEnv(t)
	mkdirs(t, home, ".claude", ".cursor")
	log := filepath.Join(t.TempDir(), "calls")
	stubCLI(t, bin, "claude", log, 3)
	e, rc := runSetup(t, "--yes", "--mcp")
	if rc != 1 || e.OK || e.Error == nil || e.Error.Code != output.CodeSetup {
		t.Fatalf("rc=%d envelope=%+v", rc, e)
	}
	if !strings.Contains(e.Output, "FAILED") || !strings.Contains(e.Output, "boom from claude") {
		t.Errorf("failure output:\n%s", e.Output)
	}
	// The other steps still ran.
	if _, err := os.Stat(filepath.Join(home, ".cursor", "mcp.json")); err != nil {
		t.Errorf("cursor step skipped after an earlier failure: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude", "skills", "pairmux", "SKILL.md")); err != nil {
		t.Errorf("skill step skipped: %v", err)
	}
}

func TestSetupTemporaryExecutableSkipsMCP(t *testing.T) {
	home, _ := setupEnv(t)
	mkdirs(t, home, ".cursor")
	setupTemporaryPath = func(string) bool { return true }
	e, rc := runSetup(t, "--yes", "--mcp", "--no-skill")
	if rc != 0 || !strings.Contains(e.Output, "temporary run") || !strings.Contains(e.Output, "uv tool install pairmux") {
		t.Fatalf("rc=%d envelope=%+v", rc, e)
	}
	if _, err := os.Stat(filepath.Join(home, ".cursor", "mcp.json")); !os.IsNotExist(err) {
		t.Error("registered a temporary executable")
	}
}

func TestResolveMCPCommandPrefersPATH(t *testing.T) {
	_, bin := setupEnv(t)
	other := filepath.Join(t.TempDir(), "pairmux-dev")
	writeFile(t, other, "dev")
	setupExecutable = func() (string, error) { return other, nil }
	cmd, note := resolveMCPCommand()
	if cmd != filepath.Join(bin, "pairmux") && cmd != filepath.Join(bin, "pairmux.exe") {
		t.Errorf("cmd = %q", cmd)
	}
	if !strings.Contains(note, "not this executable") {
		t.Errorf("note = %q", note)
	}
	t.Setenv("PATH", t.TempDir()) // no pairmux on PATH: fall back to this executable
	if cmd, _ := resolveMCPCommand(); cmd != other {
		t.Errorf("fallback cmd = %q", cmd)
	}
}

func TestIsTemporaryExecutable(t *testing.T) {
	for p, want := range map[string]bool{
		filepath.Join(os.TempDir(), "x", "pairmux"):                             true,
		"/home/u/.cache/uv/archive-v0/abc/bin/pairmux":                          true,
		"/home/u/.cache/go-build/12/pairmux":                                    true,
		"/home/u/.local/bin/pairmux":                                            false,
		"/opt/homebrew/bin/pairmux":                                             false,
		filepath.FromSlash("/home/u/.local/share/uv/tools/pairmux/bin/pairmux"): false,
	} {
		if got := isTemporaryExecutable(p); got != want {
			t.Errorf("%s: %v, want %v", p, got, want)
		}
	}
}

func TestSetupFlags(t *testing.T) {
	setupEnv(t)
	for _, args := range [][]string{{"--mcp", "--no-mcp"}, {"--no-skill"}, {"extra"}, {"--bogus"}} {
		if e, rc := runSetup(t, args...); rc != 2 || e.Error == nil || e.Error.Code != output.CodeBadArgs {
			t.Errorf("%v: rc=%d envelope=%+v", args, rc, e)
		}
	}
	if e, rc := runSetup(t, "--agent", "vscode"); rc != 1 || e.Error == nil || !strings.Contains(e.Error.Hint, "claude-code") {
		t.Errorf("unknown agent: rc=%d %+v", rc, e)
	}
	// Named agents are planned even when not detected, aliases resolve, and
	// commas and repeats both work.
	e, rc := runSetup(t, "--agent", "agy,codex", "-t", "qwen")
	if rc != 0 {
		t.Fatalf("rc=%d %+v", rc, e)
	}
	for _, want := range []string{"antigravity  skill install", "codex        skill install", "qwen-code    skill install"} {
		if !strings.Contains(e.Output, want) {
			t.Errorf("missing %q:\n%s", want, e.Output)
		}
	}
	var buf bytes.Buffer
	c := newTestCtx(&buf, false)
	if rc := c.dispatch([]string{"setup", "--help"}); rc != 0 || !strings.Contains(buf.String(), "usage: pairmux setup") {
		t.Errorf("--help: rc=%d %s", rc, buf.String())
	}
}

func TestStripJSONC(t *testing.T) {
	in := "{\n// a\n\"u\": \"http://x/*y*/\", /* b */ \"v\": [1,2,],\n}"
	var v map[string]any
	if err := json.Unmarshal(stripJSONC([]byte(in)), &v); err != nil {
		t.Fatalf("%v: %s", err, stripJSONC([]byte(in)))
	}
	if v["u"] != "http://x/*y*/" {
		t.Errorf("string content changed: %v", v["u"])
	}
}

func TestSetupCursorSkill(t *testing.T) {
	t.Run("own user-level directory", func(t *testing.T) {
		home, _ := setupEnv(t)
		mkdirs(t, home, ".cursor")
		e, rc := runSetup(t, "--yes")
		if rc != 0 || e.Status != "applied" {
			t.Fatalf("rc=%d %+v", rc, e)
		}
		files, _ := skillFiles()
		assertSkillBundle(t, filepath.Join(home, ".cursor", "skills", "pairmux"), files)
		for _, not := range []string{".claude", ".agents"} {
			if _, err := os.Stat(filepath.Join(home, not)); !os.IsNotExist(err) {
				t.Errorf("cursor-only setup created ~/%s", not)
			}
		}
		// Second run: up to date, nothing to do.
		if e, _ := runSetup(t, "--yes"); e.Status != "unchanged" || !strings.Contains(e.Output, "cursor       skill ok") {
			t.Errorf("second run: %+v", e)
		}
	})
	t.Run("covered by claude skills planned in the same run", func(t *testing.T) {
		home, _ := setupEnv(t)
		mkdirs(t, home, ".cursor", ".claude")
		e, rc := runSetup(t, "--yes")
		if rc != 0 || !strings.Contains(e.Output, "cursor       skill covered") || !strings.Contains(e.Output, "Cursor also reads ~/.claude/skills") {
			t.Fatalf("rc=%d %+v", rc, e)
		}
		if _, err := os.Stat(filepath.Join(home, ".cursor", "skills")); !os.IsNotExist(err) {
			t.Error("installed a second copy for Cursor")
		}
	})
	t.Run("covered by an up-to-date claude skill on disk", func(t *testing.T) {
		home, _ := setupEnv(t)
		files, _ := skillFiles()
		if err := installSkillBundle(filepath.Join(home, ".claude", "skills", "pairmux"), files); err != nil {
			t.Fatal(err)
		}
		mkdirs(t, home, ".cursor/skills/pairmux") // an old duplicate
		before := snapshot(t, home)
		e, rc := runSetup(t, "--yes", "--agent", "cursor")
		if rc != 0 || e.Status != "unchanged" || !strings.Contains(e.Output, "cursor       skill covered") ||
			!strings.Contains(e.Output, "may show the skill twice") {
			t.Fatalf("rc=%d %+v", rc, e)
		}
		sameSnapshot(t, before, snapshot(t, home))
	})
	t.Run("skill install -t cursor stays project-relative", func(t *testing.T) {
		dir, projRel, err := skillTargetDir("cursor")
		if err != nil || !projRel || filepath.IsAbs(dir) {
			t.Errorf("cursor target: %q %v %v", dir, projRel, err)
		}
	})
}

func TestResolveMCPCommandKeepsPATHSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("PATH lookup needs an .exe name; covered on Unix")
	}
	_, bin := setupEnv(t)
	cellar := filepath.Join(t.TempDir(), "Cellar", "pairmux", "1.7.0", "bin", "pairmux")
	writeFile(t, cellar, "bin")
	if err := os.Chmod(cellar, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(bin, "pairmux")
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(cellar, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	setupExecutable = func() (string, error) { return cellar, nil } // os.Executable may resolve links
	cmd, note := resolveMCPCommand()
	if cmd != link {
		t.Errorf("cmd = %q, want the PATH entry %q (never the versioned target)", cmd, link)
	}
	if note != "" {
		t.Errorf("same file through a link needs no note: %q", note)
	}
}

func TestResolveMCPCommandWarnsUnstableFallback(t *testing.T) {
	home, _ := setupEnv(t)
	t.Setenv("PATH", t.TempDir()) // no pairmux on PATH
	exe := filepath.Join(t.TempDir(), "Cellar", "pairmux", "1.7.0", "bin", "pairmux")
	writeFile(t, exe, "bin")
	setupExecutable = func() (string, error) { return exe, nil }
	mkdirs(t, home, ".cursor")
	e, rc := runSetup(t, "--mcp", "--no-skill")
	if rc != 0 || !strings.Contains(e.Output, "will break when pairmux is upgraded or moved") ||
		!strings.Contains(e.Output, "put pairmux on PATH") {
		t.Fatalf("rc=%d %+v", rc, e)
	}
	for p, want := range map[string]bool{
		"/opt/homebrew/Cellar/pairmux/1.7.0/bin/pairmux":       true,
		"/opt/homebrew/Caskroom/pairmux/1.7.0/pairmux":         true,
		"/home/u/.local/share/uv/tools/pairmux/bin/pairmux":    true,
		"/home/u/.local/pipx/venvs/pairmux/bin/pairmux":        true,
		"/usr/lib/python3/site-packages/pairmux/bin/pairmux":   true,
		"/home/u/apps/pairmux-dist/v1.8.0/pairmux":             true,
		"C:/Users/u/AppData/Local/pairmux/1.7.0_1/pairmux.exe": true,
		"/home/u/.local/bin/pairmux":                           false,
		"/opt/homebrew/bin/pairmux":                            false,
		"/home/u/src/pairmux/bin/pairmux":                      false,
		"/home/u/python3.12-tools/pairmux":                     false,
	} {
		if got := unstableExecutable(p) != ""; got != want {
			t.Errorf("%s: unstable=%v, want %v", p, got, want)
		}
	}
}

func TestSetupHeaderWording(t *testing.T) {
	home, _ := setupEnv(t)
	mkdirs(t, home, ".cursor")
	e, _ := runSetup(t, "--mcp", "--no-skill")
	if strings.Contains(e.Output, "(registered for") || !strings.Contains(e.Output, "can be registered for") {
		t.Errorf("plan must not claim registration:\n%s", e.Output)
	}
	e, _ = runSetup(t, "--mcp", "--no-skill", "--yes")
	if !strings.Contains(e.Output, "cursor       mcp   registered: created") {
		t.Errorf("results say registered:\n%s", e.Output)
	}
}

func TestSetupStaleEntries(t *testing.T) {
	home, bin := setupEnv(t)
	mkdirs(t, home, ".claude", ".codex", ".config/opencode")
	writeFile(t, filepath.Join(home, ".cursor", "mcp.json"), `{"mcpServers": {"pairmux": {"command": "/gone/Cellar/pairmux/1.6.0/bin/pairmux", "args": ["mcp", "serve"]}}}`)
	writeFile(t, filepath.Join(home, ".claude.json"), `{"mcpServers": {"pairmux": {"type": "stdio", "command": "/gone/pairmux", "args": ["mcp", "serve"]}}}`)
	writeFile(t, filepath.Join(home, ".codex", "config.toml"), "[mcp_servers.pairmux]\ncommand = \"/gone/pairmux\"\nargs = [\"mcp\", \"serve\"]\n")
	writeFile(t, filepath.Join(home, ".config", "opencode", "opencode.json"), `{"mcp": {"servers": {"pairmux": {"type": "local", "command": ["/gone/pairmux", "mcp", "serve"]}}}}`)
	log := filepath.Join(t.TempDir(), "calls")
	stubCLI(t, bin, "claude", log, 0)
	before := snapshot(t, home)
	e, rc := runSetup(t, "--yes", "--mcp", "--no-skill")
	if rc != 0 || e.Status != "unchanged" {
		t.Fatalf("rc=%d %+v", rc, e)
	}
	pm := filepath.Join(bin, "pairmux")
	for _, want := range []string{
		"claude-code  mcp   stale", "codex        mcp   stale", "cursor       mcp   stale", "opencode     mcp   stale",
		"run:  claude mcp remove --scope user pairmux",
		"then: claude mcp add --scope user pairmux -- " + pm + " mcp serve",
		"run:  codex mcp remove pairmux",
		"then: codex mcp add pairmux -- " + pm + " mcp serve",
		"replace mcpServers.pairmux in " + filepath.Join(home, ".cursor", "mcp.json"),
		"run:  opencode mcp add --global pairmux -- " + pm + " mcp serve   (replaces the entry)",
	} {
		if !strings.Contains(e.Output, want) {
			t.Errorf("missing %q:\n%s", want, e.Output)
		}
	}
	if strings.Contains(e.Output, "already registered") {
		t.Error("stale must not read as already registered")
	}
	sameSnapshot(t, before, snapshot(t, home))
	if _, err := os.Stat(log); !os.IsNotExist(err) {
		t.Error("an agent CLI was run for a stale entry")
	}
}

func TestSetupCodexInlineServersTable(t *testing.T) {
	home, _ := setupEnv(t)
	cfg := filepath.Join(home, ".codex", "config.toml")
	writeFile(t, cfg, "[mcp_servers]\npairmux = { command = \"pairmux\", args = [\"mcp\", \"serve\"] }\n")
	before := snapshot(t, home)
	e, rc := runSetup(t, "--yes", "--mcp", "--no-skill", "--agent", "codex")
	if rc != 0 || e.Status != "unchanged" || !strings.Contains(e.Output, "under [mcp_servers]") {
		t.Fatalf("rc=%d %+v", rc, e)
	}
	sameSnapshot(t, before, snapshot(t, home))
}
