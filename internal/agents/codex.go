package agents

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// CodexHooksMinVersion is the oldest Codex release whose native per-run
// hooks (permission prompts and interrupted turns) pairmux enables.
const CodexHooksMinVersion = "0.177.3"

// Older Codex versions can refuse to start on an unknown -c key. Only
// enable native hooks for a recognised release at or above CodexHooksMinVersion.
func codexHasHooks(version string) bool {
	v, ok := strings.CutPrefix(strings.TrimSpace(version), "codex-cli ")
	if !ok {
		return false
	}
	major, minor, patch, ok := parseRelease(v)
	minMaj, minMin, minPatch, _ := parseRelease(CodexHooksMinVersion)
	return ok && (major > minMaj || major == minMaj && (minor > minMin || minor == minMin && patch >= minPatch))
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
func codexHooks(o Options) []string {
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
