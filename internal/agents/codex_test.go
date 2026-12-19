package agents

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestCodexHookHash(t *testing.T) {
	for _, tc := range []struct {
		label, command string
		timeout        int
		want           string
	}{
		// These five groups ran without a review dialog on Codex 0.177.3.
		{"user_prompt_submit", "/private/tmp/claude-501/pmx/cxh/hooklog.sh user_prompt_submit", 5,
			"sha256:07474cf54899790b7bb45b0bfd961788c8b95cdd0357cc6fb9bd997845d7a16d"},
		{"permission_request", "/private/tmp/claude-501/pmx/cxh/hooklog.sh permission_request", 5,
			"sha256:740abe14e8990ac3e98ea2356d7acc7149fc3467c995095f5b1da84c5bf2c32a"},
		{"post_tool_use", "/private/tmp/claude-501/pmx/cxh/hooklog.sh post_tool_use", 5,
			"sha256:68d70865147d7a917fb4ba2769ea696eab98d2ee2db1a148546e7d4ff6a5dfdf"},
		{"stop", "/private/tmp/claude-501/pmx/cxh/hooklog.sh stop", 5,
			"sha256:6455bb784ae873fe3f5175182c5d10c6a75566630ea5fd356dcdf0115709360c"},
		{"interrupt", "/private/tmp/claude-501/pmx/cxh/hooklog.sh interrupt", 2,
			"sha256:5f677cbbd83ab9a300fe010843e389acaca4b21263a97054050a94fb7667601e"},
		// Shell punctuation and non-ASCII text stay literal in the hash.
		{"stop", `<測試> & "quoted"`, 10,
			"sha256:b57e96443bae67b61ed0cba7073470397737a546efd6696ac97e3ab080f513eb"},
	} {
		if got := codexHookHash(tc.label, tc.command, tc.timeout); got != tc.want {
			t.Errorf("%s %q: got %s, want %s", tc.label, tc.command, got, tc.want)
		}
	}
}

func TestInstallCodexNativeHooks(t *testing.T) {
	o := opts(t, map[string]string{"/conf/config.toml": `notify=["mine"]`}, map[string]string{"CODEX_HOME": "/conf"})
	o.Dir = "/state/<專案>&"
	const program = "/opt/bin/codex"
	o.Version = func(got string) string {
		if got != program {
			t.Fatalf("version probe ran on %q", got)
		}
		return "codex-cli 0.177.3\n"
	}
	args := []string{"-c", `model="m"`, "--", "-c", "hooks.Stop=[]"}
	p := install(t, append([]string{program}, args...), o)
	want := []string{program, "-c", noUpdateCheck, "-c",
		`notify=["/opt/pair mux/pairmux","hook","codex","notify","--dir","/state/<專案>&","--then","[\"mine\"]"]`}
	var state []string
	for _, hook := range []struct {
		name, label string
		timeout     int
	}{
		{"UserPromptSubmit", "user_prompt_submit", 10},
		{"PermissionRequest", "permission_request", 10},
		{"PostToolUse", "post_tool_use", 10},
		{"Stop", "stop", 10},
		{"Interrupt", "interrupt", 3},
	} {
		command := `'/opt/pair mux/pairmux' hook codex ` + hook.label + ` --dir '/state/<專案>&'`
		if hook.name == "PostToolUse" {
			command = `[ ! -e '/state/<專案>&/agent.blocked' ] || ` + command
		}
		want = append(want, "-c", fmt.Sprintf(`hooks.%s=[{hooks=[{type="command",command="%s",timeout=%d}]}]`,
			hook.name, command, hook.timeout))
		state = append(state, `"/<session-flags>/config.toml:`+hook.label+`:0:0"={trusted_hash="`+
			codexHookHash(hook.label, command, hook.timeout)+`"}`)
	}
	want = append(want, "-c", "hooks.state={"+strings.Join(state, ",")+"}")
	want = append(want, args...)
	if !p.Hooks || !p.Starts || len(p.Files) != 0 || !reflect.DeepEqual(p.Argv, want) {
		t.Fatalf("plan = %+v\nwant argv %q", p, want)
	}
}

func TestInstallCodexNotifyOnly(t *testing.T) {
	for _, tc := range []struct {
		name    string
		version string
		args    []string
	}{
		{"old", "codex-cli 0.176.0", nil},
		{"previous patch", "codex-cli 0.177.2", nil},
		{"failed", "", nil},
		{"garbage", "garbage", nil},
		{"other program", "other 1.0.0", nil},
		{"prerelease", "codex-cli 0.178.0-alpha", nil},
		{"incomplete", "codex-cli 1.0", nil},
		{"extra text", "codex-cli 1.0.0\nother", nil},
		{"windows", "", nil},
		{"opt out", "", nil},
		{"alc", "", nil},
		{"short", "", []string{"-c", "hooks.Stop=[]", "-c", "model='m'"}},
		{"long", "", []string{"--config", " hooks.state = {}"}},
		{"equals", "", []string{"--config=hooks.UserPromptSubmit=[]"}},
		{"joined", "", []string{"-chooks.Stop=[]"}},
		{"short equals", "", []string{"-c=hooks.Stop=[]"}},
		{"whole table", "", []string{"-c", "hooks={}"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := map[string]string{}
			o := opts(t, nil, env)
			prefix := []string{"codex"}
			skip := true
			switch tc.name {
			case "windows":
				o.GOOS = "windows"
			case "opt out":
				env["PAIRMUX_CODEX_HOOKS"] = "notify"
			case "alc":
				prefix = []string{"alc", "codex", "--"}
			default:
				skip = tc.args != nil
			}
			o.Version = func(program string) string {
				if skip {
					t.Fatalf("unexpected version probe of %q", program)
				}
				return tc.version
			}
			args := append(tc.args, "--yolo")
			p := install(t, append(prefix, args...), o)
			want := append(prefix, "-c", noUpdateCheck, "-c", `notify=["/opt/pair mux/pairmux","hook","codex","notify","--dir","/state/term"]`)
			want = append(want, args...)
			if !p.Hooks || p.Starts || len(p.Files) != 0 || !reflect.DeepEqual(p.Argv, want) {
				t.Errorf("plan = %+v\nwant argv %q", p, want)
			}
		})
	}
}

func TestCodexNewerReleases(t *testing.T) {
	for _, version := range []string{"codex-cli 0.177.10", "codex-cli 0.178.0", "codex-cli 1.0.0"} {
		if !codexHasHooks(version) {
			t.Errorf("hooks skipped for %q", version)
		}
	}
}

func TestCodexHookEscapes(t *testing.T) {
	for _, ch := range []string{"\n", "\x01", "\t", "\x7f", "\u0080", "\u2028", "\u2029", "\xff"} {
		o := opts(t, nil, nil)
		o.Version = func(string) string { return "codex-cli 0.177.3" }
		o.Dir += ch
		p := install(t, []string{"codex"}, o)
		if !p.Hooks || p.Starts || len(p.Argv) != 5 || !strings.HasPrefix(p.Argv[4], "notify=") {
			t.Errorf("directory containing %q: plan = %+v", ch, p)
		}
	}
}

func TestReadCodex(t *testing.T) {
	for _, tc := range []struct {
		event, payload string
		want           Signal
	}{
		{"user_prompt_submit", `{"turn_id":"a","prompt":"hi"}`, Signal{Kind: TurnStart, Turn: "a"}},
		{"permission_request", `{"turn_id":"a","tool_name":"Bash","tool_input":{"command":"touch /private/var/x","description":"Allow the write?"}}`,
			Signal{Kind: TurnBlocked, Turn: "a", Message: "Allow the write?"}},
		{"permission_request", `{"turn_id":"b","tool_input":{"description":"","command":"touch /private/var/x"}}`,
			Signal{Kind: TurnBlocked, Turn: "b", Message: "touch /private/var/x"}},
		{"permission_request", `{"turn_id":"c"}`, Signal{Kind: TurnBlocked, Turn: "c"}},
		{"post_tool_use", `{"turn_id":"a","tool_name":"Bash","tool_response":"ok"}`, Signal{Kind: TurnStart, Turn: "a", Reason: Resumed}},
		{"stop", `{"turn_id":"a","stop_hook_active":false,"last_assistant_message":"DONE"}`, Signal{Kind: TurnEnd, Turn: "a", Message: "DONE"}},
		{"stop", `{"turn_id":"b","last_assistant_message":"{\"title\":\"name\"}"}`, Signal{}},
		{"interrupt", `{"turn_id":"c"}`, Signal{Kind: TurnEnd, Turn: "c", Reason: "interrupted"}},
		{"stop", "not json", Signal{}},
		{"unknown", `{"turn_id":"a"}`, Signal{}},
	} {
		if got := ReadCodex(tc.event, []byte(tc.payload)); got != tc.want {
			t.Errorf("ReadCodex(%s, %s) = %+v, want %+v", tc.event, tc.payload, got, tc.want)
		}
	}
}
