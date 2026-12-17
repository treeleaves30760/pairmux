package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestBareAgentPlans(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Claude Code and agy hooks need sh")
	}
	root := t.TempDir()
	t.Setenv(AgentHooksEnv, "")
	t.Setenv("HOME", root)
	t.Setenv("CODEX_HOME", root)
	t.Setenv("PAIRMUX_CODEX_HOOKS", "")
	old := agentProbe
	defer func() { agentProbe = old }()
	agentProbe = func(program, cwd string, env []string) string {
		switch program {
		case "claude":
			return "2.1.351 (Claude Code)"
		case "codex":
			return "codex-cli 0.177.3"
		}
		t.Fatalf("unexpected probe of %q", program)
		return ""
	}
	c := &Ctx{}
	for _, argv := range [][]string{
		{"claude", "--settings", "live.json", "--plugin-dir", "other"},
		{"codex", "-c", `model="m"`, "--profile", "work"},
		{"agy", "--model", "m"},
	} {
		plan := c.planAgentHooks(slices.Clone(argv), root, root, nil, nil, true, false, true)
		hostArgs := argv[1:]
		if plan.hooks != hooksActive || !plan.starts || len(plan.argv) <= len(argv) || plan.argv[0] != argv[0] ||
			!slices.Equal(plan.argv[len(plan.argv)-len(hostArgs):], hostArgs) {
			t.Fatalf("bare launch %q: %+v", argv, plan)
		}
		if argv[0] == "claude" {
			checkClaudePluginFiles(t, plan, root)
		}
	}
	argv := []string{"agy", "--settings", `{"model":"m"}`}
	plan := c.planAgentHooks(slices.Clone(argv), root, root, nil, nil, true, false, true)
	if plan.hooks != hooksNone || plan.starts || !strings.Contains(plan.why, "--settings") || !slices.Equal(plan.argv, argv) {
		t.Errorf("agy with host settings: %+v", plan)
	}
}

func checkClaudePluginFiles(t *testing.T, plan agentPlan, root string) {
	t.Helper()
	if len(plan.files) != 2 {
		t.Fatalf("got %d plugin files, want 2", len(plan.files))
	}
	if err := plan.writeFiles(); err != nil {
		t.Fatal(err)
	}
	plugin := filepath.Join(root, "claude-plugin")
	for _, path := range []string{plugin, filepath.Join(plugin, ".claude-plugin"), filepath.Join(plugin, "hooks")} {
		info, err := os.Stat(path)
		if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
			t.Errorf("plugin directory %s: %v, %v", path, info, err)
		}
	}
	for path, want := range plan.files {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("plugin file %s: %v, %v", path, info, err)
		}
		if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, want) {
			t.Errorf("plugin file %s differs from plan: %v", path, err)
		}
	}
}
