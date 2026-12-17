package agents

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Older Codex versions can refuse to start on an unknown -c key. Only
// enable native hooks for a recognised release at or above 0.177.3.
func codexHasHooks(version string) bool {
	v, ok := strings.CutPrefix(strings.TrimSpace(version), "codex-cli ")
	parts := strings.Split(v, ".")
	if !ok || len(parts) != 3 {
		return false
	}
	var n [3]uint64
	for i, part := range parts {
		value, err := strconv.ParseUint(part, 10, 64)
		if err != nil {
			return false
		}
		n[i] = value
	}
	return n[0] > 0 || n[1] > 177 || n[1] == 177 && n[2] >= 3
}

// ProbeVersion runs the program with just --version. A failed or slow
// probe leaves the launch on notify alone.
func ProbeVersion(program, cwd string, env []string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, "--version")
	cmd.Dir, cmd.Env = cwd, env
	cmd.WaitDelay = 250 * time.Millisecond
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return string(out)
}

// Codex checks the whole group, with default values filled in and keys
// sorted. Its event name here is the label, not the spelling in the flag.
func codexHookHash(label, command string, timeout int) string {
	group := map[string]any{
		"event_name": label,
		"hooks": []map[string]any{{
			"async": false, "command": command, "timeout": timeout, "type": "command",
		}},
	}
	return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(compactJSON(group))))
}

// codexHooks gives this run one group with one command per event. A review
// names the layer, event, group and command it belongs to, so only these
// five definitions in the session flags layer are marked as reviewed.
func codexHooks(program string, o Options) []string {
	if o.Version == nil {
		o.Version = func(program string) string { return ProbeVersion(program, o.Cwd, nil) }
	}
	if !codexHasHooks(o.Version(program)) {
		return nil
	}
	var flags, state []string
	for _, ev := range []struct {
		name, label string
		timeout     int
	}{
		{"UserPromptSubmit", "user_prompt_submit", 10},
		{"PermissionRequest", "permission_request", 10},
		{"PostToolUse", "post_tool_use", 10},
		{"Stop", "stop", 10},
		{"Interrupt", "interrupt", 3}, // Codex caps this one at three seconds.
	} {
		command := hookCommand(o, Codex, ev.label)
		if ev.label == "post_tool_use" {
			command = resumeCommand(o, Codex, ev.label)
		}
		// If the JSON encoders might disagree about an escape, a hash
		// mismatch would leave the terminal at a review dialog.
		if !utf8.ValidString(command) || strings.ContainsFunc(command, unicode.IsControl) || strings.ContainsAny(command, "\u2028\u2029") {
			return nil
		}
		flags = append(flags, "-c", fmt.Sprintf(`hooks.%s=[{hooks=[{type="command",command=%s,timeout=%d}]}]`,
			ev.name, compactJSON(command), ev.timeout))
		state = append(state, fmt.Sprintf(`"/<session-flags>/config.toml:%s:0:0"={trusted_hash="%s"}`,
			ev.label, codexHookHash(ev.label, command, ev.timeout)))
	}
	// A separate -c for each entry would split config.toml at the dot.
	return append(flags, "-c", "hooks.state={"+strings.Join(state, ",")+"}")
}
