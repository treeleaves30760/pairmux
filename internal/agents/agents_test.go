package agents

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func TestDetect(t *testing.T) {
	for _, tc := range []struct {
		argv []string
		tool string
		alc  bool
	}{
		{[]string{"claude"}, Claude, false},
		{[]string{"/usr/local/bin/claude", "--model", "opus"}, Claude, false},
		{[]string{`C:\Tools\Codex.EXE`, "resume"}, Codex, false},
		{[]string{"agy", "-p", "hi"}, Agy, false},
		{[]string{"alc", "claude"}, Claude, true},
		{[]string{"alc", "--no-share", "codex", "--", "resume"}, Codex, true},
		{[]string{"alc", "-p", "openrouter", "claude", "--model", "x"}, Claude, true},
		{[]string{"alc", "--provider", "claude", "codex"}, Codex, true}, // "claude" is the profile here
		{[]string{"alc", "share", "claude"}, "", false},
		{[]string{"alc", "doctor"}, "", false},
		{[]string{"alc"}, "", false},
		{[]string{"bash", "-c", "claude"}, "", false},
		{[]string{"claude-wrapper"}, "", false},
		{nil, "", false},
	} {
		l, ok := Detect(tc.argv)
		if ok != (tc.tool != "") || l.Tool != tc.tool || l.ViaAlc != tc.alc {
			t.Errorf("Detect(%q) = %+v, %v; want tool %q alc %v", tc.argv, l, ok, tc.tool, tc.alc)
		}
	}
}

func TestFlagValue(t *testing.T) {
	for _, tc := range []struct {
		args  []string
		value string
		at, n int
		ok    bool
	}{
		{[]string{"--settings", "a.json"}, "a.json", 0, 2, true},
		{[]string{"-x", "--settings=b.json", "y"}, "b.json", 1, 1, true},
		{[]string{"--settings", "a", "--settings", "b"}, "b", 2, 2, true},
		{[]string{"--", "--settings", "a"}, "", 0, 0, false},
		{[]string{"--settings"}, "", 0, 0, false},
		{[]string{"--settingsx", "a"}, "", 0, 0, false},
	} {
		v, at, n, ok := flagValue(tc.args, "--settings")
		if v != tc.value || at != tc.at || n != tc.n || ok != tc.ok {
			t.Errorf("flagValue(%q) = %q, %d, %d, %v", tc.args, v, at, n, ok)
		}
	}
}

func opts(t *testing.T, files map[string]string, env map[string]string) Options {
	t.Helper()
	// The installers are the same on every system but for which CLIs get
	// hooks at all (TestInstallOnWindows): the rest is tested as on Linux,
	// with the files named the way these tests write them.
	return Options{
		Exe: "/opt/pair mux/pairmux", Dir: "/state/term", Cwd: "/work", GOOS: "linux",
		Getenv:  func(k string) string { return env[k] },
		Version: func(string) string { return "" },
		ReadFile: func(p string) ([]byte, error) {
			s, ok := files[filepath.ToSlash(p)]
			switch {
			case !ok:
				return nil, os.ErrNotExist
			case s == unreadable:
				return nil, os.ErrPermission
			}
			return []byte(s), nil
		},
	}
}

// unreadable is the content of a file that is there and cannot be read.
const unreadable = "\x00unreadable"

func install(t *testing.T, argv []string, o Options) Plan {
	t.Helper()
	l, ok := Detect(argv)
	if !ok {
		t.Fatalf("Detect(%q) found nothing", argv)
	}
	return Install(argv, l, o)
}

func TestInstallClaude(t *testing.T) {
	o := opts(t, nil, nil)
	o.Dir = "/state/worker's terminal"
	dir := filepath.Join(o.Dir, "claude-plugin")
	o.ReadFile = func(path string) ([]byte, error) {
		t.Fatalf("read a caller's file: %s", path)
		return nil, os.ErrNotExist
	}
	o.Version = func(program string) string {
		if program != "claude" {
			t.Fatalf("unexpected probe of %q", program)
		}
		return "2.1.349 (Claude Code)\n"
	}
	for _, tc := range []struct {
		name       string
		argv, want []string
	}{
		{"plain", []string{"claude"}, []string{"claude", "--plugin-dir", dir}},
		{"caller flags", []string{"claude", "--settings", "X", "--plugin-dir", "Y"},
			[]string{"claude", "--plugin-dir", dir, "--settings", "X", "--plugin-dir", "Y"}},
		{"inline and repeated", []string{"claude", "-c", `--settings={"model":"haiku"}`, "--plugin-dir=A", "--plugin-dir", "B"},
			[]string{"claude", "--plugin-dir", dir, "-c", `--settings={"model":"haiku"}`, "--plugin-dir=A", "--plugin-dir", "B"}},
		{"alc with separator", []string{"alc", "--no-share", "claude", "--", "--settings", "live.json", "--resume"},
			[]string{"alc", "--no-share", "claude", "--", "--plugin-dir", dir, "--settings", "live.json", "--resume"}},
		{"alc without separator", []string{"alc", "claude", "--model", "x"},
			[]string{"alc", "claude", "--model", "x", "--", "--plugin-dir", dir}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := install(t, tc.argv, o)
			if !p.Hooks || !p.Starts || !reflect.DeepEqual(p.Argv, tc.want) {
				t.Fatalf("plan = %+v, want argv %q", p, tc.want)
			}
			checkClaudePlugin(t, dir, p.Files)
		})
	}

	// A --cmd prefix stays outside the CLI's argv even when the plugin
	// directory itself needs shell quoting.
	prefix, argv, ok := CommandArgv(`env -u OLD FOO='a b' claude --settings 'my settings'`)
	if !ok {
		t.Fatal("could not read the env launch")
	}
	p := install(t, argv, o)
	gotPrefix, got, ok := CommandArgv(Rejoin(prefix, p.Argv))
	want := []string{"claude", "--plugin-dir", dir, "--settings", "my settings"}
	if !ok || gotPrefix != `env -u OLD FOO='a b' ` || !reflect.DeepEqual(got, want) {
		t.Fatalf("env launch = %q %q", gotPrefix, got)
	}
	checkClaudePlugin(t, dir, p.Files)
}

func checkClaudePlugin(t *testing.T, dir string, files map[string][]byte) {
	t.Helper()
	if len(files) != 2 {
		t.Fatalf("got %d plugin files, want 2", len(files))
	}
	var manifest struct{ Name, Version, Description string }
	if err := json.Unmarshal(files[filepath.Join(dir, ".claude-plugin", "plugin.json")], &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest.Name != "pairmux-turns" || manifest.Version == "" ||
		manifest.Description != "Reports this session's turns to the pairmux terminal it runs in. Added by pairmux for this run only." {
		t.Errorf("manifest = %+v", manifest)
	}

	var doc struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Type, Command string
				Timeout       int
			}
		}
	}
	if err := json.Unmarshal(files[filepath.Join(dir, "hooks", "hooks.json")], &doc); err != nil {
		t.Fatal(err)
	}
	events := []string{"UserPromptSubmit", "Stop", "StopFailure", "PermissionRequest", "Notification", "PostToolUse", "PostToolUseFailure"}
	if len(doc.Hooks) != len(events) {
		t.Errorf("got %d events, want %d", len(doc.Hooks), len(events))
	}
	for _, event := range events {
		groups := doc.Hooks[event]
		if len(groups) != 1 || len(groups[0].Hooks) != 1 {
			t.Fatalf("%s groups = %+v", event, groups)
		}
		want := `'/opt/pair mux/pairmux' hook claude ` + event + ` --dir '/state/worker'\''s terminal'`
		if event == "PostToolUse" || event == "PostToolUseFailure" {
			want = `[ ! -e '/state/worker'\''s terminal/agent.blocked' ] || ` + want
		}
		if h := groups[0].Hooks[0]; h.Type != "command" || h.Timeout != 10 || h.Command != want {
			t.Errorf("%s handler = %+v, want command %q with timeout 10", event, h, want)
		}
	}
}

func TestClaudeVersions(t *testing.T) {
	argv := []string{"/opt/bin/claude", "--settings", "live.json"}
	for _, tc := range []struct {
		version string
		hooks   bool
	}{
		{"1.99.99 (Claude Code)", false},
		{"2.0.100 (Claude Code)\n", false},
		{"2.1.0 (Claude Code)", false},
		{"2.1.75 (Claude Code)", false},
		{"2.1.76 (Claude Code)", true},
		{"2.1.351 (Claude Code)", true},
		{"3.0.0 (Claude Code)", true},
		{"", true},
		{"unknown", true},
		{"2.0.x (Claude Code)", true},
		{"1.2.3 (other)", true},
	} {
		o := opts(t, nil, nil)
		o.Version = func(program string) string {
			if program != argv[0] {
				t.Fatalf("version probe ran on %q", program)
			}
			return tc.version
		}
		p := install(t, argv, o)
		if p.Hooks != tc.hooks || p.Starts != tc.hooks {
			t.Errorf("%q: plan = %+v", tc.version, p)
		} else if !tc.hooks {
			if len(p.Files) != 0 || !reflect.DeepEqual(argv, p.Argv) || !strings.Contains(p.Why, "older than 2.1.76") {
				t.Errorf("%q: old Claude Code got %+v", tc.version, p)
			}
		} else if len(p.Files) != 2 || len(p.Argv) != len(argv)+2 || p.Argv[1] != "--plugin-dir" {
			t.Errorf("%q: missing plugin: %+v", tc.version, p)
		}
	}
}

func TestInstallThroughAlc(t *testing.T) {
	o := opts(t, nil, nil)
	o.Version = func(program string) string {
		t.Fatalf("unexpected version probe through alc: %q", program)
		return ""
	}
	if p := install(t, []string{"alc", "claude"}, o); !p.Hooks || !p.Starts {
		t.Errorf("alc claude: plan = %+v", p)
	}
	if p := install(t, []string{"alc", "agy"}, o); p.Hooks || p.Why == "" {
		t.Errorf("alc agy: plan = %+v", p)
	}
}

func TestInstallCodex(t *testing.T) {
	p := install(t, []string{"codex", "--yolo"}, opts(t, nil, map[string]string{"HOME": "/home/u"}))
	want := []string{"codex", "-c", noUpdateCheck, "-c", `notify=["/opt/pair mux/pairmux","hook","codex","notify","--dir","/state/term"]`, "--yolo"}
	if !p.Hooks || !reflect.DeepEqual(p.Argv, want) {
		t.Fatalf("plan = %+v", p)
	}
}

func TestInstallCodexChainsTheUsersNotify(t *testing.T) {
	conf := "model = \"x\"\nnotify = [\"/Apps/My Notifier\", 'turn-ended']\n\n[projects.\"/a\"]\ntrust_level = \"trusted\"\n"
	for name, env := range map[string]map[string]string{
		"home":       {"HOME": "/home/u"},
		"codex home": {"HOME": "/elsewhere", "CODEX_HOME": "/home/u/.codex"},
	} {
		t.Run(name, func(t *testing.T) {
			p := install(t, []string{"codex"}, opts(t, map[string]string{"/home/u/.codex/config.toml": conf}, env))
			if !p.Hooks || len(p.Argv) != 5 {
				t.Fatalf("plan = %+v", p)
			}
			notify, found, err := topLevelStringArray([]byte(p.Argv[4]), "notify")
			if err != nil || !found {
				t.Fatalf("the override is not a TOML array of strings: %q (%v)", p.Argv[4], err)
			}
			if len(notify) != 8 || notify[4] != "--dir" || notify[5] != "/state/term" || notify[6] != "--then" {
				t.Fatalf("notify = %q", notify)
			}
			var prev []string
			if err := json.Unmarshal([]byte(notify[7]), &prev); err != nil || !reflect.DeepEqual(prev, []string{"/Apps/My Notifier", "turn-ended"}) {
				t.Errorf("chained notify = %q (%v)", prev, err)
			}
		})
	}
}

func TestInstallCodexLeavesItsOwnNotifyAlone(t *testing.T) {
	for _, argv := range [][]string{
		{"codex", "-c", `notify=["x"]`},
		{"codex", "--config", ` notify = ["x"]`},
		{"codex", `--config=notify=["x"]`},
	} {
		if p := install(t, argv, opts(t, nil, nil)); p.Hooks || !reflect.DeepEqual(p.Argv, argv) {
			t.Errorf("%q: plan = %+v", argv, p)
		}
	}
	// A notify that cannot be read is not replaced: that would silence it.
	home := map[string]string{"HOME": "/home/u"}
	for name, conf := range map[string]string{
		"not an array":        "notify = \"a string\"\n",
		"a file not readable": unreadable,
	} {
		p := install(t, []string{"codex"}, opts(t, map[string]string{"/home/u/.codex/config.toml": conf}, home))
		if p.Hooks || p.Why == "" {
			t.Errorf("%s: plan = %+v", name, p)
		}
	}
	// A config that only looks different is read all the same: a byte-order
	// mark, a quoted key.
	for name, conf := range map[string]string{
		"bom":          "\xef\xbb\xbfnotify = [\"mine\"]\n",
		"quoted key":   "model = \"x\"\n\"notify\" = [\"mine\"]\n",
		"literal key":  "'notify' = [\"mine\"]\n",
		"userprofile":  "notify = [\"mine\"]\n",
		"prefix edits": "notify = [\"mine\"]\n",
	} {
		o := opts(t, map[string]string{"/home/u/.codex/config.toml": conf}, home)
		switch name {
		case "userprofile":
			o = opts(t, map[string]string{"/home/u/.codex/config.toml": conf}, map[string]string{"USERPROFILE": "/home/u"})
		case "prefix edits":
			// CODEX_HOME=/home/u/.codex codex, from a --cmd line.
			o = opts(t, map[string]string{"/home/u/.codex/config.toml": conf}, map[string]string{"HOME": "/elsewhere"})
			o.Getenv = ApplyEnv(o.Getenv, CommandEnv("HOME=/nowhere env -u HOME CODEX_HOME=/home/u/.codex codex"))
		}
		p := install(t, []string{"codex"}, o)
		if !p.Hooks || !strings.Contains(p.Argv[len(p.Argv)-1], `"--then","[\"mine\"]"`) {
			t.Errorf("%s: the user's notify is not chained: %+v", name, p)
		}
	}
}

// On Windows a hook that is a command line would be read by a shell these
// are not written for: only Codex, which is given an argv, gets hooks.
func TestInstallOnWindows(t *testing.T) {
	for tool, want := range map[string]bool{"claude": false, "agy": false, "codex": true} {
		o := opts(t, nil, map[string]string{"USERPROFILE": "/home/u"})
		o.GOOS = "windows"
		p := install(t, []string{tool}, o)
		if p.Hooks != want || (!want && (p.Why == "" || !reflect.DeepEqual(p.Argv, []string{tool}))) {
			t.Errorf("%s on Windows: plan = %+v", tool, p)
		}
	}
}

func TestInstallAgy(t *testing.T) {
	p := install(t, []string{"agy", "--model", "x"}, opts(t, nil, map[string]string{"HOME": "/home/u"}))
	if !p.Hooks || !p.Starts || len(p.Argv) != 5 || p.Argv[1] != "--settings" {
		t.Fatalf("plan = %+v", p)
	}
	var doc map[string]map[string]any
	if err := json.Unmarshal([]byte(p.Argv[2]), &doc); err != nil {
		t.Fatal(err)
	}
	if got := doc["statusLine"]["command"]; got != `'/opt/pair mux/pairmux' hook agy statusline --dir /state/term` || doc["statusLine"]["stack_with_default"] != true {
		t.Errorf("statusLine = %v", doc["statusLine"])
	}
	// The caller's other settings travel with ours.
	p = install(t, []string{"agy", "--settings", `{"model":"m"}`}, opts(t, nil, nil))
	if !p.Hooks || !strings.Contains(p.Argv[2], `"model":"m"`) || !strings.Contains(p.Argv[2], "statusLine") {
		t.Errorf("merged plan = %+v", p)
	}
	// A status line of the caller's or the user's own is the one signal agy
	// gives, and stays theirs.
	p = install(t, []string{"agy", "--settings", `{"statusLine":{"command":"mine"}}`}, opts(t, nil, nil))
	if p.Hooks {
		t.Errorf("a run with its own status line got hooks: %+v", p)
	}
	const settings = "/home/u/.gemini/antigravity-cli/settings.json"
	for name, body := range map[string]string{
		"their own status line":  `{"statusLine":{"command":"mine"}}`,
		"behind a bom":           "\xef\xbb\xbf" + `{"statusLine":{"command":"mine"}}`,
		"not readable":           unreadable,
		"not JSON pairmux reads": "{ // comments\n \"statusLine\": {\"command\": \"mine\"} }",
	} {
		p = install(t, []string{"agy"}, opts(t, map[string]string{settings: body}, map[string]string{"HOME": "/home/u"}))
		if p.Hooks || p.Why == "" {
			t.Errorf("%s: a user's settings may hold a status line, and got hooks: %+v", name, p)
		}
	}
	p = install(t, []string{"agy"}, opts(t, map[string]string{settings: `{"theme":"dark"}`}, map[string]string{"HOME": "/home/u"}))
	if !p.Hooks {
		t.Errorf("settings without a status line: %+v", p)
	}
}

func TestBareAgySettings(t *testing.T) {
	o := opts(t, nil, nil)
	o.Bare = true
	o.ReadFile = func(path string) ([]byte, error) {
		t.Fatalf("read a bare host's settings: %s", path)
		return nil, os.ErrNotExist
	}
	for _, argv := range [][]string{
		{"agy", "--settings", "host.json", "--model", "m"},
		{"agy", `--settings={"model":"m"}`},
	} {
		p := install(t, argv, o)
		if p.Hooks || p.Starts || len(p.Files) != 0 || !reflect.DeepEqual(p.Argv, argv) ||
			!strings.Contains(p.Why, "--bare") || !strings.Contains(p.Why, "--settings") {
			t.Errorf("%q: plan = %+v", argv, p)
		}
	}
}

func TestTopLevelStringArray(t *testing.T) {
	for _, tc := range []struct {
		name, src string
		want      []string
		found     bool
		err       bool
	}{
		{"absent", "model = \"x\"\n", nil, false, false},
		{"simple", `notify = ["a", "b c"]`, []string{"a", "b c"}, true, false},
		{"literal and escapes", `notify = ['C:\x', "q\"\\\u00e9\n"]`, []string{`C:\x`, "q\"\\é\n"}, true, false},
		{"multi-line with comments", "# c\nnotify = [ # why\n  \"a\", # one\n  \"b\",\n]\n", []string{"a", "b"}, true, false},
		{"empty", "notify = []", nil, true, false},
		{"after other values", "a = [1, [2, 3], {x = \"]\"}]\ns = \"\"\"\nnotify = [\"no\"]\n\"\"\"\nt = '''x'''\nb = true # c\nnotify = [\"yes\"]\n", []string{"yes"}, true, false},
		{"only in a table", "[profiles.x]\nnotify = [\"p\"]\n", nil, false, false},
		{"a quoted key is the same key", "\"notify\" = [\"q\"]\n", []string{"q"}, true, false},
		{"a literal key is the same key", "'notify' = [\"q\"]\n", []string{"q"}, true, false},
		{"a quoted key that is another", "\"notify \" = [\"q\"]\n\"no\\u0074ify\" = [\"q\"]\n", nil, false, false},
		{"behind a byte-order mark", "\xef\xbb\xbfnotify = [\"q\"]\n", []string{"q"}, true, false},
		{"dotted key is another key", "notify.x = [\"q\"]\n", nil, false, false},
		{"not an array", "notify = \"a\"", nil, true, true},
		{"array of numbers", "notify = [1]", nil, true, true},
		{"unterminated", "notify = [\"a\"", nil, true, true},
		{"broken before it", "x = \"unterminated\nnotify = [\"a\"]", nil, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, found, err := topLevelStringArray([]byte(tc.src), "notify")
			if (err != nil) != tc.err || found != tc.found || (err == nil && !reflect.DeepEqual(got, tc.want)) {
				t.Errorf("= %q, %v, %v; want %q, %v, err %v", got, found, err, tc.want, tc.found, tc.err)
			}
		})
	}
}

func TestTomlStringArrayRoundTrips(t *testing.T) {
	words := []string{`C:\Program Files\pairmux.exe`, "a\"b", "<tab>\t&", "中文", ""}
	got, found, err := topLevelStringArray([]byte("k="+tomlStringArray(words)), "k")
	if err != nil || !found || !reflect.DeepEqual(got, words) {
		t.Errorf("round trip = %q, %v, %v", got, found, err)
	}
}

func TestReadClaude(t *testing.T) {
	for _, tc := range []struct {
		event, payload string
		want           Signal
	}{
		{"UserPromptSubmit", `{"hook_event_name":"UserPromptSubmit","prompt":"hi"}`, Signal{Kind: TurnStart}},
		{"Stop", `{"hook_event_name":"Stop","last_assistant_message":"DONE","stop_hook_active":false}`, Signal{Kind: TurnEnd, Message: "DONE"}},
		{"Stop", ``, Signal{Kind: TurnEnd}},
		{"StopFailure", `{"error":"rate limited"}`, Signal{Kind: TurnEnd, Reason: "error", Message: "rate limited"}},
		{"Notification", `{"notification_type":"permission_prompt","message":"Claude needs your permission"}`, Signal{Kind: TurnBlocked, Message: "Claude needs your permission", Echo: true}},
		{"Notification", `{"notification_type":"idle_prompt","message":"Claude is waiting for your input"}`, Signal{}},
		{"PermissionRequest", `{"tool_name":"Bash","tool_input":{"command":"touch x","description":"Create x"}}`, Signal{Kind: TurnBlocked, Message: "Bash: touch x"}},
		{"PermissionRequest", `{"tool_name":"Write","tool_input":{"file_path":"/tmp/a.txt","content":"secret"}}`, Signal{Kind: TurnBlocked, Message: "Write: /tmp/a.txt"}},
		{"PermissionRequest", `{"tool_name":"mcp__x__y","tool_input":{}}`, Signal{Kind: TurnBlocked, Message: "mcp__x__y"}},
		{"PermissionRequest", `{}`, Signal{Kind: TurnBlocked, Message: "Claude Code asks for permission"}},
		{"Notification", `{"message":"Claude needs your permission to use Bash"}`, Signal{Kind: TurnBlocked, Message: "Claude needs your permission to use Bash", Echo: true}},
		{"PostToolUse", `{"tool_name":"Bash"}`, Signal{Kind: TurnStart, Reason: Resumed}},
		{"SubagentStop", `{}`, Signal{}},
		// The payload names the event when the two disagree.
		{"Stop", `{"hook_event_name":"UserPromptSubmit"}`, Signal{Kind: TurnStart}},
	} {
		if got := ReadClaude(tc.event, []byte(tc.payload)); got != tc.want {
			t.Errorf("ReadClaude(%s, %s) = %+v, want %+v", tc.event, tc.payload, got, tc.want)
		}
	}
}

func TestReadCodexNotify(t *testing.T) {
	real := `{"type":"agent-turn-complete","thread-id":"t1","turn-id":"u7","cwd":"/w","input-messages":["do it"],"last-assistant-message":"DONE: did it"}`
	if got, want := ReadCodexNotify([]byte(real)), (Signal{Kind: TurnEnd, Message: "DONE: did it", Turn: "u7"}); got != want {
		t.Errorf("a turn = %+v", got)
	}
	// The thread-title turn is not the agent's, whenever it arrives.
	title := `{"type":"agent-turn-complete","thread-id":"t2","turn-id":"u1","input-messages":["Generate a concise title"],"last-assistant-message":"{\"title\":\"Do it\"}"}`
	if got := ReadCodexNotify([]byte(title)); got.Kind != None {
		t.Errorf("the title turn = %+v", got)
	}
	// A real answer that happens to be JSON is still an answer.
	js := `{"type":"agent-turn-complete","turn-id":"u2","last-assistant-message":"{\"title\":\"x\",\"ok\":true}"}`
	if got := ReadCodexNotify([]byte(js)); got.Kind != TurnEnd {
		t.Errorf("a JSON answer = %+v", got)
	}
	for _, other := range []string{``, `not json`, `{"type":"approval-requested"}`} {
		if got := ReadCodexNotify([]byte(other)); got.Kind != None {
			t.Errorf("ReadCodexNotify(%q) = %+v", other, got)
		}
	}
}

func TestAgyStatus(t *testing.T) {
	for payload, want := range map[string]string{
		`{"agent_state":"idle"}`:                                     AgyIdle,
		`{"agent_state":"working"}`:                                  AgyWorking,
		`{"agent_state":"tool_use"}`:                                 AgyWorking,
		`{"agent_state":"authenticating"}`:                           "",
		`{"agent_state":"working","tool_confirmation_pending":true}`: AgyBlocked,
		`{}`:   "",
		`junk`: "",
	} {
		if got := ReadAgyStatus([]byte(payload)).State; got != want {
			t.Errorf("ReadAgyStatus(%s) = %q, want %q", payload, got, want)
		}
	}
	for _, tc := range []struct {
		prev, cur string
		want      Kind
	}{
		{"", AgyIdle, None}, {AgyIdle, AgyIdle, None}, {AgyIdle, AgyWorking, TurnStart},
		{AgyWorking, AgyIdle, TurnEnd}, {AgyWorking, AgyBlocked, TurnBlocked},
		{AgyBlocked, AgyWorking, TurnStart}, {AgyBlocked, AgyIdle, TurnEnd},
		{"", AgyWorking, TurnStart}, {AgyWorking, "", None},
	} {
		if got := AgyTransition(tc.prev, tc.cur); got != tc.want {
			t.Errorf("AgyTransition(%q, %q) = %v, want %v", tc.prev, tc.cur, got, tc.want)
		}
	}
}

func TestAgyFinalMessage(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "transcript.jsonl")
	first := `{"type":"USER_INPUT","source":"USER_EXPLICIT","content":"one"}` + "\n" +
		`{"type":"PLANNER_RESPONSE","source":"MODEL","content":"first answer"}` + "\n"
	second := `{"type":"USER_INPUT","source":"USER_EXPLICIT","content":"two"}` + "\n" +
		`{"type":"PLANNER_RESPONSE","source":"MODEL","content":"thinking"}` + "\n" +
		`{"type":"TOOL","source":"MODEL","content":"ls"}` + "\n" +
		`{"type":"PLANNER_RESPONSE","source":"MODEL","content":"second answer"}` + "\n"
	if err := os.WriteFile(path, []byte(first+second), 0o600); err != nil {
		t.Fatal(err)
	}
	if msg, size := AgyFinalMessage(path, 0); msg != "second answer" || size != int64(len(first+second)) {
		t.Errorf("from the start: %q, %d", msg, size)
	}
	if msg, _ := AgyFinalMessage(path, int64(len(first))); msg != "second answer" {
		t.Errorf("from the second turn: %q", msg)
	}
	// Nothing written since the turn began is no message, not the last turn's.
	if msg, _ := AgyFinalMessage(path, int64(len(first+second))); msg != "" {
		t.Errorf("from the end: %q", msg)
	}
	if msg, size := AgyFinalMessage(filepath.Join(dir, "missing"), 0); msg != "" || size != 0 {
		t.Errorf("a missing transcript: %q, %d", msg, size)
	}
}

func TestAgyTranscript(t *testing.T) {
	home := t.TempDir()
	cli := filepath.Join(home, ".gemini", "antigravity-cli", "brain", "id", "transcript.jsonl")
	if err := os.MkdirAll(filepath.Dir(cli), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cli, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	named := filepath.Join(home, ".gemini", "antigravity", "brain", "id", "transcript.jsonl")
	if got := AgyTranscript(named); got != cli {
		t.Errorf("AgyTranscript(%q) = %q, want the CLI's %q", named, got, cli)
	}
	if got := AgyTranscript(cli); got != cli {
		t.Errorf("an existing path changed: %q", got)
	}
	gone := filepath.Join(home, "nowhere", "t.jsonl")
	if got := AgyTranscript(gone); got != gone {
		t.Errorf("a path with no alternative changed: %q", got)
	}
	if _, err := os.Stat(named); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the test's premise is wrong: %v", err)
	}
}

// agy cuts the middle out of a long message in its transcript and keeps the
// whole of it in transcript_full.jsonl: the full text is what a turn reports.
func TestAgyFinalMessageUntruncated(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "transcript.jsonl")
	short := `{"step_index":1,"type":"PLANNER_RESPONSE","source":"MODEL","content":"short answer"}`
	cut := `{"step_index":7,"type":"PLANNER_RESPONSE","source":"MODEL","content":"head\n<truncated 6470 bytes>\ntail","truncated_fields":["content","thinking"]}`
	if err := os.WriteFile(path, []byte(short+"\n"+cut+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// With no full transcript beside it, the cut text is still an answer.
	if msg, _ := AgyFinalMessage(path, 0); !strings.Contains(msg, "<truncated 6470 bytes>") {
		t.Errorf("without the full transcript: %q", msg)
	}
	full := `{"step_index":1,"type":"PLANNER_RESPONSE","source":"MODEL","content":"short answer"}` + "\n" +
		`{"step_index":7,"type":"TOOL_CALL","source":"MODEL","content":"not the reply"}` + "\n" +
		`{"step_index":7,"type":"PLANNER_RESPONSE","source":"MODEL","content":"head\nthe whole middle\ntail"}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "transcript_full.jsonl"), []byte(full), 0o600); err != nil {
		t.Fatal(err)
	}
	if msg, _ := AgyFinalMessage(path, 0); msg != "head\nthe whole middle\ntail" {
		t.Errorf("with the full transcript: %q", msg)
	}
	// A message that was not cut is read from the transcript itself.
	if msg, _ := AgyFinalMessage(path, 0); strings.Contains(msg, "short") {
		t.Errorf("an earlier step answered: %q", msg)
	}
	// A full transcript that lacks the step leaves the cut text.
	if err := os.WriteFile(filepath.Join(dir, "transcript_full.jsonl"), []byte(short+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if msg, _ := AgyFinalMessage(path, 0); !strings.Contains(msg, "<truncated 6470 bytes>") {
		t.Errorf("a full transcript without the step: %q", msg)
	}
}

func TestCommandArgv(t *testing.T) {
	for _, tc := range []struct {
		line, prefix string
		argv         []string
	}{
		{"claude", "", []string{"claude"}},
		{"  codex --model gpt-x  ", "  ", []string{"codex", "--model", "gpt-x"}},
		{`claude --append-system-prompt 'it'\''s "fine"' -p "a \"b\" c"`, "", []string{"claude", "--append-system-prompt", `it's "fine"`, "-p", `a "b" c`}},
		{"env -u ANTHROPIC_BASE_URL -u ANTHROPIC_MODEL claude --model x", "env -u ANTHROPIC_BASE_URL -u ANTHROPIC_MODEL ", []string{"claude", "--model", "x"}},
		{"FOO=1 BAR='two words' exec /usr/bin/env BAZ=3 agy --flag", "FOO=1 BAR='two words' exec /usr/bin/env BAZ=3 ", []string{"agy", "--flag"}},
		{`alc\ x claude`, "", []string{"alc x", "claude"}},
		{"alc -p work claude --model x", "", []string{"alc", "-p", "work", "claude", "--model", "x"}},
	} {
		prefix, argv, ok := CommandArgv(tc.line)
		if !ok || prefix != tc.prefix || !reflect.DeepEqual(argv, tc.argv) {
			t.Errorf("CommandArgv(%q) = %q, %q, %v\nwant %q, %q", tc.line, prefix, argv, ok, tc.prefix, tc.argv)
		}
	}
	// Anything a shell would expand, substitute, redirect or chain is not
	// read at all: it runs as written.
	for _, line := range []string{
		"", "   ", "cd x && claude", "claude; echo done", "claude | tee log", "claude > out", "claude &",
		"claude --model $MODEL", `claude "--model=$MODEL"`, "claude `which x`", "claude $(cat f)", "claude *.md",
		"claude ~/x", "claude 'unterminated", `claude "unterminated`, "claude \\\n--x", "claude # comment", "(claude)",
		"env -i claude", "env --chdir=/x claude", "FOO=1", "env", "exec", "claude {a,b}", "! claude", "claude [ab]", "claude a?",
		"claude\ncodex",
	} {
		if prefix, argv, ok := CommandArgv(line); ok {
			t.Errorf("CommandArgv(%q) read a command it must leave alone: %q %q", line, prefix, argv)
		}
	}
	// A quoted NAME=value is no assignment to sh: it names the program, and
	// what follows are its arguments, the agent's name among them.
	for line, program := range map[string]string{
		`'FOO=bar' claude`: "FOO=bar", `FOO''=bar claude`: "FOO=bar", `"A"=1 codex`: "A=1", `\A=1 agy`: "A=1",
	} {
		if _, argv, ok := CommandArgv(line); !ok || argv[0] != program {
			t.Errorf("CommandArgv(%q) = %q, %v: the program is %q", line, argv, ok, program)
		}
	}
	if _, argv, ok := CommandArgv(`FOO='b a r' 'exec' claude -x`); !ok || !reflect.DeepEqual(argv, []string{"claude", "-x"}) {
		t.Errorf("a quoted value, a quoted exec: %q %v", argv, ok)
	}
	// What the prefix does to the environment, in order.
	edits := CommandEnv(`HOME=/a X="1 2" exec env -u HOME CODEX_HOME=/c -u X codex --yolo`)
	want := []EnvEdit{{Name: "HOME", Value: "/a"}, {Name: "X", Value: "1 2"}, {Name: "HOME", Unset: true}, {Name: "CODEX_HOME", Value: "/c"}, {Name: "X", Unset: true}}
	if !reflect.DeepEqual(edits, want) {
		t.Errorf("CommandEnv = %+v", edits)
	}
	getenv := ApplyEnv(func(k string) string { return "base-" + k }, edits)
	if getenv("HOME") != "" || getenv("CODEX_HOME") != "/c" || getenv("X") != "" || getenv("PATH") != "base-PATH" {
		t.Errorf("ApplyEnv: HOME=%q CODEX_HOME=%q X=%q PATH=%q", getenv("HOME"), getenv("CODEX_HOME"), getenv("X"), getenv("PATH"))
	}
	if CommandEnv("claude | tee x") != nil || CommandEnv("claude") != nil {
		t.Error("CommandEnv found edits where there are none to read")
	}
	if got := Rejoin("env -u X ", []string{"claude", "--settings", "/tmp/a b/hooks.json", "it's"}); got != `env -u X claude --settings '/tmp/a b/hooks.json' 'it'\''s'` {
		t.Errorf("Rejoin = %s", got)
	}
}

// A rewritten command line reads back, by a real shell, as the argv planned.
func TestRejoinRoundTrip(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("/bin/sh")
	}
	argv := []string{"printf", "%s\\n", "-c", `notify=["/opt/pair mux/pairmux","hook","codex","notify","--then","[\"/x y\",\"it's\"]"]`, "--settings", `{"statusLine":{"command":"'/a b' hook agy statusline"}}`, "", "tab\there", "$HOME `x` \\ !"}
	out, err := exec.Command("/bin/sh", "-c", Rejoin("A=1 ", argv)).Output()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(out), strings.Join(argv[2:], "\n")+"\n"; got != want {
		t.Errorf("sh read back:\n%q\nwant\n%q", got, want)
	}
}
