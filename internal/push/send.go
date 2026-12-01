package push

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/treeleaves30760/pairmux/internal/shellhooks"
)

// DefaultTimeout bounds one delivery attempt. All targets share it, since they
// are sent concurrently.
const DefaultTimeout = 5 * time.Second

// SchemaID names the generic webhook's JSON body.
const SchemaID = "pairmux.notify.v1"

// Message is everything a notification says. It is built only from terminal
// paths, the basename of each terminal's working directory (its project), the
// host name and attach commands: never terminal output, the prompt, or a full
// path.
type Message struct {
	Title string
	Body  string
	// Terminals are the terminals as the human addresses them (paths from the
	// top of the tree, e.g. "worker/tests").
	Terminals []string
	// Projects holds, per terminal, the basename of the directory it was
	// created in, or "" when that is not recorded.
	Projects []string
	// Attach holds one runnable attach command per terminal.
	Attach []string
	Host   string
	// Test marks a message sent by `pairmux notify test`.
	Test bool
}

// Summoned is one terminal a summons is about.
type Summoned struct {
	// Path is the terminal as the human addresses it.
	Path string
	// Cwd is the directory the terminal was created in; only its basename is
	// ever sent. Empty when unknown.
	Cwd string
	// Attach is the command that attaches to it.
	Attach string
	// Approve, when set, is the command that approves the command an
	// approval policy is holding on it (pairmux approve ...). The held
	// command itself is never sent.
	Approve string
}

// maxProject bounds a project name, in runes.
const maxProject = 64

// ProjectName reduces a working directory to what a notification may carry:
// its basename, without control characters, at most 64 runes. A root or empty
// directory names no project.
func ProjectName(cwd string) string {
	if cwd == "" {
		return ""
	}
	base := filepath.Base(filepath.Clean(cwd))
	// A path recorded on another OS (or a Windows path read on Unix) may use
	// the other separator.
	if i := strings.LastIndexAny(base, `/\`); i >= 0 {
		base = base[i+1:]
	}
	base = strings.TrimSpace(printable(base))
	if base == "." || base == "" || strings.HasSuffix(base, ":") {
		return ""
	}
	if r := []rune(base); len(r) > maxProject {
		base = string(r[:maxProject])
	}
	return base
}

// NewMessage composes the summons for terminals.
func NewMessage(host string, terminals []Summoned) Message {
	host = printable(host)
	if host == "" {
		host = "this machine"
	}
	m := Message{Host: host}
	labels := make([]string, len(terminals))
	for i, t := range terminals {
		project := ProjectName(t.Cwd)
		m.Terminals = append(m.Terminals, t.Path)
		m.Projects = append(m.Projects, project)
		m.Attach = append(m.Attach, t.Attach)
		labels[i] = t.Path
		if project != "" {
			labels[i] += " (" + project + ")"
		}
	}
	var b strings.Builder
	if len(terminals) == 1 {
		m.Title = "pairmux: " + labels[0] + " needs you"
		if a := terminals[0].Approve; a != "" {
			fmt.Fprintf(&b, "Terminal %s on %s has a command waiting for your approval.\nDecide: %s (or deny)\nAttach: %s",
				labels[0], host, a, m.Attach[0])
		} else {
			fmt.Fprintf(&b, "Terminal %s on %s needs you.\nAttach: %s", labels[0], host, m.Attach[0])
		}
	} else {
		m.Title = "pairmux: " + strings.Join(labels, ", ") + " need you"
		fmt.Fprintf(&b, "Terminals on %s need you.", host)
		for i := range terminals {
			fmt.Fprintf(&b, "\n%s: %s", labels[i], m.Attach[i])
			if a := terminals[i].Approve; a != "" {
				fmt.Fprintf(&b, " (approval waiting: %s)", a)
			}
		}
	}
	m.Body = b.String()
	return m
}

// TestMessage is what `pairmux notify test` sends.
func TestMessage(host string) Message {
	host = printable(host)
	if host == "" {
		host = "this machine"
	}
	return Message{
		Title: "pairmux: test notification",
		Body: "pairmux on " + host + " can reach you here. A real summons names the terminal " +
			"and how to attach, e.g.\nAttach: pairmux attach <name>",
		Host: host,
		Test: true,
	}
}

// Result is one target's delivery outcome. Target and Err are redacted.
type Result struct {
	Target string
	OK     bool
	Err    string
}

// httpClient is the client every HTTP delivery uses: the default transport, so
// HTTPS_PROXY / NO_PROXY and the system roots apply. The deadline comes from
// the context. A seam for tests.
var httpClient = &http.Client{}

// Send delivers msg to every target concurrently and returns once all have
// finished or timeout has elapsed, whichever is first. A delivery still running
// at the deadline is reported as timed out; it is cancelled, never retried.
func Send(ctx context.Context, targets []Target, msg Message, timeout time.Duration) []Result {
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	timedOut := fmt.Sprintf("timed out after %s", timeout)
	type outcome struct {
		i int
		r Result
	}
	ch := make(chan outcome, len(targets))
	results := make([]Result, len(targets))
	for i, t := range targets {
		results[i] = Result{Target: t.Redacted(), Err: timedOut}
		go func(i int, t Target) {
			err := deliver(ctx, t, msg)
			r := Result{Target: t.Redacted(), OK: err == nil}
			if err != nil {
				r.Err = scrub(err, t)
				if ctx.Err() != nil {
					r.Err = timedOut
				}
			}
			ch <- outcome{i, r}
		}(i, t)
	}
	// Cancellation reaches an HTTP request at once and a command hook within
	// its WaitDelay; a small grace past the deadline lets those report
	// themselves, and anything slower keeps the timed-out placeholder.
	hardStop := time.NewTimer(timeout + 150*time.Millisecond)
	defer hardStop.Stop()
	for n := 0; n < len(targets); n++ {
		select {
		case o := <-ch:
			results[o.i] = o.r
		case <-hardStop.C:
			return results
		}
	}
	return results
}

func deliver(ctx context.Context, t Target, msg Message) error {
	switch t.Kind {
	case KindCmd:
		return runCmd(ctx, t.Cmd, msg)
	case KindNtfy:
		req, err := newRequest(ctx, t.URL.String(), "text/plain; charset=utf-8", []byte(msg.Body))
		if err != nil {
			return err
		}
		req.Header.Set("Title", headerValue(msg.Title))
		req.Header.Set("Tags", "computer")
		if !msg.Test {
			req.Header.Set("Priority", "high")
		}
		return do(req)
	case KindSlack:
		return postJSON(ctx, t.URL.String(), map[string]any{"text": msg.Title + "\n" + msg.Body})
	case KindDiscord:
		return postJSON(ctx, t.URL.String(), map[string]any{"content": msg.Title + "\n" + msg.Body})
	case KindTelegram:
		endpoint, body, err := telegramRequest(t.URL, msg)
		if err != nil {
			return err
		}
		return postJSON(ctx, endpoint, body)
	case KindBark:
		return postJSON(ctx, t.URL.String(), map[string]any{"title": msg.Title, "body": msg.Body, "group": "pairmux"})
	case KindWebhook:
		return postJSON(ctx, t.URL.String(), webhookBody(msg))
	}
	return fmt.Errorf("unsupported kind %q", t.Kind)
}

// webhookBody is the generic webhook's JSON shape (schema pairmux.notify.v1).
func webhookBody(msg Message) map[string]any {
	b := map[string]any{
		"schema":    SchemaID,
		"title":     msg.Title,
		"message":   msg.Body,
		"host":      msg.Host,
		"terminals": nonNil(msg.Terminals),
		"projects":  nonNil(msg.Projects),
		"attach":    nonNil(msg.Attach),
	}
	if msg.Test {
		b["test"] = true
	}
	return b
}

// telegramRequest turns https://api.telegram.org/bot<token>[/...]?chat_id=<id>&k=v
// into a sendMessage call whose JSON body carries every query parameter (so
// message_thread_id and friends pass through) plus the text.
func telegramRequest(u *url.URL, msg Message) (string, map[string]any, error) {
	seg, err := telegramToken(u)
	if err != nil {
		return "", nil, err
	}
	endpoint := u.Scheme + "://" + u.Host + "/" + seg + "/sendMessage"
	body := map[string]any{}
	for k, v := range u.Query() {
		if len(v) > 0 {
			body[k] = v[0]
		}
	}
	body["text"] = msg.Title + "\n" + msg.Body
	return endpoint, body, nil
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func postJSON(ctx context.Context, endpoint string, body map[string]any) error {
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := newRequest(ctx, endpoint, "application/json", data)
	if err != nil {
		return err
	}
	return do(req)
}

func newRequest(ctx context.Context, endpoint, contentType string, body []byte) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("User-Agent", "pairmux")
	return req, nil
}

// do sends req and maps a non-2xx reply to an error naming only the status.
// The reply body is not quoted: some services echo the request back.
func do(req *http.Request) error {
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64*1024))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return nil
}

// Environment the command hook receives. The notification travels only here
// and on stdin, never in the command line.
const (
	EnvHookTitle     = "PAIRMUX_NOTIFY_TITLE"
	EnvHookMessage   = "PAIRMUX_NOTIFY_MESSAGE"
	EnvHookTerminals = "PAIRMUX_NOTIFY_TERMINALS"
	EnvHookAttach    = "PAIRMUX_NOTIFY_ATTACH"
	EnvHookProjects  = "PAIRMUX_NOTIFY_PROJECTS"
	EnvHookHost      = "PAIRMUX_NOTIFY_HOST"
	EnvHookTest      = "PAIRMUX_NOTIFY_TEST"
)

// hookPrelude runs before the human's command line in Windows PowerShell. It
// imports the two modules that hold the everyday cmdlets (Set-Content,
// Out-File, Invoke-RestMethod, ...) by their path under $PSHOME. Otherwise the
// first such cmdlet is auto-loaded through command discovery, which analyses
// the modules on PSModulePath ("Preparing modules for first use"). Measured on
// the GitHub Windows runners, whose PSModulePath holds the Az, AWS, Graph and
// SqlServer modules: 17-31 s on x64 with a cold module analysis cache, and
// 22-29 s on ARM64 on every call, against DefaultTimeout's 5 s. With the
// prelude the same hook took 0.2-0.4 s. A cmdlet from any other module is
// still discovered the slow way.
const hookPrelude = `Import-Module -ErrorAction SilentlyContinue "$PSHOME\Modules\Microsoft.PowerShell.Management", "$PSHOME\Modules\Microsoft.PowerShell.Utility"` + "\n"

// hookShell builds the argv that runs the human's command line: sh -c on Unix,
// PowerShell on Windows (as an encoded command, so nothing needs quoting,
// after hookPrelude). The command line is the human's own text; the
// notification is not part of it.
func hookShell(goos, cmdline string) []string {
	if goos == "windows" {
		return []string{"powershell.exe", "-NoProfile", "-NonInteractive", "-EncodedCommand", shellhooks.EncodeCommand(hookPrelude + cmdline)}
	}
	return []string{"/bin/sh", "-c", cmdline}
}

// hookEnv is the command hook's environment: this process's, minus the
// targets themselves (a hook has no business with the other credentials), plus
// the notification.
func hookEnv(base []string, msg Message) []string {
	env := make([]string, 0, len(base)+6)
	for _, kv := range base {
		k, _, _ := strings.Cut(kv, "=")
		switch strings.ToUpper(k) {
		case EnvTargets, EnvCmd, EnvHookTitle, EnvHookMessage, EnvHookTerminals, EnvHookAttach, EnvHookProjects, EnvHookHost, EnvHookTest:
			continue
		}
		env = append(env, kv)
	}
	env = append(env,
		EnvHookTitle+"="+msg.Title,
		EnvHookMessage+"="+msg.Body,
		EnvHookTerminals+"="+strings.Join(msg.Terminals, " "),
		EnvHookAttach+"="+strings.Join(msg.Attach, "\n"),
		EnvHookProjects+"="+strings.Join(msg.Projects, "\n"),
		EnvHookHost+"="+msg.Host,
	)
	if msg.Test {
		env = append(env, EnvHookTest+"=1")
	}
	return env
}

// runCmd runs the command hook. Its stdout and stderr are discarded — a hook
// that prints a token must not have it relayed — and only its exit status is
// reported.
func runCmd(ctx context.Context, cmdline string, msg Message) error {
	argv := hookShell(runtime.GOOS, cmdline)
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Env = hookEnv(os.Environ(), msg)
	cmd.Stdin = strings.NewReader(msg.Title + "\n" + msg.Body + "\n")
	cmd.WaitDelay = 500 * time.Millisecond
	if err := cmd.Run(); err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return fmt.Errorf("command exited with status %d", ee.ExitCode())
		}
		if errors.Is(err, exec.ErrNotFound) {
			return fmt.Errorf("%s not found", argv[0])
		}
		return errors.New("command failed to start")
	}
	return nil
}

// scrub renders a delivery error without the target's secret parts. A
// *url.Error carries the whole URL, so only its inner error is kept, and any
// remaining occurrence of the URL, its path or its query is cut out as well.
func scrub(err error, t Target) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	s := err.Error()
	if t.URL != nil {
		for _, secret := range []string{t.URL.String(), t.URL.RawQuery, t.URL.EscapedPath(), t.URL.Path} {
			if len(secret) > 1 {
				s = strings.ReplaceAll(s, secret, "…")
			}
		}
		if t.URL.User != nil {
			s = strings.ReplaceAll(s, t.URL.User.String(), "…")
		}
	}
	return s
}

// headerValue renders s for an HTTP header: control bytes dropped, and a
// non-ASCII value (a project directory's name may be one) RFC 2047-encoded,
// which is how ntfy reads a UTF-8 title.
func headerValue(s string) string {
	s = printable(s)
	for _, r := range s {
		if r > 0x7e {
			return mime.BEncoding.Encode("utf-8", s)
		}
	}
	return s
}

// printable drops control characters from s.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
}
