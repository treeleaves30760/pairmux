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
	return Options{
		Exe: "/opt/pair mux/pairmux", Dir: "/state/term", Cwd: "/work",
		Getenv: func(k string) string { return env[k] },
		ReadFile: func(p string) ([]byte, error) {
			if s, ok := files[p]; ok {
				return []byte(s), nil
			}
			return nil, os.ErrNotExist
		},
	}
}

func install(t *testing.T, argv []string, o Options) Plan {
	t.Helper()
	l, ok := Detect(argv)
	if !ok {
		t.Fatalf("Detect(%q) found nothing", argv)
	}
	return Install(argv, l, o)
}

// claudeHooks returns the commands a Claude settings document registers for
// an event.
func claudeHooks(t *testing.T, body []byte, event string) []string {
	t.Helper()
	var doc struct {
		Hooks map[string][]struct {
			Hooks []struct{ Type, Command string }
		}
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		t.Fatalf("settings file is not JSON: %v\n%s", err, body)
	}
	var out []string
	for _, g := range doc.Hooks[event] {
		for _, h := range g.Hooks {
			out = append(out, h.Command)
		}
	}
	return out
}

func TestInstallClaude(t *testing.T) {
	file := filepath.Join("/state/term", ClaudeSettingsFile)
	p := install(t, []string{"claude", "--model", "opus"}, opts(t, nil, nil))
	if !p.Hooks || !reflect.DeepEqual(p.Argv, []string{"claude", "--settings", file, "--model", "opus"}) {
		t.Fatalf("plan = %+v", p)
	}
	body := p.Files[file]
	if got := claudeHooks(t, body, "Stop"); !reflect.DeepEqual(got, []string{`'/opt/pair mux/pairmux' hook claude Stop --dir /state/term`}) {
		t.Errorf("Stop hooks = %q", got)
	}
	for _, ev := range []string{"UserPromptSubmit", "StopFailure", "Notification"} {
		if len(claudeHooks(t, body, ev)) != 1 {
			t.Errorf("no %s hook in %s", ev, body)
		}
	}
	// The resume hooks cost nothing while the agent is not blocked.
	if got := claudeHooks(t, body, "PostToolUse"); len(got) != 1 || !strings.HasPrefix(got[0], `[ ! -e /state/term/agent.blocked ] || `) {
		t.Errorf("PostToolUse hooks = %q", got)
	}
}

func TestInstallClaudeMergesTheCallersSettings(t *testing.T) {
	file := filepath.Join("/state/term", ClaudeSettingsFile)
	theirs := `{"model":"haiku","hooks":{"Stop":[{"hooks":[{"type":"command","command":"mine"}]}]}}`
	for name, argv := range map[string][]string{
		"inline":   {"claude", "-c", "--settings", theirs, "x"},
		"file":     {"claude", "-c", "--settings", "mine.json", "x"},
		"equals":   {"claude", "-c", "--settings=mine.json", "x"},
		"absolute": {"claude", "-c", "--settings", "/etc/mine.json", "x"},
	} {
		t.Run(name, func(t *testing.T) {
			p := install(t, argv, opts(t, map[string]string{"/work/mine.json": "\xef\xbb\xbf" + theirs, "/etc/mine.json": theirs}, nil))
			if !p.Hooks || !reflect.DeepEqual(p.Argv, []string{"claude", "-c", "--settings", file, "x"}) {
				t.Fatalf("plan = %+v", p)
			}
			body := p.Files[file]
			if got := claudeHooks(t, body, "Stop"); len(got) != 2 || got[0] != "mine" {
				t.Errorf("Stop hooks = %q, want theirs first then ours", got)
			}
			if !strings.Contains(string(body), `"model": "haiku"`) {
				t.Errorf("their other settings were lost: %s", body)
			}
		})
	}
}

func TestInstallClaudeLeavesUnreadableSettingsAlone(t *testing.T) {
	for _, value := range []string{"{not json", "missing.json", "[1]", `{"hooks":[]}`, `{"hooks":{"Stop":{}}}`} {
		argv := []string{"claude", "--settings", value}
		p := install(t, argv, opts(t, nil, nil))
		if p.Hooks || p.Why == "" || !reflect.DeepEqual(p.Argv, argv) || len(p.Files) != 0 {
			t.Errorf("--settings %q: plan = %+v", value, p)
		}
	}
}

func TestInstallThroughAlc(t *testing.T) {
	file := filepath.Join("/state/term", ClaudeSettingsFile)
	p := install(t, []string{"alc", "--no-share", "claude", "--", "--resume"}, opts(t, nil, nil))
	if want := []string{"alc", "--no-share", "claude", "--", "--settings", file, "--resume"}; !reflect.DeepEqual(p.Argv, want) {
		t.Errorf("with a separator: %q", p.Argv)
	}
	p = install(t, []string{"alc", "claude", "--model", "x"}, opts(t, nil, nil))
	if want := []string{"alc", "claude", "--model", "x", "--", "--settings", file}; !reflect.DeepEqual(p.Argv, want) {
		t.Errorf("without one: %q", p.Argv)
	}
	p = install(t, []string{"alc", "agy"}, opts(t, nil, nil))
	if p.Hooks || p.Why == "" {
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
	p := install(t, []string{"codex"}, opts(t, map[string]string{"/home/u/.codex/config.toml": "notify = \"a string\"\n"}, map[string]string{"HOME": "/home/u"}))
	if p.Hooks || p.Why == "" {
		t.Errorf("unreadable notify: plan = %+v", p)
	}
}

func TestInstallAgy(t *testing.T) {
	p := install(t, []string{"agy", "--model", "x"}, opts(t, nil, map[string]string{"HOME": "/home/u"}))
	if !p.Hooks || len(p.Argv) != 5 || p.Argv[1] != "--settings" {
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
	user := map[string]string{"/home/u/.gemini/antigravity-cli/settings.json": `{"statusLine":{"command":"mine"}}`}
	p = install(t, []string{"agy"}, opts(t, user, map[string]string{"HOME": "/home/u"}))
	if p.Hooks || p.Why == "" {
		t.Errorf("a user with their own status line got hooks: %+v", p)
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
		{"quoted key is another key", "\"notify\" = [\"q\"]\n", nil, false, false},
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
		{"Notification", `{"notification_type":"permission_prompt","message":"Claude needs your permission"}`, Signal{Kind: TurnBlocked, Message: "Claude needs your permission"}},
		{"Notification", `{"notification_type":"idle_prompt","message":"Claude is waiting for your input"}`, Signal{}},
		{"Notification", `{"message":"Claude needs your permission to use Bash"}`, Signal{Kind: TurnBlocked, Message: "Claude needs your permission to use Bash"}},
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
