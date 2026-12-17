package push

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
)

// captured is one request a test server received.
type captured struct {
	method, path, rawQuery, contentType string
	header                              http.Header
	body                                []byte
}

func captureServer(t *testing.T, status int) (*httptest.Server, <-chan captured) {
	t.Helper()
	ch := make(chan captured, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		ch <- captured{r.Method, r.URL.Path, r.URL.RawQuery, r.Header.Get("Content-Type"), r.Header.Clone(), body}
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	return srv, ch
}

func mustTarget(t *testing.T, spec string) Target {
	t.Helper()
	tg, err := ParseTarget(spec)
	if err != nil {
		t.Fatalf("ParseTarget(%q): %v", spec, err)
	}
	return tg
}

func sampleMessage() Message {
	return NewMessage("devbox", []Summoned{{Path: "worker/tests", Cwd: "/home/me/src/shop-api", Attach: "pairmux attach worker/tests"}})
}

func TestNewMessage(t *testing.T) {
	m := sampleMessage()
	if m.Title != "pairmux: worker/tests (shop-api) needs you" {
		t.Fatalf("Title = %q", m.Title)
	}
	if m.Body != "Terminal worker/tests (shop-api) on devbox needs you.\nAttach: pairmux attach worker/tests" {
		t.Fatalf("Body = %q", m.Body)
	}
	// Several terminals: each line names its own project; one with none
	// recorded simply has no project.
	two := NewMessage("h\x1b]0;x\x07ost", []Summoned{
		{Path: "a", Cwd: "/src/alpha", Attach: "pairmux attach a"},
		{Path: "b", Attach: "pairmux attach b"},
	})
	if two.Title != "pairmux: a (alpha), b need you" ||
		two.Body != "Terminals on h]0;xost need you.\na (alpha): pairmux attach a\nb: pairmux attach b" {
		t.Fatalf("two = %q / %q", two.Title, two.Body)
	}
	if !reflect.DeepEqual(two.Projects, []string{"alpha", ""}) {
		t.Fatalf("Projects = %q", two.Projects)
	}
}

func TestProjectName(t *testing.T) {
	long := strings.Repeat("é", 70)
	tests := []struct{ cwd, want string }{
		{"", ""},
		{"/", ""},
		{"/home/me/src/shop-api", "shop-api"},
		{"/home/me/src/shop-api/", "shop-api"},
		{`C:\Users\me\src\web app`, "web app"},
		{`C:\`, ""},
		{"/src/evil\x1b]0;pwn\x07\nname", "evil]0;pwnname"},
		{"/src/" + long, strings.Repeat("é", 64)},
	}
	for _, tt := range tests {
		if got := ProjectName(tt.cwd); got != tt.want {
			t.Fatalf("ProjectName(%q) = %q, want %q", tt.cwd, got, tt.want)
		}
	}
}

func TestHeaderValue(t *testing.T) {
	if got := headerValue("pairmux: a (shop) needs you"); got != "pairmux: a (shop) needs you" {
		t.Fatalf("ascii = %q", got)
	}
	got := headerValue("pairmux: a (商店\n) needs you")
	if !strings.HasPrefix(got, "=?utf-8?b?") || strings.ContainsAny(got, "\r\n") {
		t.Fatalf("non-ascii = %q", got)
	}
}

func decodeJSON(t *testing.T, b []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("body is not JSON: %v: %s", err, b)
	}
	return m
}

// TestPayloadShapes pins the exact request each service receives.
func TestPayloadShapes(t *testing.T) {
	msg := sampleMessage()
	text := msg.Title + "\n" + msg.Body
	tests := []struct {
		name     string
		spec     func(base string) string
		path     string
		query    string
		wantJSON map[string]any
		check    func(t *testing.T, c captured)
	}{
		{
			name: "ntfy",
			spec: func(b string) string { return "ntfy+" + b + "/my-topic" },
			path: "/my-topic",
			check: func(t *testing.T, c captured) {
				if string(c.body) != msg.Body {
					t.Fatalf("ntfy body = %q", c.body)
				}
				if c.contentType != "text/plain; charset=utf-8" || c.header.Get("Title") != msg.Title ||
					c.header.Get("Priority") != "high" || c.header.Get("Tags") != "computer" {
					t.Fatalf("ntfy headers = %v", c.header)
				}
			},
		},
		{
			name:     "slack",
			spec:     func(b string) string { return "slack+" + b + "/services/T0/B0/X" },
			path:     "/services/T0/B0/X",
			wantJSON: map[string]any{"text": text},
		},
		{
			name:     "discord",
			spec:     func(b string) string { return "discord+" + b + "/api/webhooks/1/tok" },
			path:     "/api/webhooks/1/tok",
			wantJSON: map[string]any{"content": text},
		},
		{
			name:     "telegram",
			spec:     func(b string) string { return "telegram+" + b + "/bot123:ABC?chat_id=42&message_thread_id=7" },
			path:     "/bot123:ABC/sendMessage",
			wantJSON: map[string]any{"chat_id": "42", "message_thread_id": "7", "text": text},
		},
		{
			name:     "bark",
			spec:     func(b string) string { return "bark+" + b + "/devicekey" },
			path:     "/devicekey",
			wantJSON: map[string]any{"title": msg.Title, "body": msg.Body, "group": "pairmux"},
		},
		{
			name: "webhook",
			spec: func(b string) string { return b + "/hook?k=v" },
			path: "/hook", query: "k=v",
			wantJSON: map[string]any{
				"schema": SchemaID, "title": msg.Title, "message": msg.Body, "host": "devbox",
				"terminals": []any{"worker/tests"}, "projects": []any{"shop-api"}, "attach": []any{"pairmux attach worker/tests"},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, ch := captureServer(t, http.StatusOK)
			res := Send(context.Background(), []Target{mustTarget(t, tt.spec(srv.URL))}, msg, 2*time.Second)
			if len(res) != 1 || !res[0].OK {
				t.Fatalf("Send = %+v", res)
			}
			c := <-ch
			if c.method != http.MethodPost || c.path != tt.path || c.rawQuery != tt.query {
				t.Fatalf("request = %s %s?%s", c.method, c.path, c.rawQuery)
			}
			if c.header.Get("User-Agent") != "pairmux" {
				t.Fatalf("User-Agent = %q", c.header.Get("User-Agent"))
			}
			if tt.wantJSON != nil {
				if c.contentType != "application/json" {
					t.Fatalf("Content-Type = %q", c.contentType)
				}
				if got := decodeJSON(t, c.body); !reflect.DeepEqual(got, tt.wantJSON) {
					t.Fatalf("payload = %#v\nwant      %#v", got, tt.wantJSON)
				}
			}
			if tt.check != nil {
				tt.check(t, c)
			}
		})
	}
}

func TestWebhookTestFlag(t *testing.T) {
	srv, ch := captureServer(t, http.StatusNoContent)
	res := Send(context.Background(), []Target{mustTarget(t, srv.URL+"/h")}, TestMessage("devbox"), time.Second)
	if !res[0].OK {
		t.Fatalf("Send = %+v", res)
	}
	got := decodeJSON(t, (<-ch).body)
	if got["test"] != true || len(got["terminals"].([]any)) != 0 {
		t.Fatalf("test payload = %#v", got)
	}
}

func TestNon2xxIsFailureWithoutBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, "echo: "+r.URL.String())
	}))
	defer srv.Close()
	tg := mustTarget(t, srv.URL+"/secret-path?token=SECRET")
	res := Send(context.Background(), []Target{tg}, sampleMessage(), time.Second)
	if res[0].OK || res[0].Err != "HTTP 403" {
		t.Fatalf("result = %+v", res[0])
	}
	if res[0].Target != "webhook "+srv.URL {
		t.Fatalf("target = %q", res[0].Target)
	}
}

// TestNetworkErrorIsRedacted: Go's *url.Error quotes the whole URL — the
// credential — in its message.
func TestNetworkErrorIsRedacted(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close() // nothing listens: connection refused
	tg := mustTarget(t, "ntfy+http://user:PASSWORD@"+addr+"/secret-topic?auth=SECRET")
	res := Send(context.Background(), []Target{tg}, sampleMessage(), 2*time.Second)
	if res[0].OK {
		t.Fatal("delivery to a closed port succeeded")
	}
	for _, s := range []string{"secret-topic", "SECRET", "PASSWORD", "user:"} {
		if strings.Contains(res[0].Err, s) || strings.Contains(res[0].Target, s) {
			t.Fatalf("result leaks %q: %+v", s, res[0])
		}
	}
}

// TestSlowTargetIsBounded: a target that never answers must not hold Send past
// its deadline, nor delay the others.
func TestSlowTargetIsBounded(t *testing.T) {
	release := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer slow.Close()
	defer close(release)
	fast, ch := captureServer(t, http.StatusOK)

	start := time.Now()
	res := Send(context.Background(), []Target{mustTarget(t, slow.URL+"/s"), mustTarget(t, fast.URL+"/f")},
		sampleMessage(), 300*time.Millisecond)
	elapsed := time.Since(start)
	if elapsed > 1500*time.Millisecond {
		t.Fatalf("Send took %s with a 300ms bound", elapsed)
	}
	if res[0].OK || !strings.Contains(res[0].Err, "timed out") {
		t.Fatalf("slow result = %+v", res[0])
	}
	if !res[1].OK {
		t.Fatalf("fast result = %+v", res[1])
	}
	<-ch
}

func TestSendNoTargets(t *testing.T) {
	if res := Send(context.Background(), nil, sampleMessage(), time.Second); len(res) != 0 {
		t.Fatalf("Send(nil) = %+v", res)
	}
}

// TestCommandHookGetsEnvAndStdin runs a stub script and checks what it saw. The
// terminal name is hostile: if it were ever interpolated into the shell string
// the script runs in, the substitution would execute and create the canary.
func TestCommandHookGetsEnvAndStdin(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stub is a POSIX shell script")
	}
	dir := t.TempDir()
	out := filepath.Join(dir, "out")
	canary := filepath.Join(dir, "pwned")
	script := filepath.Join(dir, "hook.sh")
	body := "#!/bin/sh\n" +
		"{ printf 'title=%s\\n' \"$PAIRMUX_NOTIFY_TITLE\"\n" +
		"  printf 'terminals=%s\\n' \"$PAIRMUX_NOTIFY_TERMINALS\"\n" +
		"  printf 'attach=%s\\n' \"$PAIRMUX_NOTIFY_ATTACH\"\n" +
		"  printf 'projects=%s\\n' \"$PAIRMUX_NOTIFY_PROJECTS\"\n" +
		"  printf 'host=%s\\n' \"$PAIRMUX_NOTIFY_HOST\"\n" +
		"  printf 'test=%s\\n' \"$PAIRMUX_NOTIFY_TEST\"\n" +
		"  printf 'targets=%s\\n' \"$PAIRMUX_NOTIFY\"\n" +
		"  echo stdin:; cat; } > \"$1\"\n"
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv(EnvTargets, "https://ntfy.sh/SECRET")
	hostile := "$(touch " + canary + ");`touch " + canary + "`"
	msg := NewMessage("devbox", []Summoned{{Path: hostile, Cwd: "/src/" + hostile, Attach: "pairmux attach " + hostile}})
	tg := mustTarget(t, "cmd "+script+" "+out)
	res := Send(context.Background(), []Target{tg}, msg, 5*time.Second)
	if !res[0].OK || res[0].Target != "cmd" {
		t.Fatalf("result = %+v", res[0])
	}
	if _, err := os.Stat(canary); err == nil {
		t.Fatal("the terminal name was executed by a shell")
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	want := "title=" + msg.Title + "\n" +
		"terminals=" + hostile + "\n" +
		"attach=pairmux attach " + hostile + "\n" +
		"projects=" + ProjectName("/src/"+hostile) + "\n" +
		"host=devbox\n" +
		"test=\n" +
		"targets=\n" + // the other credentials are withheld from the hook
		"stdin:\n" + msg.Title + "\n" + msg.Body + "\n"
	if string(got) != want {
		t.Fatalf("hook saw:\n%s\nwant:\n%s", got, want)
	}
}

func TestCommandHookFailureAndTimeout(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell commands")
	}
	res := Send(context.Background(), []Target{mustTarget(t, "cmd echo SECRET >&2; exit 3")}, sampleMessage(), 2*time.Second)
	if res[0].OK || res[0].Err != "command exited with status 3" {
		t.Fatalf("failing hook = %+v", res[0])
	}
	start := time.Now()
	res = Send(context.Background(), []Target{mustTarget(t, "cmd sleep 10")}, sampleMessage(), 200*time.Millisecond)
	if time.Since(start) > 1500*time.Millisecond {
		t.Fatalf("hanging hook held Send for %s", time.Since(start))
	}
	if res[0].OK || !strings.Contains(res[0].Err, "timed out") {
		t.Fatalf("hanging hook = %+v", res[0])
	}
}

func TestHookShell(t *testing.T) {
	if got := hookShell("linux", "page-me"); !reflect.DeepEqual(got, []string{"/bin/sh", "-c", "page-me"}) {
		t.Fatalf("unix argv = %q", got)
	}
	win := hookShell("windows", "page-me")
	if win[0] != "powershell.exe" || win[len(win)-2] != "-EncodedCommand" {
		t.Fatalf("windows argv = %q", win)
	}
	for _, flag := range []string{"-NoProfile", "-NonInteractive"} {
		if !slices.Contains(win, flag) {
			t.Errorf("windows argv lacks %s: %q", flag, win)
		}
	}
	// The script is the prelude, then the human's line exactly as written.
	raw, err := base64.StdEncoding.DecodeString(win[len(win)-1])
	if err != nil {
		t.Fatal(err)
	}
	units := make([]uint16, len(raw)/2)
	for i := range units {
		units[i] = uint16(raw[2*i]) | uint16(raw[2*i+1])<<8
	}
	if got := string(utf16.Decode(units)); got != hookPrelude+"page-me" {
		t.Fatalf("windows script = %q", got)
	}
}

// TestHookPrelude: the prelude imports the everyday cmdlets' modules by path,
// so no command discovery runs, and fails silently where they are missing; it
// ends its own line, so the human's command line parses as written.
func TestHookPrelude(t *testing.T) {
	for _, want := range []string{
		`"$PSHOME\Modules\Microsoft.PowerShell.Management"`,
		`"$PSHOME\Modules\Microsoft.PowerShell.Utility"`,
		"-ErrorAction SilentlyContinue",
	} {
		if !strings.Contains(hookPrelude, want) {
			t.Errorf("prelude lacks %s: %q", want, hookPrelude)
		}
	}
	if !strings.HasPrefix(hookPrelude, "Import-Module ") || !strings.HasSuffix(hookPrelude, "\n") || strings.Count(hookPrelude, "\n") != 1 {
		t.Errorf("prelude = %q", hookPrelude)
	}
}

func TestNewMessageApprovalWaiting(t *testing.T) {
	m := NewMessage("box", []Summoned{{Path: "deploy", Attach: "pairmux attach deploy", Approve: "pairmux approve deploy"}})
	if !strings.Contains(m.Body, "waiting for your approval") || !strings.Contains(m.Body, "Decide: pairmux approve deploy") ||
		!strings.Contains(m.Body, "Attach: pairmux attach deploy") {
		t.Fatalf("body = %q", m.Body)
	}
	m = NewMessage("box", []Summoned{{Path: "a", Attach: "pairmux attach a", Approve: "pairmux approve a"}, {Path: "b", Attach: "pairmux attach b"}})
	if !strings.Contains(m.Body, "a: pairmux attach a (approval waiting: pairmux approve a)") || strings.Contains(m.Body, "approve b") {
		t.Fatalf("body = %q", m.Body)
	}
}

// TestCommandHookWindows is the Windows counterpart of the POSIX hook tests:
// the command line runs in PowerShell, the notification arrives in the
// environment (never in the command line, so a hostile terminal name is inert
// text), and only the exit status is reported.
func TestCommandHookWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("PowerShell hook")
	}
	if _, err := exec.LookPath("powershell.exe"); err != nil {
		t.Skip("powershell.exe not available")
	}
	// The limit is for the runner, not for the hook: a cold powershell.exe
	// on the Windows ARM64 runner has taken longer than 30 seconds to start.
	const limit = 3 * time.Minute
	dir := t.TempDir()
	out := filepath.Join(dir, "out.txt")
	canary := filepath.Join(dir, "pwned")
	t.Setenv("PMX_HOOK_OUT", out)
	hostile := "$(New-Item -ItemType File -Path '" + canary + "');x"
	msg := NewMessage("devbox", []Summoned{{Path: hostile, Cwd: `C:\src\shop-api`, Attach: "pairmux attach " + hostile}})
	tg := mustTarget(t, "cmd Set-Content -LiteralPath $env:PMX_HOOK_OUT -Encoding ascii -Value "+
		"($env:PAIRMUX_NOTIFY_TERMINALS + '|' + $env:PAIRMUX_NOTIFY_PROJECTS + '|' + $env:PAIRMUX_NOTIFY_HOST)")
	res := Send(context.Background(), []Target{tg}, msg, limit)
	if !res[0].OK {
		t.Fatalf("result = %+v", res[0])
	}
	if _, err := os.Stat(canary); err == nil {
		t.Fatal("the terminal name was executed")
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if want := hostile + "|shop-api|devbox"; strings.TrimRight(string(got), "\r\n") != want {
		t.Fatalf("hook saw %q, want %q", got, want)
	}

	res = Send(context.Background(), []Target{mustTarget(t, "cmd exit 3")}, sampleMessage(), limit)
	if res[0].OK || res[0].Err != "command exited with status 3" {
		t.Fatalf("failing hook = %+v", res[0])
	}
}
