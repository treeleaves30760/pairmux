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
	// Cwd is the directory the program starts in (a relative --settings
	// path is read against it).
	Cwd string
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

// ClaudeSettingsFile and the other names are the files a plan may write in
// the terminal's directory.
const ClaudeSettingsFile = "agent-hooks.json"

// claudeEvents are the Claude Code hook events pairmux listens to.
var claudeEvents = []string{"UserPromptSubmit", "Stop", "StopFailure", "Notification"}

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
		args, files, err = installClaude(l.args(argv), o)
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

// installClaude hands Claude Code a settings file holding pairmux's hooks.
// Claude Code reads one --settings, so a caller's own is read, the hooks are
// added to it, and the flag is pointed at the merged file. One that cannot be
// read is left alone, with no hooks.
func installClaude(args []string, o Options) ([]string, map[string][]byte, error) {
	doc := map[string]any{}
	theirs, at, n, has := flagValue(args, "--settings")
	if has {
		var err error
		if doc, err = readSettings(theirs, o); err != nil {
			return nil, nil, fmt.Errorf("the --settings given could not be read (%v), so it was left as it is", err)
		}
	}
	hooks, ok := doc["hooks"].(map[string]any)
	if _, present := doc["hooks"]; present && !ok {
		return nil, nil, errors.New("the --settings given has a hooks value that is not an object, so it was left as it is")
	}
	if hooks == nil {
		hooks = map[string]any{}
	}
	commands := map[string]string{}
	for _, ev := range claudeEvents {
		commands[ev] = hookCommand(o, Claude, ev)
	}
	for _, ev := range claudeResumeEvents {
		commands[ev] = resumeCommand(o, Claude, ev)
	}
	for _, ev := range append(append([]string{}, claudeEvents...), claudeResumeEvents...) {
		group := map[string]any{"hooks": []any{map[string]any{
			"type": "command", "command": commands[ev], "timeout": 10,
		}}}
		switch list := hooks[ev].(type) {
		case nil:
			hooks[ev] = []any{group}
		case []any:
			hooks[ev] = append(list, group)
		default:
			return nil, nil, fmt.Errorf("the --settings given has a %s hook list that is not an array, so it was left as it is", ev)
		}
	}
	doc["hooks"] = hooks
	body, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, nil, err
	}
	file := filepath.Join(o.Dir, ClaudeSettingsFile)
	out := make([]string, 0, len(args)+2)
	if has {
		out = append(out, args[:at]...)
		out = append(out, "--settings", file)
		out = append(out, args[at+n:]...)
	} else {
		out = append(out, "--settings", file)
		out = append(out, args...)
	}
	return out, map[string][]byte{file: append(body, '\n')}, nil
}

// readSettings reads a --settings value: an inline JSON object, or the path
// of a file holding one.
func readSettings(value string, o Options) (map[string]any, error) {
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
	native := !l.ViaAlc && o.GOOS != "windows" && o.Getenv("PAIRMUX_CODEX_HOOKS") != "notify"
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
	if native && l.first > 0 {
		hooks = codexHooks(argv[l.first-1], o)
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
		var err error
		if doc, err = readSettings(theirs, o); err != nil {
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
