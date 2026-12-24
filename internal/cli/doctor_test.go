package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/treeleaves30760/pairmux/internal/agents"
	"github.com/treeleaves30760/pairmux/internal/core"
	"github.com/treeleaves30760/pairmux/internal/detect"
	"github.com/treeleaves30760/pairmux/internal/output"
	"github.com/treeleaves30760/pairmux/internal/policy"
	"github.com/treeleaves30760/pairmux/internal/rundir"
	"github.com/treeleaves30760/pairmux/internal/shellhooks"
	"github.com/treeleaves30760/pairmux/internal/version"
)

func TestDoctorProbeCommand(t *testing.T) {
	tests := []struct {
		name         string
		shell        string
		preparedMode core.Mode
		gotHooks     bool
		wantCommand  string
		wantMode     core.Mode
	}{
		{"fish native hooks", "/opt/homebrew/bin/fish", core.ModeHooks, true, "true", core.ModeHooks},
		{"fish fallback", "/opt/homebrew/bin/fish", core.ModeHooks, false, "true" + shellhooks.SentinelSuffix("fish"), core.ModeSentinel},
		{"zsh degraded fallback", "/bin/zsh", core.ModeHooks, false, "true" + core.SentinelSuffix, core.ModeSentinel},
		{"dash sentinel", "/bin/dash", core.ModeSentinel, false, "true" + core.SentinelSuffix, core.ModeSentinel},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			command, mode := doctorProbeCommand(tt.shell, tt.preparedMode, tt.gotHooks)
			if command != tt.wantCommand || mode != tt.wantMode {
				t.Fatalf("doctorProbeCommand() = (%q, %q), want (%q, %q)", command, mode, tt.wantCommand, tt.wantMode)
			}
		})
	}
}

func TestDeriveTierReportsFallbackEvidence(t *testing.T) {
	if _, note := deriveTier(core.ModeHooks, false, false, true); note != "no prompt mark (A); sentinel fallback verified" {
		t.Fatalf("verified fallback note = %q", note)
	}
	if _, note := deriveTier(core.ModeHooks, false, false, false); note != "no prompt mark (A); sentinel fallback did not complete" {
		t.Fatalf("failed fallback note = %q", note)
	}
}

func TestShellNamePreservesConfiguredPath(t *testing.T) {
	t.Setenv("PAIRMUX_SHELL", "")
	shell := "/opt/homebrew/bin/fish"
	if runtime.GOOS == "windows" {
		// Windows honours $SHELL only when it names a real file (Git Bash
		// exports /usr/bin/bash, which Windows cannot start).
		shell = filepath.Join(t.TempDir(), "bash.exe")
		if err := os.WriteFile(shell, nil, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("SHELL", shell)
	if got := shellName(); got != shell {
		t.Fatalf("shellName() = %q, want configured path", got)
	}
}

func TestPairmuxShellOverridesShell(t *testing.T) {
	t.Setenv("SHELL", "/bin/zsh")
	t.Setenv("PAIRMUX_SHELL", "/usr/local/bin/fish")
	if got := shellName(); got != "/usr/local/bin/fish" {
		t.Fatalf("shellName() = %q, want PAIRMUX_SHELL", got)
	}
}

func TestWindowsIgnoresUnstartableShell(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows shell resolution")
	}
	t.Setenv("PAIRMUX_SHELL", "")
	t.Setenv("SHELL", "/usr/bin/bash") // what Git Bash exports
	if got := shellName(); got == "/usr/bin/bash" {
		t.Fatal("an unstartable POSIX $SHELL was used on Windows")
	}
}

func TestCheckSecretPromptEnv(t *testing.T) {
	t.Setenv(detect.SecretPromptEnv, "")
	if _, present := checkSecretPromptEnv(); present {
		t.Fatal("check must be absent when the variable is unset")
	}

	t.Setenv(detect.SecretPromptEnv, `hasłem.*:$`)
	ck, present := checkSecretPromptEnv()
	if !present || !ck.ok {
		t.Fatalf("valid pattern: check = %+v, present = %v", ck, present)
	}

	t.Setenv(detect.SecretPromptEnv, `([unclosed`)
	ck, present = checkSecretPromptEnv()
	if !present || ck.ok || ck.fix == "" {
		t.Fatalf("invalid pattern must fail with a fix: %+v", ck)
	}
}

func TestDoctorServerLogs(t *testing.T) {
	root := os.TempDir()
	if runtime.GOOS != "windows" {
		root = "/tmp"
	}
	tmp, err := os.MkdirTemp(root, "pmx-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmp)
	t.Setenv("PAIRMUX_TMPDIR", tmp)
	dir, err := rundir.Ensure()
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	c := builtinCtx(t, &buf)
	c.Choice.Kind = "invalid" // skip the unrelated live shell probe
	base, err := rundir.FileBase(c.Mux.SocketName())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, base+".log")
	check := func(want map[string]string) {
		t.Helper()
		buf.Reset()
		if rc := c.cmdDoctor(nil); rc != 0 {
			t.Fatal(buf.String())
		}
		var e struct {
			ServerLogs map[string]string `json:"server_logs"`
			Output     string            `json:"output"`
		}
		if err := json.Unmarshal(buf.Bytes(), &e); err != nil || !reflect.DeepEqual(e.ServerLogs, want) {
			t.Fatalf("doctor: got %v, want %v, %v", e.ServerLogs, want, err)
		}
		for _, log := range want {
			if !strings.Contains(e.Output, log) {
				t.Fatalf("missing log %q in %s", log, e.Output)
			}
		}
	}
	check(nil)
	if err := os.WriteFile(path+".1", []byte("crash"), 0o600); err != nil {
		t.Fatal(err)
	}
	check(map[string]string{"previous": path + ".1"})
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	check(map[string]string{"current": path, "previous": path + ".1"})
}

func stubDoctorAgents(t *testing.T, goos string, paths map[string]string, versions map[string]string) {
	t.Helper()
	oldLook, oldProbe, oldGOOS := doctorLookPath, doctorProbeVersion, doctorGOOS
	t.Cleanup(func() {
		doctorLookPath, doctorProbeVersion, doctorGOOS = oldLook, oldProbe, oldGOOS
	})
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	t.Setenv("CODEX_HOME", "")
	t.Setenv("PAIRMUX_CODEX_HOOKS", "")
	doctorGOOS = goos
	doctorLookPath = func(file string) (string, error) {
		if p, ok := paths[file]; ok {
			return p, nil
		}
		return "", errors.New("not found")
	}
	doctorProbeVersion = func(program string) string {
		return versions[program]
	}
}

func TestDoctorCheckAgents(t *testing.T) {
	t.Run("none found", func(t *testing.T) {
		stubDoctorAgents(t, "darwin", nil, nil)
		checks := checkAgents()
		if len(checks) != 1 || checks[0].name != "agents" || !checks[0].ok ||
			!strings.Contains(checks[0].detail, "none of claude, codex, agy on PATH") {
			t.Fatalf("checks = %+v", checks)
		}
	})

	t.Run("claude on darwin reports its turns", func(t *testing.T) {
		stubDoctorAgents(t, "darwin",
			map[string]string{agents.Claude: "/usr/local/bin/claude"},
			map[string]string{"/usr/local/bin/claude": "2.1.80 (Claude Code)\nextra line\n"})
		checks := checkAgents()
		if len(checks) != 1 || checks[0].name != "agent claude" || !checks[0].ok ||
			checks[0].detail != "/usr/local/bin/claude (2.1.80 (Claude Code)): reports its turns to pairmux" ||
			checks[0].fix != "" {
			t.Fatalf("checks = %+v", checks)
		}
	})

	t.Run("non-codex on windows does not report turns and keeps status ok", func(t *testing.T) {
		stubDoctorAgents(t, "windows",
			map[string]string{
				agents.Claude: `C:\bin\claude.exe`,
				agents.Agy:    `C:\bin\agy.exe`,
			},
			map[string]string{
				`C:\bin\claude.exe`: "2.1.80 (Claude Code)",
				`C:\bin\agy.exe`:    "agy 1.6.0",
			})
		checks := checkAgents()
		if len(checks) != 2 {
			t.Fatalf("len(checks) = %d, want 2: %+v", len(checks), checks)
		}
		for _, ck := range checks {
			if !ck.ok || !strings.Contains(ck.detail, "does not report turns: on Windows pairmux has hooks for Codex only so far") ||
				!strings.Contains(ck.fix, "fall back to the screen holding still") {
				t.Fatalf("unexpected windows check: %+v", ck)
			}
		}
		if _, issues, _ := renderDoctor(checks); issues {
			t.Fatal("unsupported agent hooks must not flip doctor status to issues")
		}
	})

	t.Run("codex old vs new version", func(t *testing.T) {
		stubDoctorAgents(t, "linux",
			map[string]string{agents.Codex: "/usr/bin/codex"},
			map[string]string{"/usr/bin/codex": "codex-cli 0.170.0"})
		oldChecks := checkAgents()
		if len(oldChecks) != 1 || !oldChecks[0].ok ||
			!strings.Contains(oldChecks[0].detail, "reports completed turns only") ||
			!strings.Contains(oldChecks[0].fix, "Codex "+agents.CodexHooksMinVersion+" or later also reports permission prompts and interrupted turns") {
			t.Fatalf("old codex = %+v", oldChecks)
		}

		stubDoctorAgents(t, "linux",
			map[string]string{agents.Codex: "/usr/bin/codex"},
			map[string]string{"/usr/bin/codex": "codex-cli " + agents.CodexHooksMinVersion})
		newChecks := checkAgents()
		if len(newChecks) != 1 || !newChecks[0].ok ||
			!strings.Contains(newChecks[0].detail, "reports its turns to pairmux") ||
			newChecks[0].fix != "" {
			t.Fatalf("new codex = %+v", newChecks)
		}
	})

	t.Run("empty version probe reports unknown version", func(t *testing.T) {
		stubDoctorAgents(t, "darwin",
			map[string]string{agents.Claude: "/opt/bin/claude"},
			map[string]string{"/opt/bin/claude": ""})
		checks := checkAgents()
		if len(checks) != 1 || !checks[0].ok ||
			!strings.Contains(checks[0].detail, "/opt/bin/claude (unknown version):") {
			t.Fatalf("unknown version = %+v", checks)
		}
	})

	t.Run("probes run concurrently", func(t *testing.T) {
		oldLook, oldProbe, oldGOOS := doctorLookPath, doctorProbeVersion, doctorGOOS
		t.Cleanup(func() {
			doctorLookPath, doctorProbeVersion, doctorGOOS = oldLook, oldProbe, oldGOOS
		})
		t.Setenv("HOME", t.TempDir())
		t.Setenv("CODEX_HOME", "")
		doctorGOOS = "darwin"
		doctorLookPath = func(file string) (string, error) { return "/bin/" + file, nil }

		var mu sync.Mutex
		started := 0
		allStarted := make(chan struct{})
		doctorProbeVersion = func(program string) string {
			mu.Lock()
			started++
			if started == 3 {
				close(allStarted)
			}
			mu.Unlock()
			select {
			case <-allStarted:
			case <-time.After(2 * time.Second):
				t.Errorf("probe for %s timed out waiting for peers (not concurrent)", program)
			}
			return "1.0.0"
		}
		checks := checkAgents()
		if len(checks) != 3 {
			t.Fatalf("len(checks) = %d, want 3", len(checks))
		}
	})
}

func TestDoctorCheckPolicy(t *testing.T) {
	t.Run("no policy file", func(t *testing.T) {
		t.Setenv(policy.Env, "")
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())
		t.Setenv("HOME", t.TempDir())
		ck := checkPolicy()
		if ck.name != "approval policy" || !ck.ok ||
			ck.detail != "none: no command is held for approval" ||
			ck.fix != "pairmux policy init writes a starter (a human runs it)" {
			t.Fatalf("none policy = %+v", ck)
		}
	})

	t.Run("valid default policy with two rules hides rule text", func(t *testing.T) {
		cfg := t.TempDir()
		t.Setenv(policy.Env, "")
		t.Setenv("XDG_CONFIG_HOME", cfg)
		dir := filepath.Join(cfg, "pairmux")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "policy")
		body := "ask secret-token-rule #secret reason\ndeny another-secret\n"
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		ck := checkPolicy()
		if !ck.ok || ck.detail != "2 rule(s) from "+path || ck.fix != "" ||
			strings.Contains(ck.detail, "secret-token-rule") {
			t.Fatalf("default valid policy = %+v", ck)
		}
	})

	t.Run("explicit PAIRMUX_POLICY path", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "custom.policy")
		if err := os.WriteFile(path, []byte("ask git\\s+push\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv(policy.Env, path)
		ck := checkPolicy()
		if !ck.ok || ck.detail != "1 rule(s) from "+path+" (PAIRMUX_POLICY)" || ck.fix != "" {
			t.Fatalf("explicit policy = %+v", ck)
		}
	})

	t.Run("malformed policy flips status to issues and surfaces fix in next", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "broken.policy")
		if err := os.WriteFile(path, []byte("bogus_action foo\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv(policy.Env, path)
		ck := checkPolicy()
		if ck.ok || ck.detail == "" ||
			ck.fix != "every gated command is refused with E_POLICY until a human fixes or removes "+path {
			t.Fatalf("malformed policy = %+v", ck)
		}
		_, issues, topFix := renderDoctor([]doctorCheck{{name: "backend", ok: true, detail: "ok"}, ck})
		if !issues || topFix != ck.fix {
			t.Fatalf("renderDoctor: issues=%v topFix=%q, want true and %q", issues, topFix, ck.fix)
		}
	})
}

func TestDoctorJSONChecksAndHumanUnchanged(t *testing.T) {
	root := os.TempDir()
	if runtime.GOOS != "windows" {
		root = "/tmp"
	}
	tmp, err := os.MkdirTemp(root, "pmx-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmp)
	t.Setenv("PAIRMUX_TMPDIR", tmp)
	t.Setenv("PAIRMUX_NOTIFY", "off")
	t.Setenv("PAIRMUX_NOTIFY_CMD", "")
	t.Setenv(detect.SecretPromptEnv, `token:$`)
	stubDoctorAgents(t, "darwin",
		map[string]string{agents.Claude: "/usr/local/bin/claude"},
		map[string]string{"/usr/local/bin/claude": "2.1.80 (Claude Code)"})

	badPolicy := filepath.Join(t.TempDir(), "bad.policy")
	if err := os.WriteFile(badPolicy, []byte("not_an_action foo\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(policy.Env, badPolicy)

	dir, err := rundir.Ensure()
	if err != nil {
		t.Fatal(err)
	}
	var jbuf bytes.Buffer
	c := builtinCtx(t, &jbuf)
	c.Choice.Kind = "invalid" // skip the unrelated live shell probe
	base, err := rundir.FileBase(c.Mux.SocketName())
	if err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(dir, base+".log")
	if err := os.WriteFile(logPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(logPath+".1", []byte("crash"), 0o600); err != nil {
		t.Fatal(err)
	}

	if rc := c.cmdDoctor(nil); rc != 0 {
		t.Fatalf("json doctor rc=%d out=%s", rc, jbuf.String())
	}
	var env output.Envelope
	if err := json.Unmarshal(jbuf.Bytes(), &env); err != nil {
		t.Fatalf("unmarshal: %v\n%s", err, jbuf.String())
	}
	if env.Status != "issues" || len(env.Checks) == 0 {
		t.Fatalf("status=%q len(checks)=%d", env.Status, len(env.Checks))
	}

	// Re-render from env.Checks and assert byte-for-byte parity with env.Output.
	rebuilt := make([]doctorCheck, len(env.Checks))
	var policyCheck *output.Check
	for i, ck := range env.Checks {
		rebuilt[i] = doctorCheck{name: ck.Name, ok: ck.OK, detail: ck.Detail, fix: ck.Fix}
		if ck.Name == "approval policy" {
			c := ck
			policyCheck = &c
		}
	}
	wantBody, wantIssues, wantTopFix := renderDoctor(rebuilt)
	if env.Output != wantBody || !wantIssues {
		t.Fatalf("env.Output differs from renderDoctor(env.Checks):\ngot:\n%s\nwant:\n%s", env.Output, wantBody)
	}
	if len(env.Next) == 0 || env.Next[0] != wantTopFix {
		t.Fatalf("next=%q, want [%q]", env.Next, wantTopFix)
	}
	if policyCheck == nil || policyCheck.OK || !strings.Contains(policyCheck.Fix, badPolicy) {
		t.Fatalf("policyCheck = %+v", policyCheck)
	}

	// Run without --json: human output must be identical to renderDoctor's
	// output wrapped by output.Emit, with no "checks" field rendered.
	var hbuf bytes.Buffer
	ch := *c
	ch.JSON = false
	ch.Stdout = &hbuf
	if rc := ch.cmdDoctor(nil); rc != 0 {
		t.Fatalf("human doctor rc=%d out=%s", rc, hbuf.String())
	}
	var wantHuman bytes.Buffer
	output.Emit(&wantHuman, false, output.Envelope{
		OK:     true,
		Status: env.Status,
		Output: env.Output,
		Next:   env.Next,
	})
	if hbuf.String() != wantHuman.String() {
		t.Fatalf("human doctor output changed:\ngot:\n%s\nwant:\n%s", hbuf.String(), wantHuman.String())
	}
	if strings.Contains(hbuf.String(), "checks:") || strings.Contains(hbuf.String(), "checks=") {
		t.Fatalf("human output unexpectedly mentions checks:\n%s", hbuf.String())
	}
}

// TestDoctorCheckNamesPinned pins every check name doctor can produce.
// Renaming any check name is a breaking change for callers reading --json checks.
func TestDoctorCheckNamesPinned(t *testing.T) {
	want := map[string]bool{
		"backend":             true,
		"state dir":           true,
		"live probe":          true,
		"agents":              true,
		"agent claude":        true,
		"agent codex":         true,
		"agent agy":           true,
		"approval policy":     true,
		"notifier":            true,
		"off-desk notify":     true,
		"secret prompts":      true,
		"built-in server log": true,
		"previous server log": true,
	}

	root := os.TempDir()
	if runtime.GOOS != "windows" {
		root = "/tmp"
	}
	tmp, err := os.MkdirTemp(root, "pmx-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmp)
	t.Setenv("PAIRMUX_TMPDIR", tmp)
	t.Setenv("PAIRMUX_NOTIFY", "off")
	t.Setenv("PAIRMUX_NOTIFY_CMD", "")
	t.Setenv(policy.Env, "")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv(detect.SecretPromptEnv, `secret:$`)

	dir, err := rundir.Ensure()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	collect := func(paths map[string]string) {
		stubDoctorAgents(t, "darwin", paths, map[string]string{
			"/bin/claude": "2.1.80 (Claude Code)",
			"/bin/codex":  "codex-cli " + agents.CodexHooksMinVersion,
			"/bin/agy":    "1.6.0",
		})
		var buf bytes.Buffer
		c := builtinCtx(t, &buf)
		c.Choice.Kind = "invalid" // skip live shell probe
		base, err := rundir.FileBase(c.Mux.SocketName())
		if err != nil {
			t.Fatal(err)
		}
		logPath := filepath.Join(dir, base+".log")
		_ = os.WriteFile(logPath, nil, 0o600)
		_ = os.WriteFile(logPath+".1", []byte("crash"), 0o600)
		if rc := c.cmdDoctor(nil); rc != 0 {
			t.Fatal(buf.String())
		}
		var env output.Envelope
		if err := json.Unmarshal(buf.Bytes(), &env); err != nil {
			t.Fatal(err)
		}
		for _, ck := range env.Checks {
			got[ck.Name] = true
		}
	}
	collect(nil)
	collect(map[string]string{
		agents.Claude: "/bin/claude",
		agents.Codex:  "/bin/codex",
		agents.Agy:    "/bin/agy",
	})

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("doctor check names changed:\n got: %v\nwant: %v", got, want)
	}
}

func TestServerRunningNamesAnotherVersion(t *testing.T) {
	if got := serverRunning(version.Version); got != "; server running (pairmux "+version.Version+")" {
		t.Errorf("the same version: %q", got)
	}
	got := serverRunning("1.2.3")
	for _, want := range []string{"server running (pairmux 1.2.3)", "not this " + version.Version, "after its last terminal is closed"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q does not say %q", got, want)
		}
	}
}
