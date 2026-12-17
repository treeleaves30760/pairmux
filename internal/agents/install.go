package agents

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Options is what Install needs to know about the run it prepares.
type Options struct {
	// Exe is the pairmux binary the hooks run.
	Exe string
	// Dir is the terminal's own state directory: the one place Install's
	// files go.
	Dir string
	// Cwd is where the program starts and agy reads a relative --settings.
	Cwd string
	// Bare lets a host opt in to extra flags without giving up any of its own.
	Bare bool
	// Getenv reads the program's environment (HOME, CODEX_HOME), not
	// necessarily this process's.
	Getenv func(string) string
	// ReadFile reads a file of the user's; nil is os.ReadFile.
	ReadFile func(string) ([]byte, error)
	// Version returns the output of program --version, or "" on failure.
	// With nil, Install runs it with a three-second timeout.
	Version func(program string) string
	// GOOS is the system the program runs on; "" is this one.
	GOOS string
}

// Plan is what Install decided for one launch.
type Plan struct {
	Tool string
	// Hooks reports that this run will tell pairmux about its turns. When it
	// is false Why says what stood in the way, Argv is the argv as given and
	// Files is empty.
	Hooks bool
	// Starts means this run reports turn starts and permission prompts
	// as well as turn ends.
	Starts bool
	Why    string
	Argv   []string
	// Files are written (0600) before the program starts, by path.
	Files map[string][]byte
}

// claudeEvents are the Claude Code hook events pairmux listens to.
//
// PermissionRequest runs as Claude Code is about to draw a permission prompt
// (and not when its auto mode decides the call itself); the Notification for
// the same prompt comes about six seconds later, and is kept for the dialogs
// that have no PermissionRequest (an MCP server's question).
var claudeEvents = []string{"UserPromptSubmit", "Stop", "StopFailure", "PermissionRequest", "Notification"}

// claudeResumeEvents are listened to only while the agent is stopped at a
// permission prompt: a tool call finishing is how Claude Code says the
// prompt was answered. They fire on every tool call, so their command first
// tests for the marker the blocked turn left (BlockedMarker) and starts
// pairmux only when it is there.
var claudeResumeEvents = []string{"PostToolUse", "PostToolUseFailure"}

// BlockedMarker is the file, in the terminal's directory, that exists while
// its agent is stopped at a prompt its CLI reported.
const BlockedMarker = "agent.blocked"

// resumeCommand runs a hook only when the blocked marker exists; either way
// it exits 0.
func resumeCommand(o Options, tool, event string) string {
	return `[ ! -e ` + shQuote(filepath.ToSlash(filepath.Join(o.Dir, BlockedMarker))) + ` ] || ` + hookCommand(o, tool, event)
}

// Install plans the hook configuration for an agent launch found by Detect.
// The argv it returns differs from the one given only in the CLI's own
// arguments, and only by the flags that carry the configuration.
func Install(argv []string, l Launch, o Options) Plan {
	if o.ReadFile == nil {
		o.ReadFile = os.ReadFile
	}
	if o.Getenv == nil {
		o.Getenv = os.Getenv
	}
	if o.GOOS == "" {
		o.GOOS = runtime.GOOS
	}
	p := Plan{Tool: l.Tool, Argv: argv}
	var args []string
	var files map[string][]byte
	var err error
	switch {
	case o.GOOS == "windows" && l.Tool != Codex:
		// Claude Code and agy run a hook as a command line, through a shell
		// of their choosing. Only Codex's notify takes an argv.
		err = errors.New("on Windows pairmux has hooks for Codex only so far")
	case l.Tool == Claude:
		args, files, err = installClaude(argv, l, o)
	case l.Tool == Codex:
		args, p.Starts, err = installCodex(argv, l, o)
	case l.Tool == Agy:
		if l.ViaAlc {
			err = errors.New("agy started through alc gets its settings from alc")
		} else {
			args, err = installAgy(l.args(argv), o)
		}
	default:
		err = fmt.Errorf("no hooks are known for %q", l.Tool)
	}
	if err != nil {
		p.Why = err.Error()
		return p
	}
	if l.Tool == Claude || l.Tool == Agy {
		p.Starts = true
	}
	p.Hooks, p.Argv, p.Files = true, l.withArgs(argv, args), files
	return p
}

// hookCommand is the shell command line a hook runs. It names the terminal's
// directory itself, so a hook finds its terminal without anything in the
// program's environment: a --bare program's hooks work too.
func hookCommand(o Options, tool, event string) string {
	return shQuote(o.Exe) + " hook " + tool + " " + event + " --dir " + shQuote(o.Dir)
}

const claudeManifest = `{
  "name": "pairmux-turns",
  "version": "1.0.0",
  "description": "Reports this session's turns to the pairmux terminal it runs in. Added by pairmux for this run only."
}
`

// A host can update its --settings file while the session is running.
// --plugin-dir is repeatable and lets Claude Code keep reading that file
// at its original path, even after the terminal's directory is gone.
func installClaude(argv []string, l Launch, o Options) ([]string, map[string][]byte, error) {
	if v, ok := strings.CutSuffix(strings.TrimSpace(l.version(argv, o)), " (Claude Code)"); ok {
		// Before 2.1.76 --plugin-dir took every word after it as one more
		// directory, a prompt given on the command line included.
		major, minor, patch, known := parseRelease(v)
		if known && (major < 2 || major == 2 && (minor < 1 || minor == 1 && patch < 76)) {
			return nil, nil, errors.New("this Claude Code is older than 2.1.76, which the hooks need")
		}
	}

	hooks := map[string]any{}
	add := func(event, command string) {
		handler := map[string]any{"type": "command", "command": command, "timeout": 10}
		hooks[event] = []any{map[string]any{"hooks": []any{handler}}}
	}
	for _, ev := range claudeEvents {
		add(ev, hookCommand(o, Claude, ev))
	}
	for _, ev := range claudeResumeEvents {
		add(ev, resumeCommand(o, Claude, ev))
	}
	body, err := json.MarshalIndent(map[string]any{"hooks": hooks}, "", "  ")
	if err != nil {
		return nil, nil, err
	}
	dir := filepath.Join(o.Dir, "claude-plugin")
	files := map[string][]byte{
		filepath.Join(dir, ".claude-plugin", "plugin.json"): []byte(claudeManifest),
		filepath.Join(dir, "hooks", "hooks.json"):           append(body, '\n'),
	}
	return append([]string{"--plugin-dir", dir}, l.args(argv)...), files, nil
}

// agy accepts either inline JSON or a file path for --settings.
func readAgySettings(value string, o Options) (map[string]any, error) {
	text := []byte(value)
	if !strings.HasPrefix(strings.TrimSpace(value), "{") {
		path := value
		if !filepath.IsAbs(path) {
			path = filepath.Join(o.Cwd, path)
		}
		b, err := o.ReadFile(path)
		if err != nil {
			return nil, errors.New("no such file")
		}
		text = bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))
	}
	var doc map[string]any
	if err := json.Unmarshal(text, &doc); err != nil || doc == nil {
		return nil, errors.New("not a JSON object")
	}
	return doc, nil
}

// noUpdateCheck keeps Codex from opening on its update prompt, which nobody
// is there to answer in a terminal an agent drives.
const noUpdateCheck = "check_for_update_on_startup=false"

// installCodex keeps notify even with native hooks so turn ends still
// arrive if the user skips a hook review.
func installCodex(argv []string, l Launch, o Options) ([]string, bool, error) {
	args := l.args(argv)
	native := o.GOOS != "windows" && o.Getenv("PAIRMUX_CODEX_HOOKS") != "notify"
	for i, a := range args {
		if a == "--" {
			break
		}
		kv := ""
		switch {
		case (a == "-c" || a == "--config") && i+1 < len(args):
			kv = args[i+1]
		case strings.HasPrefix(a, "--config="):
			kv = a[len("--config="):]
		case strings.HasPrefix(a, "-c"):
			kv = strings.TrimPrefix(a[2:], "=")
		}
		key, _, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		switch {
		case key == "notify":
			return nil, false, errors.New("this run sets its own notify program, which was left as it is")
		case key == "hooks" || strings.HasPrefix(key, "hooks."):
			// The caller's hooks share the session flags layer. Their
			// indexes or their review table could collide with ours.
			native = false
		}
	}
	notify, err := codexNotify(o)
	if err != nil {
		return nil, false, err
	}
	out := []string{"-c", noUpdateCheck, "-c", "notify=" + tomlStringArray(notify)}
	var hooks []string
	if native && codexHasHooks(l.version(argv, o)) {
		hooks = codexHooks(o)
		out = append(out, hooks...)
	}
	return append(out, args...), len(hooks) != 0, nil
}

// The override replaces a notify the user configured, so that one is read
// from their config.toml and run after pairmux's.
func codexNotify(o Options) ([]string, error) {
	home := o.Getenv("CODEX_HOME")
	if home == "" {
		if h := userHome(o); h != "" {
			home = filepath.Join(h, ".codex")
		}
	}
	notify := []string{o.Exe, "hook", Codex, "notify", "--dir", o.Dir}
	if home != "" {
		path := filepath.Join(home, "config.toml")
		conf, err := o.ReadFile(path)
		switch {
		case errors.Is(err, os.ErrNotExist):
		case err != nil:
			// Codex may read what pairmux cannot; a notify in there would be
			// replaced unseen.
			return nil, fmt.Errorf("%s could not be read (%v), and a notify program in it would be silenced", path, err)
		default:
			prev, found, err := topLevelStringArray(conf, "notify")
			if err != nil {
				return nil, fmt.Errorf("the notify program in %s could not be read (%v), and replacing it would silence it", path, err)
			}
			if found && len(prev) > 0 {
				chain, err := json.Marshal(prev)
				if err != nil {
					return nil, err
				}
				notify = append(notify, "--then", string(chain))
			}
		}
	}
	return notify, nil
}

// userHome is the home directory of the user the program runs as.
func userHome(o Options) string {
	if h := o.Getenv("HOME"); h != "" {
		return h
	}
	return o.Getenv("USERPROFILE")
}

// tomlStringArray renders words as a TOML array of basic strings. A JSON
// string is one: every escape JSON writes is an escape TOML reads.
func tomlStringArray(words []string) string {
	var b strings.Builder
	b.WriteByte('[')
	for i, w := range words {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(compactJSON(w))
	}
	b.WriteByte(']')
	return b.String()
}

// compactJSON keeps shell punctuation literal in both TOML strings and
// the JSON Codex hashes when checking a hook.
func compactJSON(v any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return strings.TrimSuffix(buf.String(), "\n")
}

// installAgy gives agy a status-line command for this run. agy runs it with
// the session's state on every change, which is the one per-run signal it
// has; with stack_with_default the user's status line stays as it is. A run
// or a user that already has a status-line command keeps it, and gets no
// hooks.
func installAgy(args []string, o Options) ([]string, error) {
	doc := map[string]any{}
	theirs, at, n, has := flagValue(args, "--settings")
	if has {
		// Adding a status line would replace the host's flag with a
		// snapshot. A bare launch must keep every argument it was given.
		if o.Bare {
			return nil, errors.New("agy needs --settings for hooks, and --bare leaves the host's --settings unchanged")
		}
		var err error
		if doc, err = readAgySettings(theirs, o); err != nil {
			return nil, fmt.Errorf("the --settings given could not be read (%v), so it was left as it is", err)
		}
	}
	if _, set := doc["statusLine"]; set {
		return nil, errors.New("this run sets its own status line, which is the one signal agy gives")
	}
	if home := userHome(o); home != "" {
		path := filepath.Join(home, ".gemini", "antigravity-cli", "settings.json")
		b, err := o.ReadFile(path)
		switch {
		case errors.Is(err, os.ErrNotExist):
		case err != nil:
			return nil, fmt.Errorf("%s could not be read (%v), and a status line in it would be replaced", path, err)
		default:
			// A file pairmux cannot make out may still hold a status line
			// agy can: it is not replaced unseen.
			var user map[string]any
			if err := json.Unmarshal(bytes.TrimPrefix(b, []byte("\xef\xbb\xbf")), &user); err != nil {
				return nil, fmt.Errorf("%s is not a JSON object pairmux can read, and a status line in it would be replaced", path)
			}
			if _, set := user["statusLine"]; set {
				return nil, errors.New("your agy settings have a status line of their own, which is the one signal agy gives")
			}
		}
	}
	doc["statusLine"] = map[string]any{"command": hookCommand(o, Agy, "statusline"), "stack_with_default": true}
	body, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(args)+2)
	if has {
		out = append(out, args[:at]...)
		out = append(out, "--settings", string(body))
		out = append(out, args[at+n:]...)
	} else {
		out = append(out, "--settings", string(body))
		out = append(out, args...)
	}
	return out, nil
}
